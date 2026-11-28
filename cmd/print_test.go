package cmd

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"watch-power-bt/conf"
	"watch-power-bt/metrics"
)

func TestPrintDevices(t *testing.T) {

	t.Run("prints every device with its name in front of the keys", func(t *testing.T) {

		var out bytes.Buffer

		bms := []metrics.Metric{
			{Def: metrics.NewGauge("battery_voltage", "Battery voltage in V", "%.1f"), Value: float32(53.46)},
			{Def: metrics.NewCounter("cycle_count", "Number of cycles", "%d"), Value: uint32(7)},
		}

		err := printDevices(context.Background(), &out, []namedDevice{
			{name: "bms", device: fakeDevice{metrics: bms}},
			{name: "inv", device: fakeDevice{metrics: []metrics.Metric{
				{Def: metrics.NewGauge("ac_input_voltage", "AC input voltage in V", "%.1f"), Value: float32(230.1)},
			}}},
		})

		if err != nil {
			t.Fatal(err)
		}

		want := "bms_battery_voltage: 53.5\nbms_cycle_count: 7\ninv_ac_input_voltage: 230.1\n"

		if bms[0].Name != "battery_voltage" {
			t.Error("the metrics of the device must not be changed")
		}

		if got := out.String(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("a device that fails does not stop the others", func(t *testing.T) {

		var out bytes.Buffer

		err := printDevices(context.Background(), &out, []namedDevice{
			{name: "bms", device: fakeDevice{err: errors.New("not found")}},
			{name: "inv", device: fakeDevice{metrics: []metrics.Metric{{Def: metrics.NewString("mode", "Work mode"), Value: "L"}}}},
		})

		if err == nil || !strings.Contains(err.Error(), `read "bms": not found`) {
			t.Errorf("got error %v", err)
		}

		if got, want := out.String(), "inv_mode: L\n"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

func TestFindDevice(t *testing.T) {

	configured := conf.DevicesConf{
		"inv": conf.InverterBtConf{Mac: "00:00:00:00:00:01"},
		"bms": conf.JkBmsBtConf{Mac: "00:00:00:00:00:02", Protocol: "jk02_24s"},
		"bad": conf.JkBmsBtConf{Protocol: "unknown"},
	}

	t.Run("creates the named device", func(t *testing.T) {

		if _, err := findDevice(configured, "bms", discardLog); err != nil {
			t.Error(err)
		}
	})

	t.Run("unknown name lists the configured ones", func(t *testing.T) {

		_, err := findDevice(configured, "nope", discardLog)

		if err == nil || !strings.Contains(err.Error(), `unknown device "nope"`) || !strings.Contains(err.Error(), "bad, bms, inv") {
			t.Errorf("got error %v", err)
		}
	})

	t.Run("invalid device names it", func(t *testing.T) {

		_, err := findDevice(configured, "bad", discardLog)

		if err == nil || !strings.Contains(err.Error(), `device "bad"`) {
			t.Errorf("got error %v", err)
		}
	})
}
