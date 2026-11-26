package devices

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"watch-power-bt/conf"
	"watch-power-bt/io"
	"watch-power-bt/metric"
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

// jkBmsBtLog is the logger of the JK BMS, every message starts with the name of the device type.
var jkBmsBtLog = log.New(log.Writer(), "jk-bms-bt: ", log.LstdFlags|log.Lmsgprefix)

// jkBmsBtDevice is a JK BMS that is read over Bluetooth LE. It creates the jkBmsBtConn with jkBmsBtConnect,
// which finds the BMS and connects to it, and the connection does everything else.
type jkBmsBtDevice struct {
	// conf is the configuration with the defaults applied, see jkBmsBtResolveConf.
	conf   conf.JkBmsBtConf
	layout io.Layout

	// traffic counts what was sent and received since the device was created, over all its connections.
	traffic *traffic
}

// NewJkBmsBtDevice creates the JK BMS device.
func NewJkBmsBtDevice(cfg conf.JkBmsBtConf) (Device, error) {

	layout, err := proto.JkBmsBtLayoutFor(proto.JkBmsBtProto(cfg.Protocol))

	if err != nil {
		return nil, err
	}

	cfg, err = jkBmsBtResolveConf(cfg)

	if err != nil {
		return nil, err
	}

	return &jkBmsBtDevice{
		conf:    cfg,
		layout:  layout,
		traffic: newTraffic("notifications_total", "Notifications received from the BMS"),
	}, nil
}

// Read connects, reads the device info and the cell data once and disconnects.
func (j *jkBmsBtDevice) Read() ([]metric.Metric, error) {

	ctx := context.Background()

	conn, err := jkBmsBtConnect(ctx, j.conf, j.layout, j.traffic)

	if err != nil {
		return nil, err
	}

	defer conn.Close()

	return conn.read(ctx)
}

// Stream connects and sends the device info together with the cell data records that the BMS keeps
// sending, at most one per interval, until ctx is done or the connection fails.
func (j *jkBmsBtDevice) Stream(ctx context.Context, emit func([]metric.Metric)) error {

	conn, err := jkBmsBtConnect(ctx, j.conf, j.layout, j.traffic)

	if err != nil {
		return jkBmsBtStreamError(ctx, err)
	}

	defer conn.Close()

	return jkBmsBtStreamError(ctx, conn.stream(ctx, emit))
}

// jkBmsBtConn is an open Bluetooth connection to a JK BMS. It sends the requests and passes the
// notifications to a proto.JkBmsBtBinaryHandler, which handles the binary format.
// It must be closed after use, which stops the notifications and disconnects.
type jkBmsBtConn struct {
	// conf is the configuration with the defaults applied, see jkBmsBtResolveConf.
	conf    conf.JkBmsBtConf
	handler *proto.JkBmsBtBinaryHandler

	// traffic counts what the connection sends and receives. It belongs to the device and is nil in a
	// connection that does not count.
	traffic *traffic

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
func newJkBmsBtConn(ctx context.Context, dev bluetooth.Device, cfg conf.JkBmsBtConf, layout io.Layout, traffic *traffic) (*jkBmsBtConn, error) {

	conn := &jkBmsBtConn{
		conf:      cfg,
		handler:   proto.NewJkBmsBtBinaryHandler(layout),
		traffic:   traffic,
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

		btLog.Print("Stopping notifications...")

		report("stop notifications", conn.notify.EnableNotifications(nil))
	}

	if conn.done != nil {
		close(conn.done)
		conn.done = nil
	}

	if conn.connected {
		conn.connected = false

		btLog.Print("Disconnecting...")

		report("disconnect", conn.dev.Disconnect())
	}

	err := errors.Join(errs...)

	if err != nil {
		btLog.Printf("Closing the connection failed: %v", err)
	}

	return err
}

// startNotifications finds the characteristics of the BMS and starts the notifications of the one that
// sends them. Every step that worked is recorded in conn, so that Close knows what to undo if a later
// step fails.
func (conn *jkBmsBtConn) startNotifications(ctx context.Context) error {

	chars, err := btFindCharacteristics(ctx, conn.dev, jkCharacteristicUUID, conn.conf.ServicesTimeout)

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
	btLog.Print("Starting notifications...")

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

// read reads the device info and the cell data once.
func (conn *jkBmsBtConn) read(ctx context.Context) ([]metric.Metric, error) {

	info, err := conn.readDeviceInfo(ctx)

	if err != nil {
		return nil, err
	}

	data, err := conn.readCellData(ctx)

	if err != nil {
		return nil, err
	}

	return slices.Concat(info, data, conn.traffic.metrics()), nil
}

// readDeviceInfo asks the BMS for the device info record and waits for it. The BMS only answers
// cell data requests after it has been asked for its device info.
func (conn *jkBmsBtConn) readDeviceInfo(ctx context.Context) ([]metric.Metric, error) {

	jkBmsBtLog.Print("Requesting device info...")

	err := conn.send(conn.handler.InfoCommand())

	if err != nil {
		return nil, err
	}

	return conn.receive(ctx, "device info", conn.conf.InfoTimeout, conn.handler.GetInfo)
}

// readCellData asks the BMS for the cell data record and waits for it.
func (conn *jkBmsBtConn) readCellData(ctx context.Context) ([]metric.Metric, error) {

	err := conn.requestCellData()

	if err != nil {
		return nil, err
	}

	return conn.receive(ctx, "cell data", conn.conf.CellDataTimeout, conn.handler.GetCellData)
}

// requestCellData asks the BMS for the cell data record.
func (conn *jkBmsBtConn) requestCellData() error {

	// The BMS sends cell data on its own, drop what arrived before the request.
	conn.discardPending()

	jkBmsBtLog.Print("Requesting cell data...")

	return conn.send(conn.handler.CellDataCommand())
}

// stream reads the device info once, the BMS keeps sending the same, and then sends it together with
// every cell data record.
func (conn *jkBmsBtConn) stream(ctx context.Context, emit func([]metric.Metric)) error {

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
// A record that arrives less than the interval after the one that was sent last is skipped. It returns
// the error of receive, which is a timeout when the BMS stays silent for the cell data timeout, so
// that the caller connects again.
func (conn *jkBmsBtConn) streamCellData(ctx context.Context, info []metric.Metric, emit func([]metric.Metric)) error {

	var last time.Time

	for {

		cells, err := conn.receive(ctx, "cell data", conn.conf.CellDataTimeout, conn.handler.GetCellData)

		if err != nil {
			return err
		}

		if time.Since(last) < conn.conf.Interval {
			continue
		}

		last = time.Now()

		emit(slices.Concat(info, cells, conn.traffic.metrics()))
	}
}

// discardPending drops the notifications that were received but not handled yet and the records
// that were handled but not taken. The notifications are still counted, they did arrive.
func (conn *jkBmsBtConn) discardPending() {

	for {
		select {
		case value := <-conn.values:
			conn.traffic.received(len(value))
			conn.traffic.reply()
		default:
			conn.handler.Discard()
			return
		}
	}
}

// send writes the command and counts it as a request when that worked.
func (conn *jkBmsBtConn) send(command []byte) error {

	err := conn.write(command)

	if err == nil {
		conn.traffic.sent(len(command))
	}

	return err
}

// write writes the command without waiting for a response, like the BMS expects it. The first time it
// tries the characteristics until one accepts the write and then keeps using that one.
func (conn *jkBmsBtConn) write(command []byte) error {

	if conn.writer != nil {

		err := btWrite(*conn.writer, command)

		if err != nil {
			return fmt.Errorf("write command % x: %w", command, err)
		}

		return nil
	}

	var errs []error

	for _, char := range conn.chars {

		err := btWrite(char, command)

		if err == nil {
			conn.writer = &char

			return nil
		}

		errs = append(errs, err)
	}

	return fmt.Errorf("write command % x: %w", command, errors.Join(errs...))
}

// receive passes the notifications to the binary handler until take returns data.
// what names the data in the log and the errors.
func (conn *jkBmsBtConn) receive(ctx context.Context, what string, wait time.Duration, take func() ([]metric.Metric, bool)) ([]metric.Metric, error) {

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

	conn.traffic.received(len(value))
	conn.traffic.reply()

	// The records are not logged, a stream receives one every second or so.
	conn.handler.Push(value)
}

// jkBmsBtStreamError is nil when the stream ended because ctx is done, which is how a stream is stopped.
func jkBmsBtStreamError(ctx context.Context, err error) error {

	if ctx.Err() != nil {
		return nil
	}

	return err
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

// jkBmsBtConnect finds the BMS, connects to it and returns the connection, which must be closed when it is
// no longer needed. Like mpp-solar it does not pair, it only connects, retrying a few times.
func jkBmsBtConnect(ctx context.Context, cfg conf.JkBmsBtConf, layout io.Layout, traffic *traffic) (*jkBmsBtConn, error) {

	dev, err := btConnect(ctx, cfg.Mac, cfg.DiscoveryTimeout, cfg.ConnectAttempts)

	if err != nil {
		return nil, err
	}

	return newJkBmsBtConn(ctx, dev, cfg, layout, traffic)
}
