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
	DeviceTypeSolarman = "solarman"
)

// RootConf is the root of the YAML configuration file.
type RootConf struct {
	Log     LogConf     `yaml:"log"`
	Output  OutputConf  `yaml:"output"`
	Devices DevicesConf `yaml:"devices"`
}

// LogConf holds the settings of the log.
type LogConf struct {

	// Level is the lowest level that is logged: debug, info, warn or error. A value that is not set (empty) is info.
	// The --log-level flag wins over it.
	Level string `yaml:"level"`

	// File is the path of a file that the log is also written to, besides stderr. The messages are appended to it,
	// it is created when it does not exist, and it is never rotated or truncated. A value that is not set (empty)
	// writes to stderr only.
	File string `yaml:"file"`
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

	// ConnectAttempts is how many times to try to connect. A value that is not set (zero) uses the default of the device.
	ConnectAttempts int `yaml:"connect_attempts"`
}

func (JkBmsBtConf) DeviceType() string { return DeviceTypeJkBmsBt }

// SolarmanConf is the configuration of a device of type DeviceTypeSolarman, an inverter that is read
// through its Solarman Wi-Fi data logger.
type SolarmanConf struct {
	// Address is the host name or the IP address of the data logger.
	Address string `yaml:"address"`

	// Serial is the serial number of the data logger, which is printed on it. It is not the one of the inverter.
	Serial uint32 `yaml:"serial"`

	// Port is the TCP port of the data logger. A value that is not set (zero) is 8899.
	Port int `yaml:"port"`

	// SlaveID is the Modbus slave id of the inverter. A value that is not set (zero) is 1.
	SlaveID uint8 `yaml:"slave_id"`

	// Model selects the registers of the inverter: "deye-sg01lp1", "deye-sg02lp1", "deye-sg03lp1" or "deye-sg05lp1".
	// With the suffix "-bms", like "deye-sg03lp1-bms", it reads the data of the battery management system too, which
	// only an inverter with a battery that talks to it has. It is required, because the registers differ between
	// the models.
	Model string `yaml:"model"`

	// MaxRegisters is the most registers that one request asks for, a block of registers that is larger is
	// read with several requests. Some inverters time out on large requests, the SG03LP1 on more than 16.
	// A value that is not set (zero) uses the default of the device. It must not be more than 125.
	MaxRegisters int `yaml:"max_registers"`

	// Timeout is how long to wait for the connection and for every answer, written as a duration like "10s".
	// A value that is not set (zero) uses the default of the device.
	Timeout time.Duration `yaml:"timeout"`

	// Interval is how often a stream reads the inverter. A value that is not set (zero) uses the default of the device.
	// The registers that change slowly are read less often, however short the interval is: the energy counters and
	// the temperatures every 30 seconds, the data of the battery management system every minute.
	Interval time.Duration `yaml:"interval"`
}

func (SolarmanConf) DeviceType() string { return DeviceTypeSolarman }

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

	case DeviceTypeSolarman:

		var conf SolarmanConf

		err = node.Decode(&conf)

		return conf, err

	case "":
		return nil, fmt.Errorf("missing type")

	default:
		return nil, fmt.Errorf("unknown type %q", head.Type)
	}
}
