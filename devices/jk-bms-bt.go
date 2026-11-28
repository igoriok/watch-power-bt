package devices

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"watch-power-bt/conf"
	"watch-power-bt/io"
	"watch-power-bt/metrics"
	"watch-power-bt/proto"

	"tinygo.org/x/bluetooth"
)

const (
	// Default timeouts and connect attempts, they can be set in conf.JkBmsBtConf.
	// mpp-solar waits 5 s for the device info and about 30 s for the cell data.
	jkDefaultInfoTimeout      = 5 * time.Second
	jkDefaultCellDataTimeout  = 30 * time.Second
	jkDefaultServicesTimeout  = 10 * time.Second
	jkDefaultDiscoveryTimeout = 30 * time.Second

	jkDefaultConnectAttempts = 3

	jkCharacteristicUUID = "0000ffe1-0000-1000-8000-00805f9b34fb"

	// jkNotificationBuffer is how many notifications can wait to be handled by Read.
	jkNotificationBuffer = 64
)

// jkBmsBtDevice is a JK BMS that is read over Bluetooth LE. It keeps nothing open between its calls. Both of them
// do the same, they only differ in how long they stay:
//
//	Read:   connect, enable the notifications, get the device info, get the cell data, disable the notifications, disconnect.
//	Stream: connect, enable the notifications, send the records as they arrive, disable the notifications, disconnect.
//
// Each of them does every step itself, in one method.
//
// The BMS only answers a cell data request after it has been asked for its device info, and goes on sending
// cell data on its own after one request. Read is a plain sequence: it waits for each answer in turn. In Stream
// the notification callback of the Bluetooth stack decodes the records and sends them on itself, on the goroutine
// of the stack, and the method only sends the two requests and times out when the BMS goes silent.
type jkBmsBtDevice struct {
	// conf is the configuration with the defaults applied, see jkBmsBtResolveConf.
	conf   conf.JkBmsBtConf
	layout io.Layout

	// bt finds and connects to the BMS, it logs to logger.
	bt     *btClient
	logger *slog.Logger
}

// NewJkBmsBtDevice creates the JK BMS device. Its messages go to logger, with the attribute component.
func NewJkBmsBtDevice(cfg conf.JkBmsBtConf, logger *slog.Logger) (Device, error) {

	layout, err := proto.JkBmsBtLayoutFor(proto.JkBmsBtProto(cfg.Protocol))

	if err != nil {
		return nil, err
	}

	cfg, err = jkBmsBtResolveConf(cfg)

	if err != nil {
		return nil, err
	}

	logger = logger.With("component", "jk-bms-bt")

	return &jkBmsBtDevice{
		conf:   cfg,
		layout: layout,
		bt:     newBtClient(logger),
		logger: logger,
	}, nil
}

// Read connects, asks the BMS for its device info and then for the cell data, returns both and disconnects. It does
// what Stream does, and leaves after the first cell data record. It stops when ctx is done, returning its error.
func (j *jkBmsBtDevice) Read(ctx context.Context) ([]metrics.Metric, error) {

	// 1. Connect. Like mpp-solar it does not pair, it only connects, retrying a few times.
	j.logger.Debug("Connecting to JK BMS", "mac", j.conf.Mac)

	dev, err := j.bt.connect(ctx, j.conf.Mac, j.conf.DiscoveryTimeout, j.conf.ConnectAttempts)

	if err != nil {
		return nil, err
	}

	j.logger.Info("Connected to JK BMS", "mac", j.conf.Mac)

	defer func() {
		j.logger.Debug("Disconnecting from JK BMS", "mac", j.conf.Mac)

		if err := dev.Disconnect(); err != nil {
			j.logger.Warn("Closing the connection failed", "error", fmt.Errorf("disconnect: %w", err))
			return
		}

		j.logger.Info("Disconnected from JK BMS", "mac", j.conf.Mac)
	}()

	// The characteristics of the BMS. The older BLE module has one, the newer one has two with the same UUID: one
	// that the commands are written to and one that sends the notifications. The library does not tell them
	// apart, so each is tried until one works.
	chars, err := j.bt.findCharacteristics(ctx, dev, jkCharacteristicUUID, j.conf.ServicesTimeout)

	if err != nil {
		return nil, err
	}

	// The notifications arrive on the goroutine of the Bluetooth stack, which puts them into values. Closing done
	// stops it from waiting for room in values.
	values := make(chan []byte, jkNotificationBuffer)
	done := make(chan struct{})

	notify, err := j.startNotifications(chars, btNotifyTo(values, done))

	if err != nil {
		return nil, err
	}

	// The notifications are on, so they are disabled at the end, after done is closed, which is deferred next.
	defer func() {
		j.logger.Debug("Unsubscribing from JK BMS notifications", "mac", j.conf.Mac)

		if err := notify.EnableNotifications(nil); err != nil {
			j.logger.Warn("Closing the connection failed", "error", fmt.Errorf("stop notifications: %w", err))
			return
		}

		j.logger.Info("Unsubscribed from JK BMS notifications", "mac", j.conf.Mac)
	}()

	defer close(done)

	codec := proto.NewJkBmsBtCodec(j.layout)

	var assembler proto.JkBmsBtFrameAssembler

	// Ask for the device info, then for the cell data, and wait for the first record. The BMS stays silent too
	// long when it does not send the device info within the info timeout, or the cell data within the cell data
	// timeout from the request. This is the loop of Stream, which leaves after the first record.
	j.logger.Debug("Requesting device info")

	writer, err := j.sendCommand(chars, codec.InfoCommand())

	if err != nil {
		return nil, err
	}

	// The characteristic that accepted the write is the one to write to from now on.
	chars = []bluetooth.DeviceCharacteristic{*writer}

	timeout := time.NewTimer(j.conf.InfoTimeout)
	defer timeout.Stop()

	waiting := "device info"

	var (
		info          []metrics.Metric
		haveInfo      bool
		notifications int
		received      int
	)

	for {
		select {

		case value := <-values:

			notifications++
			received += len(value)

			// Only the size is logged, never the data.
			j.logger.Debug("Received a notification", "bytes", len(value))

			for _, frame := range assembler.Push(value) {

				// Until the device info is there, only that is decoded.
				if !haveInfo {

					info, haveInfo = codec.DecodeInfo(frame)

					if !haveInfo {
						continue
					}

					// The BMS sends cell data on its own, drop what arrived before the request for it. The loop is the
					// only reader of values, so a receive after the check cannot block.
					for len(values) > 0 {
						<-values
					}

					assembler.Reset()

					j.logger.Debug("Requesting cell data")

					// One request is enough, after it the BMS goes on sending the cell data on its own.
					_, err := j.sendCommand(chars, codec.CellDataCommand())

					if err != nil {
						return nil, err
					}

					waiting = "cell data"
					timeout.Reset(j.conf.CellDataTimeout)

					// The records after the info in this notification are older than the request.
					break
				}

				cells, ok := codec.DecodeCellData(frame)

				if !ok {
					continue
				}

				// The first record is the result. Disconnecting is what the deferred functions do.
				return slices.Concat(info, cells), nil
			}

		case <-timeout.C:
			return nil, fmt.Errorf("timeout waiting for %s, received %d notifications (%d bytes) so far", waiting, notifications, received)

		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// Stream connects and passes every cell data record to emit, as the BMS sends them, with the device info in front,
// until ctx is done or the stream fails. Nothing is emitted before the first cell data record. It disconnects before it returns. It returns nil when ctx is done and
// the error when the stream fails, which includes a BMS that stays silent for the info timeout or the cell data
// timeout. It blocks until then.
//
// emit is called on the goroutine of Stream, one call at a time, and never after Stream has returned. The
// notification callback of the Bluetooth stack only puts the data into a channel, which Stream reads and decodes,
// so an emit that is slow holds up the stack only when jkNotificationBuffer notifications are waiting.
func (j *jkBmsBtDevice) Stream(ctx context.Context, emit func([]metrics.Metric)) error {

	// fail is nil for a run that ctx ended, which is not a failure.
	fail := func(err error) error {
		if ctx.Err() != nil {
			return nil
		}

		return err
	}

	// Connect. Like mpp-solar it does not pair, it only connects, retrying a few times.
	j.logger.Debug("Connecting to JK BMS", "mac", j.conf.Mac)

	dev, err := j.bt.connect(ctx, j.conf.Mac, j.conf.DiscoveryTimeout, j.conf.ConnectAttempts)

	if err != nil {
		return fail(err)
	}

	j.logger.Info("Connected to JK BMS", "mac", j.conf.Mac)

	defer func() {
		j.logger.Debug("Disconnecting from JK BMS", "mac", j.conf.Mac)

		if err := dev.Disconnect(); err != nil {
			j.logger.Warn("Closing the connection failed", "error", fmt.Errorf("disconnect: %w", err))
			return
		}

		j.logger.Info("Disconnected from JK BMS", "mac", j.conf.Mac)
	}()

	// The notifications arrive on the goroutine of the Bluetooth stack, whose callback only puts them into values.
	// The loop below does the rest. Closing done stops the callback from waiting for room in values.
	values := make(chan []byte, jkNotificationBuffer)
	done := make(chan struct{})

	codec := proto.NewJkBmsBtCodec(j.layout)

	var assembler proto.JkBmsBtFrameAssembler

	// The characteristics of the BMS. The older BLE module has one, the newer one has two with the same UUID: one
	// that the commands are written to and one that sends the notifications. The library does not tell them
	// apart, so each is tried until one works.
	chars, err := j.bt.findCharacteristics(ctx, dev, jkCharacteristicUUID, j.conf.ServicesTimeout)

	if err != nil {
		return fail(err)
	}

	notify, err := j.startNotifications(chars, btNotifyTo(values, done))

	if err != nil {
		return fail(err)
	}

	// The notifications are on, so they are disabled at the end, after done is closed, which is deferred next.
	defer func() {
		j.logger.Debug("Unsubscribing from JK BMS notifications", "mac", j.conf.Mac)

		if err := notify.EnableNotifications(nil); err != nil {
			j.logger.Warn("Closing the connection failed", "error", fmt.Errorf("stop notifications: %w", err))
			return
		}

		j.logger.Info("Unsubscribed from JK BMS notifications", "mac", j.conf.Mac)
	}()

	defer close(done)

	// Ask for the device info, then for the cell data, and wait while the records are sent. The BMS stays silent
	// too long when it does not send the device info within the info timeout, or the cell data within the cell
	// data timeout from the request and from every record.
	j.logger.Debug("Requesting device info")

	writer, err := j.sendCommand(chars, codec.InfoCommand())

	if err != nil {
		return fail(err)
	}

	// The characteristic that accepted the write is the one to write to from now on.
	chars = []bluetooth.DeviceCharacteristic{*writer}

	timeout := time.NewTimer(j.conf.InfoTimeout)
	defer timeout.Stop()

	waiting := "device info"

	var (
		info          []metrics.Metric
		haveInfo      bool
		notifications int
		received      int
	)

	for {
		select {

		case value := <-values:

			notifications++
			received += len(value)

			// Only the size is logged, never the data.
			j.logger.Debug("Received a notification", "bytes", len(value))

			for _, frame := range assembler.Push(value) {

				// Until the device info is there, only that is decoded.
				if !haveInfo {

					info, haveInfo = codec.DecodeInfo(frame)

					if !haveInfo {
						continue
					}

					// The BMS sends cell data on its own, drop what arrived before the request for it. The loop is the
					// only reader of values, so a receive after the check cannot block.
					for len(values) > 0 {
						<-values
					}

					assembler.Reset()

					j.logger.Debug("Requesting cell data")

					// One request is enough, after it the BMS goes on sending the cell data on its own.
					_, err := j.sendCommand(chars, codec.CellDataCommand())

					if err != nil {
						return fail(err)
					}

					waiting = "cell data"
					timeout.Reset(j.conf.CellDataTimeout)

					// The records after the info in this notification are older than the request.
					break
				}

				cells, ok := codec.DecodeCellData(frame)

				if !ok {
					continue
				}

				timeout.Reset(j.conf.CellDataTimeout)

				emit(slices.Concat(info, cells))
			}

		case <-timeout.C:
			return fail(fmt.Errorf("timeout waiting for %s, received %d notifications (%d bytes) so far", waiting, notifications, received))

		case <-ctx.Done():
			return nil
		}
	}
}

// startNotifications enables the notifications of the first characteristic of the BMS that accepts them and
// returns it. The Bluetooth stack passes the notifications to notify, on its own goroutine. Enabling the
// notifications is a write to the device too.
func (j *jkBmsBtDevice) startNotifications(chars []bluetooth.DeviceCharacteristic, notify func(buf []byte)) (*bluetooth.DeviceCharacteristic, error) {

	j.logger.Debug("Subscribing to JK BMS notifications", "mac", j.conf.Mac)

	var errs []error

	for _, char := range chars {

		err := char.EnableNotifications(notify)

		if err == nil {
			j.logger.Info("Subscribed to JK BMS notifications", "mac", j.conf.Mac)

			return &char, nil
		}

		errs = append(errs, err)
	}

	return nil, fmt.Errorf("none of the %d characteristics of the BMS sends notifications: %w", len(chars), errors.Join(errs...))
}

// sendCommand writes the command to the characteristics of the BMS without waiting for a response, like the BMS expects
// it. It tries them in turn until one accepts the write, the one that sends the notifications may not, and
// returns that one.
func (j *jkBmsBtDevice) sendCommand(chars []bluetooth.DeviceCharacteristic, command []byte) (*bluetooth.DeviceCharacteristic, error) {

	var errs []error

	for _, char := range chars {

		_, err := char.WriteWithoutResponse(command)

		if err == nil {
			j.logger.Debug("Sent a command", "bytes", len(command))

			return &char, nil
		}

		errs = append(errs, err)
	}

	return nil, fmt.Errorf("write command % x: %w", command, errors.Join(errs...))
}

// jkBmsBtResolveConf validates the configuration and sets the default for every timeout and
// the connect attempts that are not set. cfg is a copy, the caller's value is not changed.
func jkBmsBtResolveConf(cfg conf.JkBmsBtConf) (conf.JkBmsBtConf, error) {

	durations := []struct {
		name     string
		value    *time.Duration
		fallback time.Duration
	}{
		{"info_timeout", &cfg.InfoTimeout, jkDefaultInfoTimeout},
		{"cell_data_timeout", &cfg.CellDataTimeout, jkDefaultCellDataTimeout},
		{"services_timeout", &cfg.ServicesTimeout, jkDefaultServicesTimeout},
		{"discovery_timeout", &cfg.DiscoveryTimeout, jkDefaultDiscoveryTimeout},
	}

	for _, d := range durations {

		if *d.value < 0 {
			return conf.JkBmsBtConf{}, fmt.Errorf("%s must not be negative, got %v", d.name, *d.value)
		}

		if *d.value == 0 {
			*d.value = d.fallback
		}
	}

	if cfg.ConnectAttempts < 0 {
		return conf.JkBmsBtConf{}, fmt.Errorf("connect_attempts must not be negative, got %d", cfg.ConnectAttempts)
	}

	if cfg.ConnectAttempts == 0 {
		cfg.ConnectAttempts = jkDefaultConnectAttempts
	}

	return cfg, nil
}
