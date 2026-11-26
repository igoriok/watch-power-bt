package metrics

import (
	"fmt"
	"testing"
)

func TestNewDef(t *testing.T) {

	tests := []struct {
		def    Def
		typ    MetricType
		format string
	}{
		{NewCounter("cycles", "Charging cycles", "%d"), Counter, "%d"},
		{NewGauge("voltage", "Voltage in V", "%.3f"), Gauge, "%.3f"},
		{NewBool("charging_enabled", "Charging is allowed"), Bool, "%t"},
		{NewString("model", "Device model"), String, "%s"},
	}

	for _, tt := range tests {
		t.Run(tt.def.Name, func(t *testing.T) {

			if tt.def.Type != tt.typ || tt.def.Format != tt.format || tt.def.Description == "" {
				t.Errorf("got %+v", tt.def)
			}
		})
	}
}

func TestMetricString(t *testing.T) {

	tests := []struct {
		name   string
		metric Metric
		want   string
	}{
		{"gauge", Metric{NewGauge("v", "", "%.1f"), float32(53.692)}, "53.7"},
		{"counter", Metric{NewCounter("c", "", "%d"), uint32(7)}, "7"},
		{"bool", Metric{NewBool("b", ""), true}, "true"},
		{"string", Metric{NewString("s", ""), "JK-BMS"}, "JK-BMS"},
		{"no format", Metric{Def{Name: "n"}, 12}, "12"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			if got := tt.metric.String(); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}

			// fmt uses String for a Metric.
			if got := fmt.Sprint(tt.metric); got != tt.want {
				t.Errorf("fmt printed %q, want %q", got, tt.want)
			}
		})
	}
}

func TestValues(t *testing.T) {

	values := Values([]Metric{
		{NewGauge("a", "", "%v"), 1},
		{NewString("b", ""), "x"},
	})

	if len(values) != 2 || values["a"] != 1 || values["b"] != "x" {
		t.Errorf("got %v", values)
	}
}

func TestLabels(t *testing.T) {

	cell := NewGauge("cell_voltage", "Voltage of the cell", "%.3f V")

	first := cell.WithLabels(Label{"cell", "01"})
	second := cell.WithLabels(Label{"cell", "02"})

	t.Run("the key is the name, with the labels when there are some", func(t *testing.T) {

		if got := cell.Key(); got != "cell_voltage" {
			t.Errorf("got %q without labels", got)
		}

		if got, want := first.Key(), `cell_voltage{cell="01"}`; got != want {
			t.Errorf("got %q, want %q", got, want)
		}

		if got, want := cell.WithLabels(Label{"cell", "01"}, Label{"pack", "a"}).Key(), `cell_voltage{cell="01",pack="a"}`; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("the description it is called on is not changed", func(t *testing.T) {

		if len(cell.Labels) != 0 {
			t.Errorf("got the labels %v", cell.Labels)
		}
	})

	t.Run("metrics that share a name have their own value", func(t *testing.T) {

		values := Values([]Metric{{first, float32(3.1)}, {second, float32(3.2)}})

		if len(values) != 2 || values[`cell_voltage{cell="01"}`] != float32(3.1) || values[`cell_voltage{cell="02"}`] != float32(3.2) {
			t.Errorf("got %v", values)
		}
	})
}

func TestTypeString(t *testing.T) {

	for typ, want := range map[MetricType]string{Counter: "counter", Gauge: "gauge", Bool: "bool", String: "string", 0: "MetricType(0)"} {
		if got := typ.String(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
