package conf

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const sampleConfig = `
output:
  mqtt:
    host: broker.local
    port: 1883
    user: me
    pass: secret
devices:
  battery:
    type: jk-bms-bt
    mac: aa:bb:cc:dd:ee:ff
    proto: jk02_32s
  inverter:
    type: inverter
    mac: 11:22:33:44:55:66
`

func TestRootConfUnmarshal(t *testing.T) {

	var got RootConf

	err := yaml.Unmarshal([]byte(sampleConfig), &got)

	if err != nil {
		t.Fatal(err)
	}

	want := RootConf{
		Output: OutputConf{
			Mqtt: MqttConf{Host: "broker.local", Port: 1883, User: "me", Pass: "secret"},
		},
		Devices: DevicesConf{
			"battery":  JkBmsBtConf{Mac: "aa:bb:cc:dd:ee:ff", Protocol: "jk02_32s"},
			"inverter": InverterBtConf{Mac: "11:22:33:44:55:66"},
		},
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestJkBmsBtConfSettings(t *testing.T) {

	const timeoutsConfig = `
devices:
  battery:
    type: jk-bms-bt
    mac: aa:bb:cc:dd:ee:ff
    proto: jk02_32s
    info_timeout: 7s
    cell_data_timeout: 1m30s
    services_timeout: 500ms
    discovery_timeout: 45s
    connect_attempts: 5
`

	var got RootConf

	err := yaml.Unmarshal([]byte(timeoutsConfig), &got)

	if err != nil {
		t.Fatal(err)
	}

	want := JkBmsBtConf{
		Mac:              "aa:bb:cc:dd:ee:ff",
		Protocol:         "jk02_32s",
		InfoTimeout:      7 * time.Second,
		CellDataTimeout:  90 * time.Second,
		ServicesTimeout:  500 * time.Millisecond,
		DiscoveryTimeout: 45 * time.Second,
		ConnectAttempts:  5,
	}

	if !reflect.DeepEqual(got.Devices["battery"], want) {
		t.Errorf("got %+v, want %+v", got.Devices["battery"], want)
	}
}

func TestSolarmanConfUnmarshal(t *testing.T) {

	const solarmanConfig = `
devices:
  inverter:
    type: solarman
    address: 192.168.1.24
    serial: 2612749371
    port: 8898
    slave_id: 2
    model: deye-sg02lp1
    max_registers: 16
    timeout: 5s
    interval: 30s
    keep_open: true
    disable_bms: true
  minimal:
    type: solarman
    address: logger.local
    serial: 123456789
`

	var got RootConf

	if err := yaml.Unmarshal([]byte(solarmanConfig), &got); err != nil {
		t.Fatal(err)
	}

	want := DevicesConf{
		"inverter": SolarmanConf{
			Address:      "192.168.1.24",
			Serial:       2612749371,
			Port:         8898,
			SlaveID:      2,
			Model:        "deye-sg02lp1",
			MaxRegisters: 16,
			Timeout:      5 * time.Second,
			Interval:     30 * time.Second,
			KeepOpen:     true,
			DisableBMS:   true,
		},
		// What is not set stays zero, the device applies its defaults.
		"minimal": SolarmanConf{Address: "logger.local", Serial: 123456789},
	}

	if !reflect.DeepEqual(got.Devices, want) {
		t.Errorf("got %+v, want %+v", got.Devices, want)
	}

	if got.Devices["minimal"].DeviceType() != DeviceTypeSolarman {
		t.Errorf("got the type %q", got.Devices["minimal"].DeviceType())
	}
}

func TestDeviceIntervalUnmarshal(t *testing.T) {

	const intervalConfig = `
devices:
  battery:
    type: jk-bms-bt
    mac: aa:bb:cc:dd:ee:ff
    proto: jk02_24s
    interval: 5s
  inverter:
    type: inverter
    mac: 11:22:33:44:55:66
    interval: 1m
`

	var got RootConf

	if err := yaml.Unmarshal([]byte(intervalConfig), &got); err != nil {
		t.Fatal(err)
	}

	if battery := got.Devices["battery"].(JkBmsBtConf); battery.Interval != 5*time.Second {
		t.Errorf("got the interval %v of the battery, want 5s", battery.Interval)
	}

	if inverter := got.Devices["inverter"].(InverterBtConf); inverter.Interval != time.Minute {
		t.Errorf("got the interval %v of the inverter, want 1m", inverter.Interval)
	}
}

func TestDevicesConfUnmarshalErrors(t *testing.T) {

	tests := []struct {
		name string
		yaml string
		want string
	}{
		{"unknown type", "devices:\n  a:\n    type: toaster\n    mac: x\n", `device "a": unknown type "toaster"`},
		{"missing type", "devices:\n  a:\n    mac: x\n", `device "a": missing type`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			var got RootConf

			err := yaml.Unmarshal([]byte(tt.yaml), &got)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got error %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestDeviceType(t *testing.T) {

	tests := map[DeviceConf]string{
		InverterBtConf{}: DeviceTypeInverter,
		JkBmsBtConf{}:    DeviceTypeJkBmsBt,
	}

	for conf, want := range tests {
		if got := conf.DeviceType(); got != want {
			t.Errorf("%T: got %q, want %q", conf, got, want)
		}
	}
}
