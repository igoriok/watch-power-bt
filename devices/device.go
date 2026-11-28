package devices

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"watch-power-bt/conf"
	"watch-power-bt/metrics"
)

// Device is a device that can be read. A stream of it is started with Stream, which reads it every
// interval. A device that keeps something open between its reads, like a connection, also has a
// Close method, which Stream calls at the end.
type Device interface {
	// Read returns the current metrics of the device. It stops when ctx is done.
	Read(ctx context.Context) ([]metrics.Metric, error)

	// Interval is how often a stream reads the device.
	Interval() time.Duration
}

// New creates the device that the configuration is of. The device logs to logger, adding the attribute component
// with its type.
func New(cfg conf.DeviceConf, logger *slog.Logger) (Device, error) {

	switch c := cfg.(type) {
	case conf.InverterBtConf:
		return NewInvertorBtDevice(c, logger)
	case conf.JkBmsBtConf:
		return NewJkBmsBtDevice(c, logger)
	case conf.SolarmanConf:
		return NewSolarmanDevice(c, logger)
	case nil:
		return nil, fmt.Errorf("no device configuration")
	default:
		return nil, fmt.Errorf("unsupported device type %q", cfg.DeviceType())
	}
}
