package devices

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"watch-power-bt/conf"
	"watch-power-bt/io"
	"watch-power-bt/metrics"

	"github.com/godbus/dbus/v5"
	"github.com/muka/go-bluetooth/bluez/profile/adapter"
	"github.com/muka/go-bluetooth/bluez/profile/agent"
	"github.com/muka/go-bluetooth/bluez/profile/device"
)

const (
	CHAR_0X2A01 = "00002a01-0000-1000-8000-00805f9b34fb"
	CHAR_0X2A02 = "00002a02-0000-1000-8000-00805f9b34fb"
	CHAR_0X2A03 = "00002a03-0000-1000-8000-00805f9b34fb"
	CHAR_0X2A04 = "00002a04-0000-1000-8000-00805f9b34fb"
	CHAR_0X2A05 = "00002a05-0000-1000-8000-00805f9b34fb" // (no perm)
	CHAR_0X2A06 = "00002a06-0000-1000-8000-00805f9b34fb"
	CHAR_0X2A07 = "00002a07-0000-1000-8000-00805f9b34fb"
	CHAR_0X2A08 = "00002a08-0000-1000-8000-00805f9b34fb"
	CHAR_0X2A09 = "00002a09-0000-1000-8000-00805f9b34fb"
	CHAR_0X2A0B = "00002a0b-0000-1000-8000-00805f9b34fb"

	CHAR_0X2A0C = "00002a0c-0000-1000-8000-00805f9b34fb"
	CHAR_0X2A0D = "00002a0d-0000-1000-8000-00805f9b34fb"
	CHAR_0X2A0E = "00002a0e-0000-1000-8000-00805f9b34fb" // (optional)

	ACTION_POINTER_INDEX_MASK = 65280
)

// invertorBtLayouts are the layouts of the characteristics that hold the values of the inverter,
// by the UUID of the characteristic.
var invertorBtLayouts = map[string]io.Layout{

	CHAR_0X2A03: {
		io.NewSegment(0, 2, io.UInt16Div(10), metrics.NewGauge("ac_input_voltage", "AC input voltage", "%.1f V")),
		io.NewSegment(2, 2, io.UInt16Div(10), metrics.NewGauge("ac_input_frequency", "AC input frequency", "%.1f Hz")),
		io.NewSegment(4, 2, io.UInt16Div(10), metrics.NewGauge("ac_output_voltage", "AC output voltage", "%.1f V")),
		io.NewSegment(6, 2, io.UInt16Div(10), metrics.NewGauge("ac_output_frequency", "AC output frequency", "%.1f Hz")),
		io.NewSegment(8, 2, io.UInt16, metrics.NewGauge("ac_output_apparent_power", "AC output apparent power", "%d VA")),
		io.NewSegment(10, 2, io.UInt16, metrics.NewGauge("ac_output_active_power", "AC output active power", "%d W")),
		io.NewSegment(12, 2, io.UInt16, metrics.NewGauge("ac_output_load", "AC output load", "%d %%")),
		io.NewSegment(14, 2, io.UInt16, metrics.NewGauge("bus_voltage", "Bus voltage", "%d V")),
		io.NewSegment(16, 2, io.UInt16Div(100), metrics.NewGauge("battery_voltage", "Battery voltage", "%.2f V")),
		io.NewSegment(18, 2, io.UInt16, metrics.NewGauge("battery_charging_current", "Battery charging current", "%d A")),
	},

	CHAR_0X2A04: {
		io.NewSegment(0, 2, io.UInt16, metrics.NewGauge("battery_capacity", "Battery capacity", "%d %%")),
		io.NewSegment(2, 2, io.UInt16, metrics.NewGauge("inverter_heat_sink_temperature", "Temperature of the heat sink of the inverter", "%d °C")),
		io.NewSegment(4, 2, io.UInt16, metrics.NewGauge("battery_discharge_current", "Battery discharge current", "%d A")),
		io.NewSegment(6, 1, invertorBtStatus, metrics.NewString("status", "Status bits of the inverter")),
		io.NewSegment(12, 1, io.String, metrics.NewString("mode", "Work mode of the inverter, like L for line")),
		io.NewSegment(14, 2, invertorBtAcInputPower, metrics.NewGauge("ac_input_power", "AC input power", "%d W")),
	},

	CHAR_0X2A05: {
		io.NewSegment(0, 2, io.UInt16Div(10), metrics.NewGauge("nominal_ac_input_voltage", "Nominal AC input voltage", "%.1f V")),
		io.NewSegment(8, 2, io.UInt16Div(10), metrics.NewGauge("nominal_ac_input_current", "Nominal AC input current", "%.1f A")),
		io.NewSegment(14, 2, io.UInt16Div(10), metrics.NewGauge("rated_battery_voltage", "Rated battery voltage", "%.1f V")),
		io.NewSegment(4, 2, io.UInt16Div(10), metrics.NewGauge("nominal_ac_output_voltage", "Nominal AC output voltage", "%.1f V")),
		io.NewSegment(6, 2, io.UInt16Div(10), metrics.NewGauge("nominal_ac_output_frequency", "Nominal AC output frequency", "%.1f Hz")),
		io.NewSegment(8, 2, io.UInt16Div(10), metrics.NewGauge("nominal_ac_output_current", "Nominal AC output current", "%.1f A")),
		io.NewSegment(10, 2, io.UInt16, metrics.NewGauge("nominal_ac_output_apparent_power", "Nominal AC output apparent power", "%d VA")),
		io.NewSegment(12, 2, io.UInt16, metrics.NewGauge("nominal_ac_output_active_power", "Nominal AC output active power", "%d W")),
	},
}

// invertorBtStatus is the 3 status bits of a byte, as text.
func invertorBtStatus(_, raw []byte) (interface{}, bool) {

	bits := getBitArray(raw[0])

	return fmt.Sprintf("%v%v%v", bits[5], bits[6], bits[7]), true
}

// invertorBtAcInputPower is the AC input power, which the inverter only reports if byte 13 is 1.
func invertorBtAcInputPower(frame, raw []byte) (interface{}, bool) {

	if frame[13] != 1 {
		return nil, false
	}

	return io.UInt16(frame, raw)
}

type invertorBtDevice struct {
	addr string

	// interval is how often a stream reads the inverter.
	interval time.Duration

	logger *slog.Logger
}

const (
	// invertorBtDefaultInterval is how often a stream reads the inverter when conf.InverterBtConf does not say.
	invertorBtDefaultInterval = 10 * time.Second

	// invertorBtDiscoveryTimeout is how long to look for an inverter that the Bluetooth stack does not know yet.
	invertorBtDiscoveryTimeout = 30 * time.Second
)

// NewInvertorBtDevice creates the inverter device. Its messages go to logger, with the attribute component.
func NewInvertorBtDevice(cfg conf.InverterBtConf, logger *slog.Logger) (Device, error) {

	if cfg.Interval < 0 {
		return nil, fmt.Errorf("interval must not be negative, got %v", cfg.Interval)
	}

	if cfg.Interval == 0 {
		cfg.Interval = invertorBtDefaultInterval
	}

	return &invertorBtDevice{
		addr:     cfg.Mac,
		interval: cfg.Interval,
		logger:   logger.With("component", "inverter-bt"),
	}, nil
}

// Stream reads the inverter every interval and sends the metrics to emit, until ctx is done or a read fails. It
// cannot push its values, so it polls. It returns nil when ctx is done and the error when a read fails.
func (bt *invertorBtDevice) Stream(ctx context.Context, emit func([]metrics.Metric)) error {

	err := Poll(ctx, bt.Read, bt.interval, emit)

	// A stream that ended because of the context is not a failure.
	if ctx.Err() != nil {
		return nil
	}

	return err
}

// Read connects, reads the characteristics and disconnects. ctx stops the wait for the Bluetooth stack
// and the discovery, a D-Bus call that has started ends on its own.
func (bt *invertorBtDevice) Read(ctx context.Context) ([]metrics.Metric, error) {

	chars, err := getCharacteristics(ctx, bt.logger, bt.addr,[]string{CHAR_0X2A01, CHAR_0X2A02, CHAR_0X2A03, CHAR_0X2A04, CHAR_0X2A05, CHAR_0X2A06, CHAR_0X2A07, CHAR_0X2A08, CHAR_0X2A09, CHAR_0X2A0B})

	if err != nil {
		return nil, err
	}

	var metrics []metrics.Metric

	// In the order of the characteristics, so that the metrics always come in the same order.
	for _, key := range slices.Sorted(maps.Keys(chars)) {

		metrics = append(metrics, invertorBtLayouts[key].Decode(chars[key])...)
	}

	return metrics, nil
}

func getCharacteristics(ctx context.Context, logger *slog.Logger, addr string, uuids []string) (map[string][]byte, error) {

	// Only one device at a time is found and connected, the Bluetooth stack does not discover twice.
	unlock, err := lockSetup(ctx)

	if err != nil {
		return nil, err
	}

	dev, err := connectDevice(ctx, logger, addr)

	unlock()

	if err != nil {
		return nil, err
	}

	defer func() {
		logger.Debug("Disconnecting from inverter", "mac", addr)

		if err := dev.Disconnect(); err != nil {
			logger.Warn("Closing the connection failed", "error", fmt.Errorf("disconnect: %w", err))
			return
		}

		logger.Info("Disconnected from inverter", "mac", addr)
	}()

	logger.Debug("Reading")

	chars, err := dev.GetCharacteristics()

	if err != nil {
		return nil, err
	}

	values := make(map[string][]byte)

	for _, char := range chars {

		uuid := char.Properties.UUID

		if slices.Contains(uuids, uuid) {

			value, err := char.ReadValue(make(map[string]interface{}))

			if err != nil {
				logger.Warn("Reading failed","uuid", uuid, "error", err)
				continue
			}

			// Only the size is logged, never the data.
			logger.Debug("Received a value", "uuid", uuid, "bytes", len(value))

			values[uuid] = value
		}
	}

	logger.Debug("Received the values of the inverter")

	return values, nil
}

func connectDevice(ctx context.Context, logger *slog.Logger, addr string) (*device.Device1, error) {

	dev, err := findDevice(ctx, logger, addr)

	if err != nil {
		return nil, err
	}

	if dev.Properties.Connected {
		return dev, nil
	}

	if !dev.Properties.Paired {

		err = pairDevice(logger, dev)

		if err != nil {
			return nil, fmt.Errorf("pair with %s: %w", addr, err)
		}
	}

	logger.Debug("Connecting to inverter", "mac", addr)

	err = dev.Connect()

	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", addr, err)
	}

	logger.Info("Connected to inverter", "mac", addr)

	return dev, nil
}

// findDevice returns the inverter with the address. When the Bluetooth stack does not know it yet, it
// discovers until the inverter is seen, invertorBtDiscoveryTimeout passes or ctx is done.
func findDevice(ctx context.Context, logger *slog.Logger, addr string) (*device.Device1, error) {

	a, err := adapter.GetDefaultAdapter()

	if err != nil {
		return nil, err
	}

	dev, _ := a.GetDeviceByAddress(addr)

	if dev != nil {
		return dev, nil
	}

	// Listen before the discovery starts, so that no device is missed.
	ch, cancel, err := a.OnDeviceDiscovered()

	if err != nil {
		return nil, fmt.Errorf("watch the discovery: %w", err)
	}

	defer cancel()

	logger.Debug("Discovering")

	err = a.StartDiscovery()

	if err != nil {
		return nil, fmt.Errorf("start the discovery: %w", err)
	}

	defer a.StopDiscovery()

	timeout := time.NewTimer(invertorBtDiscoveryTimeout)
	defer timeout.Stop()

	for {
		select {

		case e, ok := <-ch:

			if !ok {
				return nil, fmt.Errorf("discovery stopped before device %s was found", addr)
			}

			if e.Type == adapter.DeviceRemoved {
				continue
			}

			dev, err := device.NewDevice1(e.Path)

			if err != nil || dev == nil || !strings.EqualFold(dev.Properties.Address, addr) {
				continue
			}

			logger.Debug("Found")

			return dev, nil

		case <-timeout.C:
			return nil, fmt.Errorf("device %s not found", addr)

		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func pairDevice(logger *slog.Logger, dev *device.Device1) error {

	conn, err := dbus.SystemBus()

	if err != nil {
		return err
	}

	ag := agent.NewSimpleAgent()

	err = agent.ExposeAgent(conn, ag, agent.CapNoInputNoOutput, true)

	if err != nil {
		return err
	}

	defer agent.RemoveAgent(ag)

	logger.Debug("Pairing")

	err = dev.Pair()

	if err != nil {
		return err
	}

	err = dev.SetTrusted(true)

	if err != nil {
		return err
	}

	logger.Debug("Paired")

	return nil
}

func getBitArray(b byte) [8]byte {
	var bits = [8]byte{}
	for i := 7; i >= 0; i-- {
		bits[i] = b & 1
		b = b >> 1
	}
	return bits
}
