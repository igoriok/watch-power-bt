package output

import (
	"bytes"
	"testing"

	"watch-power-bt/metric"
)

func TestRawOutputWrite(t *testing.T) {

	var buf bytes.Buffer

	metrics := []metric.Metric{
		{Def: metric.NewString("mode", "Work mode"), Value: "L"},
		{Def: metric.NewGauge("battery_voltage", "Battery voltage in V", "%.1f"), Value: float32(53.692)},
		{Def: metric.NewCounter("cycle_count", "Number of cycles", "%d"), Value: uint32(3)},
		{Def: metric.NewGauge("battery_percent", "State of charge in %", "%d"), Value: uint8(99)},
		{Def: metric.NewBool("charging_enabled", "Charging is allowed"), Value: true},
	}

	err := NewRawOutput(&buf).Write(metrics)

	if err != nil {
		t.Fatal(err)
	}

	// Sorted by name, every value written with the format of its metric.
	want := "battery_percent: 99\nbattery_voltage: 53.7\ncharging_enabled: true\ncycle_count: 3\nmode: L\n"

	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}

	if metrics[0].Name != "mode" {
		t.Error("the metrics that were given must not be reordered")
	}
}

func TestRawOutputWriteEmpty(t *testing.T) {

	var buf bytes.Buffer

	if err := NewRawOutput(&buf).Write(nil); err != nil {
		t.Fatal(err)
	}

	if buf.Len() != 0 {
		t.Errorf("got %q, want no output", buf.String())
	}
}
