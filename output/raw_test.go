package output

import (
	"bytes"
	"testing"

	"watch-power-bt/metrics"
)

func TestRawOutputWrite(t *testing.T) {

	var buf bytes.Buffer

	metrics := []metrics.Metric{
		{Def: metrics.NewString("mode", "Work mode"), Value: "L"},
		{Def: metrics.NewGauge("battery_voltage", "Battery voltage in V", "%.1f"), Value: float32(53.692)},
		{Def: metrics.NewCounter("cycle_count", "Number of cycles", "%d"), Value: uint32(3)},
		{Def: metrics.NewGauge("battery_percent", "State of charge in %", "%d"), Value: uint8(99)},
		{Def: metrics.NewBool("charging_enabled", "Charging is allowed"), Value: true},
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

func TestRawOutputWriteLabels(t *testing.T) {

	var buf bytes.Buffer

	cell := metrics.NewGauge("cell_voltage", "Voltage of the cell", "%.3f V")

	err := NewRawOutput(&buf).Write([]metrics.Metric{
		{Def: cell.WithLabels(metrics.Label{Name: "cell", Value: "02"}), Value: float32(3.2)},
		{Def: cell.WithLabels(metrics.Label{Name: "cell", Value: "01"}), Value: float32(3.1)},
	})

	if err != nil {
		t.Fatal(err)
	}

	want := "cell_voltage{cell=\"01\"}: 3.100 V\ncell_voltage{cell=\"02\"}: 3.200 V\n"

	if got := buf.String(); got != want {
		t.Errorf("got %q, want %q", got, want)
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
