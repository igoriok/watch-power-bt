package devices

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"watch-power-bt/conf"
	"watch-power-bt/metric"
	"watch-power-bt/proto"
)

const (
	// Defaults of conf.SolarmanConf, for what is not set.
	solarmanDefaultPort    = 8899
	solarmanDefaultSlaveID = 1
	solarmanDefaultTimeout = 10 * time.Second

	// The data loggers are slow, a minute is what the tools for these inverters poll with.
	solarmanDefaultInterval = time.Minute

	// solarmanMaxRegisters is the most registers that Modbus lets a request ask for. The default is below
	// it, some inverters time out on large requests and can be set lower.
	solarmanMaxRegisters        = 125
	solarmanDefaultMaxRegisters = 100

	// solarmanReadSize is how many bytes are read from the connection at a time.
	solarmanReadSize = 1024
)

// solarmanLog is the logger of the Solarman V5 devices, every message starts with "solarman: ". It says
// how much was sent and received, never the data.
var solarmanLog = log.New(log.Writer(), "solarman: ", log.LstdFlags|log.Lmsgprefix)

// solarmanDevice is an inverter that is read through its Solarman Wi-Fi data logger over TCP. A read
// asks for the registers of the model in blocks, with the Modbus requests that the data logger carries to the
// inverter.
type solarmanDevice struct {
	// conf is the configuration with the defaults applied, see solarmanResolveConf.
	conf   conf.SolarmanConf
	blocks []solarmanBlock

	// traffic counts what was sent and received since the device was created, over all its connections.
	traffic *traffic

	// unsupported holds the start of the optional blocks that the inverter answered with an exception. It does
	// not have them, so it is not asked for them again.
	unsupported sync.Map
}

// NewSolarmanDevice creates the device of an inverter behind a Solarman data logger.
func NewSolarmanDevice(cfg conf.SolarmanConf) (Device, error) {

	cfg, err := solarmanResolveConf(cfg)

	if err != nil {
		return nil, err
	}

	return &solarmanDevice{
		conf:    cfg,
		blocks:  solarmanModels[cfg.Model],
		traffic: newTraffic("responses_total", "Responses received from the data logger"),
	}, nil
}

// Read connects to the data logger, reads the registers once and disconnects.
func (s *solarmanDevice) Read() ([]metric.Metric, error) {
	return s.readOnce(context.Background())
}

// Stream reads the inverter every interval and sends what it read to emit, until ctx is done. It connects
// for every read, so that the data logger is free for others in between, unless the configuration keeps
// the connection open for all the reads.
func (s *solarmanDevice) Stream(ctx context.Context, emit func([]metric.Metric)) error {

	if !s.conf.KeepOpen {
		return Poll(ctx, func() ([]metric.Metric, error) { return s.readOnce(ctx) }, s.conf.Interval, emit)
	}

	conn, err := s.dial(ctx)

	if err != nil {
		return solarmanStreamError(ctx, err)
	}

	defer conn.Close()

	err = Poll(ctx, func() ([]metric.Metric, error) { return s.readConn(ctx, conn) }, s.conf.Interval, emit)

	return solarmanStreamError(ctx, err)
}

// readOnce connects, reads the registers and disconnects. Only one device at a time talks to a data logger.
func (s *solarmanDevice) readOnce(ctx context.Context) ([]metric.Metric, error) {

	unlock, err := lockSolarmanEndpoint(ctx, s.address())

	if err != nil {
		return nil, err
	}

	defer unlock()

	conn, err := s.dial(ctx)

	if err != nil {
		return nil, err
	}

	defer conn.Close()

	return conn.read(ctx, s.wanted(), s.markUnsupported)
}

// readConn reads the registers on a connection that is open. Only one device at a time talks to a data logger.
func (s *solarmanDevice) readConn(ctx context.Context, conn *solarmanConn) ([]metric.Metric, error) {

	unlock, err := lockSolarmanEndpoint(ctx, s.address())

	if err != nil {
		return nil, err
	}

	defer unlock()

	return conn.read(ctx, s.wanted(), s.markUnsupported)
}

// wanted are the blocks that a read asks for: the ones of the model, without the data of the battery management
// system when the configuration leaves it out and without the optional blocks that the inverter does not have.
func (s *solarmanDevice) wanted() []solarmanBlock {

	blocks := make([]solarmanBlock, 0, len(s.blocks))

	for _, block := range s.blocks {

		if block.bms && s.conf.DisableBMS {
			continue
		}

		if _, skip := s.unsupported.Load(block.start); skip {
			continue
		}

		blocks = append(blocks, block)
	}

	return blocks
}

// markUnsupported remembers that the inverter does not have the registers of the block.
func (s *solarmanDevice) markUnsupported(block solarmanBlock) {
	s.unsupported.Store(block.start, struct{}{})
}

// address is where the data logger is, as host and port.
func (s *solarmanDevice) address() string {
	return net.JoinHostPort(s.conf.Address, strconv.Itoa(s.conf.Port))
}

// solarmanEndpoints are the locks of the data loggers that are talked to, by address. A data logger is
// asked by one device at a time, several devices behind it (inverters with other slave ids) take turns.
var (
	solarmanEndpointsMu sync.Mutex
	solarmanEndpoints   = map[string]chan struct{}{}
)

// lockSolarmanEndpoint waits until no other device is talking to the data logger at the address and returns the
// function that ends the wait of the next one. It returns the error of ctx if that is done first.
func lockSolarmanEndpoint(ctx context.Context, address string) (unlock func(), err error) {

	solarmanEndpointsMu.Lock()

	lock, ok := solarmanEndpoints[address]

	if !ok {
		lock = make(chan struct{}, 1)
		solarmanEndpoints[address] = lock
	}

	solarmanEndpointsMu.Unlock()

	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// dial connects to the data logger.
func (s *solarmanDevice) dial(ctx context.Context) (*solarmanConn, error) {

	address := s.address()

	dialer := net.Dialer{Timeout: s.conf.Timeout}

	conn, err := dialer.DialContext(ctx, "tcp", address)

	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", address, err)
	}

	solarmanLog.Printf("Connected to %s", address)

	return &solarmanConn{
		conf:    s.conf,
		conn:    conn,
		traffic: s.traffic,
		// Like pysolarman, the first sequence number is random. The data logger echoes it.
		seq: byte(rand.IntN(0xfe) + 1),
	}, nil
}

// solarmanStreamError is nil when the stream ended because ctx is done, which is how a stream is stopped.
func solarmanStreamError(ctx context.Context, err error) error {

	if ctx.Err() != nil {
		return nil
	}

	return err
}

// solarmanConn is an open connection to a Solarman data logger.
type solarmanConn struct {
	conf conf.SolarmanConf
	conn net.Conn

	// traffic counts what the connection sends and receives. It belongs to the device and is nil in a
	// connection that does not count.
	traffic *traffic

	assembler proto.SolarmanV5Assembler

	// seq is the low byte of the sequence number of the last request.
	seq byte
}

// Close closes the connection.
func (c *solarmanConn) Close() error {
	return c.conn.Close()
}

// read reads the registers of the blocks and decodes them. An optional block that the inverter answers with an
// exception is skipped and passed to unsupported, which can be nil.
func (c *solarmanConn) read(ctx context.Context, blocks []solarmanBlock, unsupported func(solarmanBlock)) ([]metric.Metric, error) {

	var metrics []metric.Metric

	for _, block := range blocks {

		registers, err := c.readBlock(ctx, block)

		if err != nil {

			// The inverter says with an exception that it does not have the registers of an optional block.
			var modbusErr *proto.ModbusError

			if block.optional && errors.As(err, &modbusErr) {
				solarmanLog.Printf("Skipping the registers %d to %d from now on: %v", block.start, block.start+block.count-1, err)

				if unsupported != nil {
					unsupported(block)
				}

				continue
			}

			return nil, fmt.Errorf("read the registers %d to %d: %w", block.start, block.start+block.count-1, err)
		}

		metrics = append(metrics, block.layout.Decode(registers)...)
	}

	return append(metrics, c.traffic.metrics()...), nil
}

// readBlock reads the registers of the block with as many requests as the most registers that a request may
// ask for makes necessary, and returns their bytes together.
func (c *solarmanConn) readBlock(ctx context.Context, block solarmanBlock) ([]byte, error) {

	registers := make([]byte, 0, int(block.count)*2)

	most := uint16(c.conf.MaxRegisters)

	for offset := uint16(0); offset < block.count; offset += most {

		part, err := c.readRegisters(ctx, block.function, block.start+offset, min(most, block.count-offset))

		if err != nil {
			return nil, err
		}

		registers = append(registers, part...)
	}

	return registers, nil
}

// readRegisters asks the inverter for the registers and waits for the answer, which is the bytes of the registers.
// What the data logger sends in between is not the answer: its own frames get the answer that it wants
// and an answer to an earlier request is skipped.
func (c *solarmanConn) readRegisters(ctx context.Context, function byte, start, count uint16) ([]byte, error) {

	// A read that is stopped by the context fails with the deadline in the past.
	stop := context.AfterFunc(ctx, func() { _ = c.conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()

	err := c.conn.SetDeadline(time.Now().Add(c.conf.Timeout))

	if err != nil {
		return nil, err
	}

	c.seq++

	request := proto.ModbusReadRequest(c.conf.SlaveID, function, start, count)
	frame := proto.SolarmanV5Request(c.conf.Serial, uint16(c.seq), request)

	solarmanLog.Printf("Writing %d bytes", len(frame))

	_, err = c.conn.Write(frame)

	if err != nil {
		return nil, solarmanIOError(ctx, err)
	}

	c.traffic.sent(len(frame))

	buf := make([]byte, solarmanReadSize)

	for {

		n, err := c.conn.Read(buf)

		if err != nil {
			return nil, solarmanIOError(ctx, err)
		}

		c.traffic.received(n)

		solarmanLog.Printf("Read %d bytes", n)

		registers, answered, err := c.handle(c.assembler.Push(buf[:n]), request)

		if answered {
			return registers, err
		}
	}
}

// handle goes through the frames that were received. The frames of the data logger itself are answered. answered
// is true when one of them is the answer to the request, and err is then what is wrong with it.
func (c *solarmanConn) handle(frames [][]byte, request []byte) (registers []byte, answered bool, err error) {

	for _, frame := range frames {

		if proto.SolarmanV5IsProtocolFrame(frame) {

			response := proto.SolarmanV5TimeResponse(frame, time.Now())

			solarmanLog.Printf("Writing %d bytes", len(response))

			// The data logger is told the time to be content, a failure to do so shows in the next read.
			if _, writeErr := c.conn.Write(response); writeErr == nil {
				c.traffic.wrote(len(response))
			}

			continue
		}

		if answered {
			continue
		}

		modbus, frameErr := proto.SolarmanV5Response(frame, c.conf.Serial, c.seq)

		// The answer to an earlier request that was given up on.
		if errors.Is(frameErr, proto.ErrSolarmanV5Sequence) {
			continue
		}

		answered = true

		// Whatever is wrong with it, it is the response to the request.
		c.traffic.reply()

		if frameErr != nil {
			err = frameErr
			continue
		}

		registers, err = proto.ModbusReadResponse(modbus, request)
	}

	return registers, answered, err
}

// solarmanIOError is the error of the context when that is what stopped the connection.
func solarmanIOError(ctx context.Context, err error) error {

	if ctx.Err() != nil {
		return ctx.Err()
	}

	return err
}

// solarmanResolveConf validates the configuration and sets the default for everything that is not set.
// cfg is a copy, the caller's value is not changed.
func solarmanResolveConf(cfg conf.SolarmanConf) (conf.SolarmanConf, error) {

	if cfg.Address == "" {
		return conf.SolarmanConf{}, errors.New("address is required")
	}

	if cfg.Serial == 0 {
		return conf.SolarmanConf{}, errors.New("serial is required, it is the serial number of the data logger")
	}

	if cfg.Port < 0 || cfg.Port > 65535 {
		return conf.SolarmanConf{}, fmt.Errorf("port must be between 1 and 65535, got %d", cfg.Port)
	}

	if cfg.Port == 0 {
		cfg.Port = solarmanDefaultPort
	}

	if cfg.SlaveID == 0 {
		cfg.SlaveID = solarmanDefaultSlaveID
	}

	durations := []struct {
		name     string
		value    *time.Duration
		fallback time.Duration
	}{
		{"timeout", &cfg.Timeout, solarmanDefaultTimeout},
		{"interval", &cfg.Interval, solarmanDefaultInterval},
	}

	for _, d := range durations {

		if *d.value < 0 {
			return conf.SolarmanConf{}, fmt.Errorf("%s must not be negative, got %v", d.name, *d.value)
		}

		if *d.value == 0 {
			*d.value = d.fallback
		}
	}

	if cfg.MaxRegisters < 0 || cfg.MaxRegisters > solarmanMaxRegisters {
		return conf.SolarmanConf{}, fmt.Errorf("max_registers must be between 1 and %d, got %d", solarmanMaxRegisters, cfg.MaxRegisters)
	}

	if cfg.MaxRegisters == 0 {
		cfg.MaxRegisters = solarmanDefaultMaxRegisters
	}

	cfg.Model = strings.ToLower(cfg.Model)

	if _, ok := solarmanModels[cfg.Model]; !ok {

		models := make([]string, 0, len(solarmanModels))

		for model := range solarmanModels {
			models = append(models, model)
		}

		sort.Strings(models)

		if cfg.Model == "" {
			return conf.SolarmanConf{}, fmt.Errorf("model is required, expected %s", strings.Join(models, ", "))
		}

		return conf.SolarmanConf{}, fmt.Errorf("unknown model %q, expected %s", cfg.Model, strings.Join(models, ", "))
	}

	return cfg, nil
}
