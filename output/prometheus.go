package output

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"watch-power-bt/metrics"
)

// PrometheusOutput collects the metrics of any number of devices and writes them in the Prometheus text
// format. The name of a metric starts with the type of its device, like "jk_bms_bt_battery_voltage", and
// the name of the device is the label "device". The devices of the same type share their metrics:
// the help and the type of a metric are written once, followed by the sample of every device.
type PrometheusOutput struct {
	writer   io.Writer
	families map[string]*prometheusFamily
}

// prometheusFamily is a metric with the sample of every device that has it.
type prometheusFamily struct {
	help    string
	kind    string
	samples []prometheusSample
}

type prometheusSample struct {
	device string
	labels []metrics.Label
	value  string
}

// NewPrometheusOutput writes the metrics to writer when Flush is called.
func NewPrometheusOutput(writer io.Writer) *PrometheusOutput {
	return &PrometheusOutput{
		writer:   writer,
		families: map[string]*prometheusFamily{},
	}
}

// Add adds the device as up and every metric of type Counter, Gauge and Bool. A Bool is 1 or 0.
// A String is not a number, so it is not a Prometheus metric and is left out.
func (p *PrometheusOutput) Add(deviceType, device string, list []metrics.Metric) {

	p.add(deviceType, device, "up", "Whether the device could be read", "gauge", "1", nil)

	for _, m := range list {

		var kind string

		switch m.Type {
		case metrics.Counter:
			kind = "counter"
		case metrics.Gauge, metrics.Bool:
			kind = "gauge"
		default:
			continue
		}

		value, ok := prometheusValue(m.Value)

		if !ok {
			continue
		}

		p.add(deviceType, device, m.Name, m.Description, kind, value, m.Labels)
	}
}

// AddDown adds the device as not up, for a device that could not be read.
func (p *PrometheusOutput) AddDown(deviceType, device string) {
	p.add(deviceType, device, "up", "Whether the device could be read", "gauge", "0", nil)
}

func (p *PrometheusOutput) add(deviceType, device, name, help, kind, value string, labels []metrics.Label) {

	full := PrometheusName(deviceType, name)

	family, ok := p.families[full]

	if !ok {
		family = &prometheusFamily{help: help, kind: kind}
		p.families[full] = family
	}

	family.samples = append(family.samples, prometheusSample{device: device, labels: labels, value: value})
}

// Flush writes everything that was added, sorted by the name of the metric.
func (p *PrometheusOutput) Flush() error {

	names := make([]string, 0, len(p.families))

	for name := range p.families {
		names = append(names, name)
	}

	sort.Strings(names)

	for _, name := range names {

		family := p.families[name]

		_, err := fmt.Fprintf(p.writer, "# HELP %s %s\n# TYPE %s %s\n", name, prometheusHelp.Replace(family.help), name, family.kind)

		if err != nil {
			return err
		}

		for _, sample := range family.samples {

			_, err = fmt.Fprintf(p.writer, "%s{%s} %s\n", name, sample.labelText(), sample.value)

			if err != nil {
				return err
			}
		}
	}

	return nil
}

// labelText is the labels of the sample as they are written between the braces: the device first, then the
// labels of the metric, like device="bms",cell="01".
func (s prometheusSample) labelText() string {

	var text strings.Builder

	fmt.Fprintf(&text, "device=\"%s\"", prometheusLabel.Replace(s.device))

	for _, label := range s.labels {
		fmt.Fprintf(&text, ",%s=\"%s\"", PrometheusName(label.Name), prometheusLabel.Replace(label.Value))
	}

	return text.String()
}

// prometheusHelp escapes the text of a help line.
var prometheusHelp = strings.NewReplacer(`\`, `\\`, "\n", `\n`)

// prometheusLabel escapes the value of a label.
var prometheusLabel = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// PrometheusName joins the parts with underscores, any character that a metric name cannot have
// is replaced by an underscore.
func PrometheusName(parts ...string) string {

	name := strings.Map(func(r rune) rune {

		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			return r
		default:
			return '_'
		}
	}, strings.Join(parts, "_"))

	// A metric name must not start with a digit.
	if name != "" && name[0] >= '0' && name[0] <= '9' {
		return "_" + name
	}

	return name
}

// prometheusValue returns the sample value of a number or boolean, ok is false for any other value.
func prometheusValue(value interface{}) (string, bool) {

	switch v := value.(type) {
	case float32:
		return strconv.FormatFloat(float64(v), 'g', -1, 32), true
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64), true
	case int:
		return strconv.FormatInt(int64(v), 10), true
	case int8:
		return strconv.FormatInt(int64(v), 10), true
	case int16:
		return strconv.FormatInt(int64(v), 10), true
	case int32:
		return strconv.FormatInt(int64(v), 10), true
	case int64:
		return strconv.FormatInt(v, 10), true
	case uint:
		return strconv.FormatUint(uint64(v), 10), true
	case uint8:
		return strconv.FormatUint(uint64(v), 10), true
	case uint16:
		return strconv.FormatUint(uint64(v), 10), true
	case uint32:
		return strconv.FormatUint(uint64(v), 10), true
	case uint64:
		return strconv.FormatUint(v, 10), true
	case bool:
		if v {
			return "1", true
		}

		return "0", true
	default:
		return "", false
	}
}
