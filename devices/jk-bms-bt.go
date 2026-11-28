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

	// jkDefaultInterval is the shortest time between the metrics that a stream sends.
	jkDefaultInterval = 10 * time.Second

	jkDefaultConnectAttempts = 3

	jkCharacteristicUUID = "0000ffe1-0000-1000-8000-00805f9b34fb"

	// jkNotificationBuffer is how many notifications can wait to be handled.
	jkNotificationBuffer = 64
)

// jkBmsBtDevice is a JK BMS that is read over Bluetooth LE. The BMS keeps sending its cell data once it is
// asked for it, so the first read connects and subscribes in the background and every read returns the
// latest record, until the device is closed. It creates the jkBmsBtConn with connect, which finds
// the BMS and connects to it, and the connection does everything else.
type jkBmsBtDevice struct {
	// conf is the configuration with the defaults applied, see jkBmsBtResolveConf.
	conf   conf.JkBmsBtConf
	layout io.Layout

	latest *latest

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

	j := &jkBmsBtDevice{
		conf:   cfg,
		layout: layout,
		bt:     newBtClient(logger),
		logger: logger,
	}

	j.latest = newLatest(j.subscribe)

	return j, nil
}

// Read returns the device info together with the latest cell data record. The first read connects and
// waits for the first record, the connection stays open for the reads after it until Close. When the
// connection fails, the next read returns the error and the one after it connects again.
func (j *jkBmsBtDevice) Read(ctx context.Context) ([]metrics.Metric, error) {
	return j.latest.Read(ctx)
}

// Close disconnects from the BMS.
func (j *jkBmsBtDevice) Close() error {
	return j.latest.Close()
}

// Interval is how often a stream takes the latest cell data record.
func (j *jkBmsBtDevice) Interval() time.Duration {
	return j.conf.Interval
}

// subscribe connects and sends the device info together with every cell data record that the BMS keeps
// sending, until ctx is done or the connection fails.
func (j *jkBmsBtDevice) subscribe(ctx context.Context, emit func([]metrics.Metric)) error {

	conn, err := j.connect(ctx)

	if err != nil {
		return err
	}

	defer conn.Close()

	return conn.stream(ctx, emit)
}

// connect finds the BMS, connects to it and returns the connection, which must be closed when it is
// no longer needed. Like mpp-solar it does not pair, it only connects, retrying a few times.
func (j *jkBmsBtDevice) connect(ctx context.Context) (*jkBmsBtConn, error) {

	dev, err := j.bt.connect(ctx, j.conf.Mac, j.conf.DiscoveryTimeout, j.conf.ConnectAttempts)

	if err != nil {
		return nil, err
	}

	return newJkBmsBtConn(ctx, j.bt, dev, j.conf, j.layout)
}

// jkBmsBtConn is an open Bluetooth connection to a JK BMS. It sends the requests and passes the
// notifications to a proto.JkBmsBtBinaryHandler, which handles the binary format.
// It must be closed after use, which stops the notifications and disconnects.
type jkBmsBtConn struct {
	// conf is the configuration with the defaults applied, see jkBmsBtResolveConf.
	conf    conf.JkBmsBtConf
	handler *proto.JkBmsBtBinaryHandler

	// bt finds the characteristics of the BMS, its logger is the one of the connection.
	bt *btClient

	// dev is the connected device. chars are the characteristics of the BMS. The older BLE module has one,
	// the newer one has two with the same UUID: one that the commands are written to and one that
	// sends the notifications. The library does not tell them apart, so notify and writer are the ones
	// that worked when they were tried.
	dev    bluetooth.Device
	chars  []bluetooth.DeviceCharacteristic
	notify bluetooth.DeviceCharacteristic
	writer *bluetooth.DeviceCharacteristic

	// values delivers the notifications of char. The Bluetooth stack calls the notification callback
	// on its own goroutine, which stops waiting for room in values when done is closed.
	values chan []byte
	done   chan struct{}

	// What Close has to undo.
	connected bool
	notifying bool

	notifications int
	received      int
}

// newJkBmsBtConn starts the notifications of the BMS that dev is connected to. It takes over dev,
// closing the connection disconnects it, and it is also disconnected when this fails.
func newJkBmsBtConn(ctx context.Context, bt *btClient, dev bluetooth.Device, cfg conf.JkBmsBtConf, layout io.Layout) (*jkBmsBtConn, error) {

	conn := &jkBmsBtConn{
		conf:      cfg,
		handler:   proto.NewJkBmsBtBinaryHandler(layout),
		bt:        bt,
		dev:       dev,
		connected: true,
	}

	err := conn.startNotifications(ctx)

	if err != nil {
		conn.Close()
		return nil, err
	}

	return conn, nil
}

// Close undoes the setup of the connection in reverse order: it stops the notifications, releases
// the notification callback and disconnects. Only what was set up is undone. It goes on when a step
// fails, logs the errors and also returns them. Closing again does nothing.
func (conn *jkBmsBtConn) Close() error {

	var errs []error

	report := func(step string, err error) {
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", step, err))
		}
	}

	if conn.notifying {
		conn.notifying = false

		conn.bt.logger.Debug("Stopping notifications")

		report("stop notifications", conn.notify.EnableNotifications(nil))
	}

	if conn.done != nil {
		close(conn.done)
		conn.done = nil
	}

	if conn.connected {
		conn.connected = false

		conn.bt.logger.Debug("Disconnecting")

		report("disconnect", conn.dev.Disconnect())
	}

	err := errors.Join(errs...)

	if err != nil {
		conn.bt.logger.Warn("Closing the connection failed", "error", err)
	}

	return err
}

// startNotifications finds the characteristics of the BMS and starts the notifications of the one that
// sends them. Every step that worked is recorded in conn, so that Close knows what to undo if a later
// step fails.
func (conn *jkBmsBtConn) startNotifications(ctx context.Context) error {

	chars, err := conn.bt.findCharacteristics(ctx, conn.dev, jkCharacteristicUUID, conn.conf.ServicesTimeout)

	if err != nil {
		return err
	}

	conn.chars = chars

	values := make(chan []byte, jkNotificationBuffer)
	done := make(chan struct{})

	conn.values = values
	conn.done = done

	notify := btNotifyTo(values, done)

	var errs []error

	// Enabling the notifications is a write to the device too.
	conn.bt.logger.Debug("Starting notifications")

	for _, char := range chars {

		err := char.EnableNotifications(notify)

		if err == nil {
			conn.notify = char
			conn.notifying = true

			return nil
		}

		errs = append(errs, err)
	}

	return fmt.Errorf("none of the %d characteristics of the BMS sends notifications: %w", len(chars), errors.Join(errs...))
}

// readDeviceInfo asks the BMS for the device info record and waits for it. The BMS only answers
// cell data requests after it has been asked for its device info.
func (conn *jkBmsBtConn) readDeviceInfo(ctx context.Context) ([]metrics.Metric, error) {

	conn.bt.logger.Debug("Requesting device info")

	err := conn.send(conn.handler.InfoCommand())

	if err != nil {
		return nil, err
	}

	info, err := conn.receive(ctx, "device info", conn.conf.InfoTimeout, conn.handler.GetInfo)

	if err != nil {
		return nil, err
	}

	conn.bt.logger.Debug("Received device info")

	return info, nil
}

// requestCellData asks the BMS for the cell data record.
func (conn *jkBmsBtConn) requestCellData() error {

	// The BMS sends cell data on its own, drop what arrived before the request.
	conn.discardPending()

	conn.bt.logger.Debug("Requesting cell data")

	return conn.send(conn.handler.CellDataCommand())
}

// stream reads the device info once, the BMS keeps sending the same, and then sends it together with
// every cell data record.
func (conn *jkBmsBtConn) stream(ctx context.Context, emit func([]metrics.Metric)) error {

	info, err := conn.readDeviceInfo(ctx)

	if err != nil {
		return err
	}

	// One request is enough, after it the BMS goes on sending the cell data on its own.
	err = conn.requestCellData()

	if err != nil {
		return err
	}

	return conn.streamCellData(ctx, info, emit)
}

// streamCellData sends every cell data record that arrives, with the device info in front, to emit.
// It returns the error of receive, which is a timeout when the BMS stays silent for the cell data
// timeout, so that the caller connects again.
func (conn *jkBmsBtConn) streamCellData(ctx context.Context, info []metrics.Metric, emit func([]metrics.Metric)) error {

	for {

		cells, err := conn.receive(ctx, "cell data", conn.conf.CellDataTimeout, conn.handler.GetCellData)

		if err != nil {
			return err
		}

		emit(slices.Concat(info, cells))
	}
}

// discardPending drops the notifications that were received but not handled yet and the records
// that were handled but not taken.
func (conn *jkBmsBtConn) discardPending() {

	for {
		select {
		case <-conn.values:
		default:
			conn.handler.Discard()
			return
		}
	}
}

// send writes the command without waiting for a response, like the BMS expects it. The first time it
// tries the characteristics until one accepts the write and then keeps using that one.
func (conn *jkBmsBtConn) send(command []byte) error {

	if conn.writer != nil {

		err := btWrite(*conn.writer, command)

		if err != nil {
			return fmt.Errorf("write command % x: %w", command, err)
		}

		conn.bt.logger.Debug("Sent a command", "bytes", len(command))

		return nil
	}

	var errs []error

	for _, char := range conn.chars {

		err := btWrite(char, command)

		if err == nil {
			conn.writer = &char

			conn.bt.logger.Debug("Sent a command", "bytes", len(command))

			return nil
		}

		errs = append(errs, err)
	}

	return fmt.Errorf("write command % x: %w", command, errors.Join(errs...))
}

// receive passes the notifications to the binary handler until take returns data.
// what names the data in the log and the errors.
func (conn *jkBmsBtConn) receive(ctx context.Context, what string, wait time.Duration, take func() ([]metrics.Metric, bool)) ([]metrics.Metric, error) {

	timeout := time.NewTimer(wait)
	defer timeout.Stop()

	for {
		if data, ok := take(); ok {
			return data, nil
		}

		select {

		case value := <-conn.values:
			conn.handle(value)

		case <-timeout.C:
			return nil, fmt.Errorf("timeout waiting for %s, received %d notifications (%d bytes) so far", what, conn.notifications, conn.received)

		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// handle passes the data of a notification to the binary handler.
func (conn *jkBmsBtConn) handle(value []byte) {

	conn.notifications++
	conn.received += len(value)

	// Only the size is logged, never the data.
	conn.bt.logger.Debug("Received a notification", "bytes", len(value))

	conn.handler.Push(value)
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
		{"interval", &cfg.Interval, jkDefaultInterval},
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
