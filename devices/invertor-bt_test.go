package devices

import (
	"reflect"
	"testing"
	"time"
	"watch-power-bt/conf"
	"watch-power-bt/io"
	"watch-power-bt/metrics"
)

// decode returns the values of the record by name.
func decode(layout io.Layout, value []byte) map[string]interface{} {
	return metrics.Values(layout.Decode(value))
}

func TestInvertorBtMetricsAreDescribed(t *testing.T) {

	for uuid, layout := range invertorBtLayouts {
		for _, s := range layout {

			if s.Metric.Name == "" || s.Metric.Description == "" || s.Metric.Type == 0 || s.Metric.Format == "" {
				t.Errorf("%s: the metric at offset %d is not fully described: %+v", uuid, s.Offset, s.Metric)
			}
		}
	}
}

func TestInvertorBtDeviceLogs(t *testing.T) {

	logger, buf := newTestLog()

	device, err := NewInvertorBtDevice(conf.InverterBtConf{Mac: "00:00:00:00:00:00"}, logger.With("device", "inv"))

	if err != nil {
		t.Fatal(err)
	}

	device.(*invertorBtDevice).logger.Debug("one")

	// The device adds its component to what the caller put on the logger.
	if got, want := buf.String(), "level=DEBUG msg=one device=inv component=inverter-bt\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNewInvertorBtDevice(t *testing.T) {

	if _, err := NewInvertorBtDevice(conf.InverterBtConf{Mac: "00:00:00:00:00:00"}, discardLog); err != nil {
		t.Error(err)
	}
}

func TestNewInvertorBtDeviceInterval(t *testing.T) {

	t.Run("default", func(t *testing.T) {

		device, err := NewInvertorBtDevice(conf.InverterBtConf{Mac: "00:00:00:00:00:00"}, discardLog)

		if err != nil {
			t.Fatal(err)
		}

		if got := device.(*invertorBtDevice).interval; got != invertorBtDefaultInterval {
			t.Errorf("got %v, want %v", got, invertorBtDefaultInterval)
		}
	})

	t.Run("configured", func(t *testing.T) {

		device, err := NewInvertorBtDevice(conf.InverterBtConf{Mac: "00:00:00:00:00:00", Interval: 3 * time.Second}, discardLog)

		if err != nil {
			t.Fatal(err)
		}

		if got := device.(*invertorBtDevice).interval; got != 3*time.Second {
			t.Errorf("got %v, want 3s", got)
		}
	})

	t.Run("negative", func(t *testing.T) {

		if _, err := NewInvertorBtDevice(conf.InverterBtConf{Interval: -time.Second}, discardLog); err == nil {
			t.Error("expected an error")
		}
	})
}

func TestInvertorBtLayouts(t *testing.T) {

	t.Run("0x2A03", func(t *testing.T) {

		value := []byte{
			0x78, 0x09, // 242.4 V
			0xf4, 0x01, // 50.0 Hz
			0x78, 0x09,
			0xf4, 0x01,
			0x64, 0x00, // 100
			0x32, 0x00,
			0x0a, 0x00,
			0x30, 0x01,
			0x28, 0x14, // 51.60 V
			0x05, 0x00,
		}

		got := decode(invertorBtLayouts[CHAR_0X2A03], value)

		if got["ac_input_voltage"] != float32(242.4) || got["battery_voltage"] != float32(51.6) || got["bus_voltage"] != uint16(304) {
			t.Errorf("got %v", got)
		}

		if len(got) != 10 {
			t.Errorf("got %d values, want 10", len(got))
		}
	})

	t.Run("0x2A04 reports the AC input power only when byte 13 is 1", func(t *testing.T) {

		value := make([]byte, 16)
		value[6] = 0b101
		value[12] = 'L'
		value[14] = 0x2a

		got := decode(invertorBtLayouts[CHAR_0X2A04], value)

		if _, ok := got["ac_input_power"]; ok {
			t.Errorf("got an AC input power: %v", got)
		}

		if got["status"] != "101" || got["mode"] != "L" {
			t.Errorf("got %v", got)
		}

		value[13] = 1

		got = decode(invertorBtLayouts[CHAR_0X2A04], value)

		if got["ac_input_power"] != uint16(0x2a) {
			t.Errorf("got %v", got)
		}
	})

	t.Run("0x2A05", func(t *testing.T) {

		got := decode(invertorBtLayouts[CHAR_0X2A05], make([]byte, 16))

		want := []string{
			"nominal_ac_input_voltage", "nominal_ac_input_current", "rated_battery_voltage",
			"nominal_ac_output_voltage", "nominal_ac_output_frequency", "nominal_ac_output_current",
			"nominal_ac_output_apparent_power", "nominal_ac_output_active_power",
		}

		var keys []string

		for _, key := range want {
			if _, ok := got[key]; ok {
				keys = append(keys, key)
			}
		}

		if !reflect.DeepEqual(keys, want) || len(got) != len(want) {
			t.Errorf("got %v", got)
		}
	})
}
