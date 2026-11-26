package cmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"watch-power-bt/conf"
	"watch-power-bt/metrics"
)

// fakeDevice is a device that returns what it is given. Its stream is the one that is given, or it
// sends nothing until the context is done.
type fakeDevice struct {
	metrics []metrics.Metric
	err     error
	stream  func(ctx context.Context, emit func([]metrics.Metric)) error
}

func (f fakeDevice) Read() ([]metrics.Metric, error) { return f.metrics, f.err }

func (f fakeDevice) Stream(ctx context.Context, emit func([]metrics.Metric)) error {

	if f.stream != nil {
		return f.stream(ctx, emit)
	}

	<-ctx.Done()

	return nil
}

// untouchedDevice fails the test when it is used.
type untouchedDevice struct{ t *testing.T }

func (u untouchedDevice) Read() ([]metrics.Metric, error) {
	u.t.Error("the device must not be read")
	return nil, nil
}

func (u untouchedDevice) Stream(context.Context, func([]metrics.Metric)) error {
	u.t.Error("the device must not be streamed")
	return nil
}

func TestPromHandler(t *testing.T) {

	voltage := metrics.NewGauge("battery_voltage", "Battery voltage", "%.1f V")

	devs := []namedDevice{
		{name: "garage", kind: "jk-bms-bt", device: untouchedDevice{t}},
		{name: "house", kind: "jk-bms-bt", device: untouchedDevice{t}},
		{name: "shed", kind: "jk-bms-bt", device: untouchedDevice{t}},
		{name: "inv", kind: "inverter", device: untouchedDevice{t}},
	}

	now := time.Now()

	values := metrics.NewCollector()

	values.Set("garage", []metrics.Metric{
		{Def: voltage, Value: float32(53.5)},
		{Def: metrics.NewString("errors", "Errors"), Value: "none"},
	}, now)
	values.Set("house", []metrics.Metric{{Def: voltage, Value: float32(48.2)}}, now.Add(-30*time.Second))

	// The shed sent something, but too long ago. The inverter has not sent anything yet.
	values.Set("shed", []metrics.Metric{{Def: voltage, Value: float32(12)}}, now.Add(-time.Hour))

	rec := httptest.NewRecorder()

	promHandler(devs, values, time.Minute).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("got status %d", rec.Code)
	}

	if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain; version=0.0.4") {
		t.Errorf("got content type %q", got)
	}

	want := `# HELP inverter_up Whether the device could be read
# TYPE inverter_up gauge
inverter_up{device="inv"} 0
# HELP jk_bms_bt_battery_voltage Battery voltage
# TYPE jk_bms_bt_battery_voltage gauge
jk_bms_bt_battery_voltage{device="garage"} 53.5
jk_bms_bt_battery_voltage{device="house"} 48.2
# HELP jk_bms_bt_up Whether the device could be read
# TYPE jk_bms_bt_up gauge
jk_bms_bt_up{device="garage"} 1
jk_bms_bt_up{device="house"} 1
jk_bms_bt_up{device="shed"} 0
`

	if got := rec.Body.String(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestNewPromDevices(t *testing.T) {

	t.Run("sorted by name, with the type of the device", func(t *testing.T) {

		devs, err := newPromDevices(conf.DevicesConf{
			"b": conf.InverterBtConf{Mac: "00:00:00:00:00:01"},
			"a": conf.JkBmsBtConf{Mac: "00:00:00:00:00:02", Protocol: "jk02_24s"},
		})

		if err != nil {
			t.Fatal(err)
		}

		if len(devs) != 2 || devs[0].name != "a" || devs[1].name != "b" {
			t.Fatalf("got %+v", devs)
		}

		if devs[0].kind != "jk-bms-bt" || devs[1].kind != "inverter" {
			t.Errorf("got the types %q and %q", devs[0].kind, devs[1].kind)
		}
	})

	t.Run("a Solarman inverter", func(t *testing.T) {

		devs, err := newPromDevices(conf.DevicesConf{
			"deye": conf.SolarmanConf{Address: "192.168.1.24", Serial: 123456789, Model: "deye-sg03lp1"},
		})

		if err != nil {
			t.Fatal(err)
		}

		// The type is the prefix of its metrics, like solarman_battery_percent.
		if len(devs) != 1 || devs[0].kind != "solarman" {
			t.Errorf("got %+v", devs)
		}
	})

	t.Run("the names can be any text", func(t *testing.T) {

		_, err := newPromDevices(conf.DevicesConf{
			"a-b": conf.InverterBtConf{},
			"a_b": conf.InverterBtConf{},
		})

		if err != nil {
			t.Error(err)
		}
	})

	t.Run("errors", func(t *testing.T) {

		tests := []struct {
			name string
			cfg  conf.DevicesConf
			want string
		}{
			{"no devices", conf.DevicesConf{}, "no devices"},
			{"invalid device", conf.DevicesConf{"bms": conf.JkBmsBtConf{Protocol: "unknown"}}, `device "bms"`},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {

				_, err := newPromDevices(tt.cfg)

				if err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Errorf("got error %v, want one with %q", err, tt.want)
				}
			})
		}
	})
}
