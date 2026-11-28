package devices

import (
	"context"
	"fmt"
	"log/slog"

	"watch-power-bt/conf"
	"watch-power-bt/metrics"
)

// Device is a device that can be read once and streamed.
type Device interface {
	// Read returns the current metrics of the device. It stops when ctx is done.
	Read(ctx context.Context) ([]metrics.Metric, error)

	// Stream sends the metrics of the device to emit as they arrive, until ctx is done or the stream fails. It
	// blocks until then. It returns nil when ctx is done and the error when the stream fails, which the caller
	// answers by starting it again. What the device keeps open is closed before it returns. emit is called on
	// the goroutine of Stream, one call at a time.
	Stream(ctx context.Context, emit func([]metrics.Metric)) error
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
