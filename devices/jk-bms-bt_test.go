package devices

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"watch-power-bt/conf"
	"watch-power-bt/metrics"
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
			Interval:         jkDefaultInterval,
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
			Interval:         6 * time.Second,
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
		{"negative interval", conf.JkBmsBtConf{Interval: -time.Second}, "interval"},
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

// The device and the characteristic are Bluetooth library types that cannot be replaced, so only
// the parts of a connection that do not use them can be tested.
func TestJkBmsBtConnClose(t *testing.T) {

	t.Run("a connection with nothing to close", func(t *testing.T) {
		if err := (&jkBmsBtConn{}).Close(); err != nil {
			t.Error(err)
		}
	})

	t.Run("releases the notification callback once", func(t *testing.T) {

		done := make(chan struct{})
		conn := &jkBmsBtConn{done: done}

		for i := 0; i < 2; i++ {
			if err := conn.Close(); err != nil {
				t.Fatal(err)
			}
		}

		select {
		case <-done:
		default:
			t.Error("done was not closed")
		}
	})
}

// jkBmsBtInfoRecord returns a complete device info record of the BMS.
func jkBmsBtInfoRecord() []byte {

	record := make([]byte, 300)

	copy(record, []byte{0x55, 0xaa, 0xeb, 0x90, 0x03})
	copy(record[6:], "JK-BMS")

	for _, b := range record[:299] {
		record[299] += b
	}

	return record
}

// jkBmsBtCellRecord returns a complete cell data record of the BMS with the given record counter.
func jkBmsBtCellRecord(counter byte) []byte {

	record := make([]byte, 300)

	copy(record, []byte{0x55, 0xaa, 0xeb, 0x90, 0x02, counter})

	for _, b := range record[:299] {
		record[299] += b
	}

	return record
}

func TestJkBmsBtConnStreamCellData(t *testing.T) {

	layout, err := proto.JkBmsBtLayoutFor(proto.JkBmsBtProtoJK02_24S)

	if err != nil {
		t.Fatal(err)
	}

	info := []metrics.Metric{{Def: metrics.NewString("device_model", "Model of the BMS"), Value: "JK-BMS"}}

	// newConn has the records waiting. The stream ends when they are used up, after the cell data timeout.
	newConn := func(records ...[]byte) *jkBmsBtConn {

		conn := &jkBmsBtConn{
			conf:    conf.JkBmsBtConf{CellDataTimeout: 20 * time.Millisecond},
			handler: proto.NewJkBmsBtBinaryHandler(layout),
			bt:      newBtClient(discardLog),
			values:  make(chan []byte, len(records)),
		}

		for _, record := range records {
			conn.values <- record
		}

		return conn
	}

	counters := func(emitted [][]metrics.Metric) []interface{} {

		var got []interface{}

		for _, list := range emitted {
			got = append(got, metrics.Values(list)["record_counter"])
		}

		return got
	}

	t.Run("sends every record with the device info in front", func(t *testing.T) {

		conn := newConn(jkBmsBtCellRecord(1), jkBmsBtCellRecord(2), jkBmsBtCellRecord(3))

		var emitted [][]metrics.Metric

		err := conn.streamCellData(context.Background(), info, func(metrics []metrics.Metric) {
			emitted = append(emitted, metrics)
		})

		if err == nil || !strings.Contains(err.Error(), "cell data") {
			t.Errorf("got error %v, want the timeout of the cell data", err)
		}

		if got := counters(emitted); len(got) != 3 || got[0] != uint8(1) || got[1] != uint8(2) || got[2] != uint8(3) {
			t.Errorf("got the record counters %v", got)
		}

		for _, metrics := range emitted {
			if metrics[0].Name != "device_model" {
				t.Errorf("the first metric is %s, want the device info", metrics[0].Name)
			}
		}
	})

	t.Run("a record that is split over notifications is sent once it is complete", func(t *testing.T) {

		record := jkBmsBtCellRecord(7)

		conn := newConn(record[:20], record[20:])

		var emitted [][]metrics.Metric

		_ = conn.streamCellData(context.Background(), info, func(metrics []metrics.Metric) {
			emitted = append(emitted, metrics)
		})

		if got := counters(emitted); len(got) != 1 || got[0] != uint8(7) {
			t.Errorf("got the record counters %v", got)
		}
	})

	t.Run("stops with the context", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		conn := newConn()

		err := conn.streamCellData(ctx, info, func([]metrics.Metric) {
			t.Error("nothing must be sent")
		})

		if !errors.Is(err, context.Canceled) {
			t.Errorf("got error %v, want %v", err, context.Canceled)
		}
	})
}

func TestJkBmsBtConnReceive(t *testing.T) {

	newConn := func(values ...[]byte) *jkBmsBtConn {

		conn := &jkBmsBtConn{
			handler: proto.NewJkBmsBtBinaryHandler(nil),
			bt:      newBtClient(discardLog),
			values:  make(chan []byte, len(values)+1),
		}

		for _, value := range values {
			conn.values <- value
		}

		return conn
	}

	t.Run("returns the record once it is complete", func(t *testing.T) {

		record := jkBmsBtInfoRecord()
		conn := newConn(record[:20], record[20:])

		data, err := conn.receive(context.Background(), "device info", time.Second, conn.handler.GetInfo)

		if err != nil {
			t.Fatal(err)
		}

		if metrics.Values(data)["device_model"] != "JK-BMS" {
			t.Errorf("got %v", data)
		}

		if conn.notifications != 2 || conn.received != len(record) {
			t.Errorf("got %d notifications and %d bytes", conn.notifications, conn.received)
		}
	})

	t.Run("logs the size of a notification, not its data", func(t *testing.T) {

		logger, buf := newTestLog()

		record := jkBmsBtInfoRecord()
		conn := newConn(record[:20], record[20:])
		conn.bt = newBtClient(logger)

		if _, err := conn.receive(context.Background(), "device info", time.Second, conn.handler.GetInfo); err != nil {
			t.Fatal(err)
		}

		got := buf.String()

		if want := "level=DEBUG msg=\"Received a notification\" bytes=20\n"; !strings.Contains(got, want) {
			t.Errorf("got %q, want it to contain %q", got, want)
		}

		if n := strings.Count(got, "Received a notification"); n != 2 {
			t.Errorf("got %d messages, want one for each of the 2 notifications:\n%s", n, got)
		}

		// The records start with 55 aa eb 90, which is what the log must not have.
		if strings.Contains(got, "55aa") || strings.Contains(got, "55 aa") {
			t.Errorf("the log has the data of a notification:\n%s", got)
		}
	})

	t.Run("discardPending drops the records that arrived before", func(t *testing.T) {

		record := jkBmsBtInfoRecord()
		conn := newConn(record[:20])

		// A complete record that was handled but not taken, and one that is still waiting.
		conn.handler.Push(record)
		conn.values <- record[20:]

		conn.discardPending()

		if _, ok := conn.handler.GetInfo(); ok {
			t.Error("got a record that was discarded")
		}

		if len(conn.values) != 0 {
			t.Errorf("%d notifications are still waiting", len(conn.values))
		}
	})

	t.Run("times out", func(t *testing.T) {

		conn := newConn()

		_, err := conn.receive(context.Background(), "device info", 10*time.Millisecond, conn.handler.GetInfo)

		if err == nil || !strings.Contains(err.Error(), "device info") {
			t.Errorf("got error %v, want a timeout that names the device info", err)
		}
	})

	t.Run("stops when the context is done", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		conn := newConn()

		_, err := conn.receive(ctx, "device info", time.Hour, conn.handler.GetInfo)

		if !errors.Is(err, context.Canceled) {
			t.Errorf("got error %v, want %v", err, context.Canceled)
		}
	})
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
