package conf

import (
	"fmt"
	"time"

	"gopkg.in/yaml.v3"
)

// Device types, the value of the "type" key of a device.
const (
	DeviceTypeInverter = "inverter"
	DeviceTypeJkBmsBt  = "jk-bms-bt"
)

// RootConf is the root of the YAML configuration file.
type RootConf struct {
	Output  OutputConf  `yaml:"output"`
	Devices DevicesConf `yaml:"devices"`
}

// OutputConf holds the settings of the outputs.
type OutputConf struct {
	Mqtt MqttConf `yaml:"mqtt"`
}

// MqttConf holds the MQTT broker settings.
type MqttConf struct {
	Host string `yaml:"host"`
	Port int    `yaml:"port"`
	User string `yaml:"user"`
	Pass string `yaml:"pass"`
}

// DeviceConf is the configuration of a device. The settings depend on the device type,
// use a type switch on the concrete type (InverterBtConf, JkBmsBtConf) to read them.
type DeviceConf interface {
	DeviceType() string
}

// InverterBtConf is the configuration of a device of type DeviceTypeInverter.
type InverterBtConf struct {
	Mac string `yaml:"mac"`

	// Interval is how often a stream reads the inverter, written as a duration like "10s". A value that is
	// not set (zero) uses the default of the device.
	Interval time.Duration `yaml:"interval"`
}

func (InverterBtConf) DeviceType() string { return DeviceTypeInverter }

// JkBmsBtConf is the configuration of a device of type DeviceTypeJkBmsBt.
type JkBmsBtConf struct {
	Mac      string `yaml:"mac"`
	Protocol string `yaml:"proto"`

	// Timeouts, written as durations like "5s". A value that is not set (zero) uses the default of the device.
	InfoTimeout      time.Duration `yaml:"info_timeout"`
	CellDataTimeout  time.Duration `yaml:"cell_data_timeout"`
	ServicesTimeout  time.Duration `yaml:"services_timeout"`
	DiscoveryTimeout time.Duration `yaml:"discovery_timeout"`

	// Interval is the shortest time between the metrics that a stream sends, the records that the BMS
	// sends in between are skipped. A value that is not set (zero) uses the default of the device.
	Interval time.Duration `yaml:"interval"`

	// ConnectAttempts is how many times to try to connect. A value that is not set (zero) uses the default of the device.
	ConnectAttempts int `yaml:"connect_attempts"`
}

func (JkBmsBtConf) DeviceType() string { return DeviceTypeJkBmsBt }

// DevicesConf maps the device name to its configuration.
type DevicesConf map[string]DeviceConf

// UnmarshalYAML decodes every device into the configuration type selected by its "type" key.
func (d *DevicesConf) UnmarshalYAML(node *yaml.Node) error {

	var nodes map[string]yaml.Node

	err := node.Decode(&nodes)

	if err != nil {
		return err
	}

	devices := make(DevicesConf, len(nodes))

	for name, deviceNode := range nodes {

		device, err := decodeDevice(&deviceNode)

		if err != nil {
			return fmt.Errorf("device %q: %w", name, err)
		}

		devices[name] = device
	}

	*d = devices

	return nil
}

func decodeDevice(node *yaml.Node) (DeviceConf, error) {

	var head struct {
		Type string `yaml:"type"`
	}

	err := node.Decode(&head)

	if err != nil {
		return nil, err
	}

	switch head.Type {

	case DeviceTypeInverter:

		var conf InverterBtConf

		err = node.Decode(&conf)

		return conf, err

	case DeviceTypeJkBmsBt:

		var conf JkBmsBtConf

		err = node.Decode(&conf)

		return conf, err

	case "":
		return nil, fmt.Errorf("missing type")

	default:
		return nil, fmt.Errorf("unknown type %q", head.Type)
	}
}
