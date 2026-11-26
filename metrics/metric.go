// Package metrics describes the values that the devices report.
package metrics

import (
	"fmt"
	"strings"
)

// MetricType is the kind of a metric.
type MetricType int

const (
	// Counter is a number that only grows, like a number of cycles or the time that the device has been running.
	Counter MetricType = iota + 1
	// Gauge is a number that goes up and down, like a voltage or a temperature.
	Gauge
	// Bool is true or false, like a switch that is on or off.
	Bool
	// String is text.
	String
)

func (t MetricType) String() string {

	switch t {
	case Counter:
		return "counter"
	case Gauge:
		return "gauge"
	case Bool:
		return "bool"
	case String:
		return "string"
	default:
		return fmt.Sprintf("MetricType(%d)", int(t))
	}
}

// Label tells apart the metrics that have the same name, like the cell of a cell voltage.
type Label struct {
	Name  string
	Value string
}

// Def describes a metric: what it is called, what it means, its type and how its value is written as text.
type Def struct {
	Name        string
	Description string
	Type        MetricType

	// Format is the fmt format of the value, with its unit, like "%.3f V" or "%d %%". An empty format is "%v".
	Format string

	// Labels tell apart the metrics that share a name, like cell_voltage of every cell. Most metrics have none.
	Labels []Label
}

// WithLabels returns the description with the labels. The description it is called on is not changed.
func (d Def) WithLabels(labels ...Label) Def {

	d.Labels = labels

	return d
}

// Key identifies the metric: its name, followed by its labels in braces when it has some, like
// cell_voltage{cell="01"}. Two metrics of a device never have the same key.
func (d Def) Key() string {

	if len(d.Labels) == 0 {
		return d.Name
	}

	var key strings.Builder

	key.WriteString(d.Name)
	key.WriteByte('{')

	for i, label := range d.Labels {

		if i > 0 {
			key.WriteByte(',')
		}

		fmt.Fprintf(&key, "%s=%q", label.Name, label.Value)
	}

	key.WriteByte('}')

	return key.String()
}

// NewCounter describes a metric of type Counter.
func NewCounter(name, description, format string) Def {
	return Def{Name: name, Description: description, Type: Counter, Format: format}
}

// NewGauge describes a metric of type Gauge.
func NewGauge(name, description, format string) Def {
	return Def{Name: name, Description: description, Type: Gauge, Format: format}
}

// NewBool describes a metric of type Bool.
func NewBool(name, description string) Def {
	return Def{Name: name, Description: description, Type: Bool, Format: "%t"}
}

// NewString describes a metric of type String.
func NewString(name, description string) Def {
	return Def{Name: name, Description: description, Type: String, Format: "%s"}
}

// Metric is a value that a device reported, with its description.
type Metric struct {
	Def

	// Value is a float32 or an unsigned or signed integer for a Counter and a Gauge,
	// a bool for a Bool and a string for a String.
	Value interface{}
}

// String returns the value written as text with the format of the metric, like "53.692 V".
// It makes Metric a fmt.Stringer.
func (m Metric) String() string {

	format := m.Format

	if format == "" {
		format = "%v"
	}

	return fmt.Sprintf(format, m.Value)
}

// Values returns the values of the metrics by key, which is the name for a metric without labels.
func Values(metrics []Metric) map[string]interface{} {

	values := make(map[string]interface{}, len(metrics))

	for _, m := range metrics {
		values[m.Key()] = m.Value
	}

	return values
}
