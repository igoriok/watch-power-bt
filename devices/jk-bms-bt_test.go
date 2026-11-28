package devices

import (
	"strings"
	"testing"
	"time"
	"watch-power-bt/conf"
	"watch-power-bt/proto"
)

func TestJkBmsBtDeviceLogs(t *testing.T) {

	logger, buf := newTestLog()

	device, err := NewJkBmsBtDevice(conf.JkBmsBtConf{Mac: "00:00:00:00:00:00", Protocol: "jk02_24s"}, logger.With("device", "bms"))

	if err != nil {
		t.Fatal(err)
	}

	device.(*jkBmsBtDevice).logger.Debug("one")

	// The device adds its component to what the caller put on the logger.
	if got, want := buf.String(), "level=DEBUG msg=one device=bms component=jk-bms-bt\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNewJkBmsBtDevice(t *testing.T) {

	for _, protocol := range []proto.JkBmsBtProto{proto.JkBmsBtProtoJK02_24S, proto.JkBmsBtProtoJK02_32S} {

		cfg := conf.JkBmsBtConf{Mac: "00:00:00:00:00:00", Protocol: string(protocol)}

		if _, err := NewJkBmsBtDevice(cfg, discardLog); err != nil {
			t.Errorf("%s: %v", protocol, err)
		}
	}
}

func TestJkBmsBtResolveConf(t *testing.T) {

	t.Run("defaults", func(t *testing.T) {

		got, err := jkBmsBtResolveConf(conf.JkBmsBtConf{Mac: "00:00:00:00:00:00", Protocol: "jk02_24s"})

		if err != nil {
			t.Fatal(err)
		}

		want := conf.JkBmsBtConf{
			Mac:              "00:00:00:00:00:00",
			Protocol:         "jk02_24s",
			InfoTimeout:      jkDefaultInfoTimeout,
			CellDataTimeout:  jkDefaultCellDataTimeout,
			ServicesTimeout:  jkDefaultServicesTimeout,
			DiscoveryTimeout: jkDefaultDiscoveryTimeout,
			ConnectAttempts:  jkDefaultConnectAttempts,
		}

		if got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})

	t.Run("configured", func(t *testing.T) {

		cfg := conf.JkBmsBtConf{
			InfoTimeout:      time.Second,
			CellDataTimeout:  2 * time.Second,
			ServicesTimeout:  3 * time.Second,
			DiscoveryTimeout: 4 * time.Second,
			ConnectAttempts:  5,
		}

		got, err := jkBmsBtResolveConf(cfg)

		if err != nil {
			t.Fatal(err)
		}

		if got != cfg {
			t.Errorf("got %+v, want %+v", got, cfg)
		}
	})

	t.Run("partly configured uses defaults for the rest", func(t *testing.T) {

		got, err := jkBmsBtResolveConf(conf.JkBmsBtConf{CellDataTimeout: time.Minute})

		if err != nil {
			t.Fatal(err)
		}

		if got.CellDataTimeout != time.Minute || got.InfoTimeout != jkDefaultInfoTimeout || got.ConnectAttempts != jkDefaultConnectAttempts {
			t.Errorf("got %+v", got)
		}
	})

	t.Run("does not change the given configuration", func(t *testing.T) {

		cfg := conf.JkBmsBtConf{}

		if _, err := jkBmsBtResolveConf(cfg); err != nil {
			t.Fatal(err)
		}

		if cfg != (conf.JkBmsBtConf{}) {
			t.Errorf("configuration was changed: %+v", cfg)
		}
	})

	negative := []struct {
		name string
		cfg  conf.JkBmsBtConf
		key  string
	}{
		{"negative info timeout", conf.JkBmsBtConf{InfoTimeout: -time.Second}, "info_timeout"},
		{"negative cell data timeout", conf.JkBmsBtConf{CellDataTimeout: -time.Second}, "cell_data_timeout"},
		{"negative services timeout", conf.JkBmsBtConf{ServicesTimeout: -time.Second}, "services_timeout"},
		{"negative discovery timeout", conf.JkBmsBtConf{DiscoveryTimeout: -time.Second}, "discovery_timeout"},
		{"negative connect attempts", conf.JkBmsBtConf{ConnectAttempts: -1}, "connect_attempts"},
	}

	for _, tt := range negative {
		t.Run(tt.name, func(t *testing.T) {

			_, err := jkBmsBtResolveConf(tt.cfg)

			if err == nil || !strings.Contains(err.Error(), tt.key) {
				t.Errorf("got error %v, want one that names %s", err, tt.key)
			}
		})
	}
}

func TestNewJkBmsBtDeviceInvalidConf(t *testing.T) {

	tests := []struct {
		name string
		cfg  conf.JkBmsBtConf
	}{
		{"unknown protocol", conf.JkBmsBtConf{Mac: "00:00:00:00:00:00", Protocol: "unknown"}},
		{"negative timeout", conf.JkBmsBtConf{Mac: "00:00:00:00:00:00", Protocol: "jk02_24s", CellDataTimeout: -time.Second}},
		{"negative connect attempts", conf.JkBmsBtConf{Mac: "00:00:00:00:00:00", Protocol: "jk02_24s", ConnectAttempts: -1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewJkBmsBtDevice(tt.cfg, discardLog); err == nil {
				t.Error("expected an error")
			}
		})
	}
}
