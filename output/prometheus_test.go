package output

import (
	"bytes"
	"testing"

	"watch-power-bt/metrics"
)

func TestPrometheusOutput(t *testing.T) {

	t.Run("the device type is the prefix and the device name is a label", func(t *testing.T) {

		var buf bytes.Buffer

		p := NewPrometheusOutput(&buf)

		p.Add("jk-bms-bt", "bms", []metrics.Metric{
			{Def: metrics.NewGauge("battery_voltage", "Battery voltage", "%.3f V"), Value: float32(53.692)},
			{Def: metrics.NewCounter("cycle_count", "Number of cycles", "%d"), Value: uint32(7)},
			{Def: metrics.NewGauge("battery_percent", "State of charge", "%d %%"), Value: uint8(99)},
			{Def: metrics.NewBool("charging_enabled", "Charging is allowed"), Value: true},
			{Def: metrics.NewBool("heating", "Heating is on"), Value: false},
			{Def: metrics.NewGauge("temperature", "Temperature", "%d °C"), Value: int16(-5)},
			{Def: metrics.NewString("errors", "Errors"), Value: "Wire resistance"},
		})

		if err := p.Flush(); err != nil {
			t.Fatal(err)
		}

		want := `# HELP jk_bms_bt_battery_percent State of charge
# TYPE jk_bms_bt_battery_percent gauge
jk_bms_bt_battery_percent{device="bms"} 99
# HELP jk_bms_bt_battery_voltage Battery voltage
# TYPE jk_bms_bt_battery_voltage gauge
jk_bms_bt_battery_voltage{device="bms"} 53.692
# HELP jk_bms_bt_charging_enabled Charging is allowed
# TYPE jk_bms_bt_charging_enabled gauge
jk_bms_bt_charging_enabled{device="bms"} 1
# HELP jk_bms_bt_cycle_count Number of cycles
# TYPE jk_bms_bt_cycle_count counter
jk_bms_bt_cycle_count{device="bms"} 7
# HELP jk_bms_bt_heating Heating is on
# TYPE jk_bms_bt_heating gauge
jk_bms_bt_heating{device="bms"} 0
# HELP jk_bms_bt_temperature Temperature
# TYPE jk_bms_bt_temperature gauge
jk_bms_bt_temperature{device="bms"} -5
# HELP jk_bms_bt_up Whether the device could be read
# TYPE jk_bms_bt_up gauge
jk_bms_bt_up{device="bms"} 1
`

		if got := buf.String(); got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("the labels of a metric follow the device", func(t *testing.T) {

		var buf bytes.Buffer

		p := NewPrometheusOutput(&buf)

		cell := metrics.NewGauge("cell_voltage", "Voltage of the cell", "%.3f V")

		p.Add("jk-bms-bt", "bms", []metrics.Metric{
			{Def: cell.WithLabels(metrics.Label{Name: "cell", Value: "01"}), Value: float32(3.126)},
			{Def: cell.WithLabels(metrics.Label{Name: "cell", Value: "02"}), Value: float32(3.13)},
		})

		if err := p.Flush(); err != nil {
			t.Fatal(err)
		}

		// One help and type for the metric, a sample for every cell.
		want := `# HELP jk_bms_bt_cell_voltage Voltage of the cell
# TYPE jk_bms_bt_cell_voltage gauge
jk_bms_bt_cell_voltage{device="bms",cell="01"} 3.126
jk_bms_bt_cell_voltage{device="bms",cell="02"} 3.13
# HELP jk_bms_bt_up Whether the device could be read
# TYPE jk_bms_bt_up gauge
jk_bms_bt_up{device="bms"} 1
`

		if got := buf.String(); got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("devices of the same type share the help and the type of a metric", func(t *testing.T) {

		var buf bytes.Buffer

		p := NewPrometheusOutput(&buf)

		voltage := metrics.NewGauge("battery_voltage", "Battery voltage", "%.1f V")

		p.Add("jk-bms-bt", "garage", []metrics.Metric{{Def: voltage, Value: float32(53.5)}})
		p.AddDown("jk-bms-bt", "shed")
		p.Add("jk-bms-bt", "house", []metrics.Metric{{Def: voltage, Value: float32(48.2)}})
		p.Add("inverter", "inv", []metrics.Metric{{Def: voltage, Value: float32(51.6)}})

		if err := p.Flush(); err != nil {
			t.Fatal(err)
		}

		want := `# HELP inverter_battery_voltage Battery voltage
# TYPE inverter_battery_voltage gauge
inverter_battery_voltage{device="inv"} 51.6
# HELP inverter_up Whether the device could be read
# TYPE inverter_up gauge
inverter_up{device="inv"} 1
# HELP jk_bms_bt_battery_voltage Battery voltage
# TYPE jk_bms_bt_battery_voltage gauge
jk_bms_bt_battery_voltage{device="garage"} 53.5
jk_bms_bt_battery_voltage{device="house"} 48.2
# HELP jk_bms_bt_up Whether the device could be read
# TYPE jk_bms_bt_up gauge
jk_bms_bt_up{device="garage"} 1
jk_bms_bt_up{device="shed"} 0
jk_bms_bt_up{device="house"} 1
`

		if got := buf.String(); got != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("the device name can be any text", func(t *testing.T) {

		var buf bytes.Buffer

		p := NewPrometheusOutput(&buf)

		p.AddDown("inverter", "my \"main\"\\unit\n1")

		if err := p.Flush(); err != nil {
			t.Fatal(err)
		}

		want := "inverter_up{device=\"my \\\"main\\\"\\\\unit\\n1\"} 0\n"

		if !bytes.Contains(buf.Bytes(), []byte(want)) {
			t.Errorf("got %q, want it to contain %q", buf.String(), want)
		}
	})

	t.Run("the help text is escaped", func(t *testing.T) {

		var buf bytes.Buffer

		p := NewPrometheusOutput(&buf)

		p.Add("d", "x", []metrics.Metric{
			{Def: metrics.NewGauge("m", "line one\nline two \\ end", "%d"), Value: 1},
		})

		if err := p.Flush(); err != nil {
			t.Fatal(err)
		}

		if want := "# HELP d_m line one\\nline two \\\\ end\n"; !bytes.Contains(buf.Bytes(), []byte(want)) {
			t.Errorf("got %q, want it to contain %q", buf.String(), want)
		}
	})

	t.Run("nothing added writes nothing", func(t *testing.T) {

		var buf bytes.Buffer

		if err := NewPrometheusOutput(&buf).Flush(); err != nil || buf.Len() != 0 {
			t.Errorf("got %q, %v", buf.String(), err)
		}
	})

	t.Run("a name does not start with a digit", func(t *testing.T) {

		if got, want := PrometheusName("1st", "voltage"), "_1st_voltage"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}
