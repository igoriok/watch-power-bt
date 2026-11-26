package devices

import (
	"context"
	"fmt"

	"watch-power-bt/conf"
	"watch-power-bt/metrics"
)

// Device is a device that can be read.
type Device interface {
	// Read reads the device once and returns its metrics.
	Read() ([]metrics.Metric, error)

	// Stream sends the metrics of the device to emit every time it has new ones, at most once per
	// the interval of its configuration. It returns nil when ctx is done and the error when the stream
	// fails, in which case the caller starts it again.
	Stream(ctx context.Context, emit func([]metrics.Metric)) error
}

// New creates the device that the configuration is of.
func New(cfg conf.DeviceConf) (Device, error) {

	switch c := cfg.(type) {
	case conf.InverterBtConf:
		return NewInvertorBtDevice(c)
	case conf.JkBmsBtConf:
		return NewJkBmsBtDevice(c)
	case conf.SolarmanConf:
		return NewSolarmanDevice(c)
	case nil:
		return nil, fmt.Errorf("no device configuration")
	default:
		return nil, fmt.Errorf("unsupported device type %q", cfg.DeviceType())
	}
}
