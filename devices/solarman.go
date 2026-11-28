package devices

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"watch-power-bt/conf"
	"watch-power-bt/metrics"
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

// solarmanDevice is an inverter that is read through its Solarman Wi-Fi data logger over TCP. A read
// asks for the registers of the model in blocks, with the Modbus requests that the data logger carries to the
// inverter.
type solarmanDevice struct {
	// conf is the configuration with the defaults applied, see solarmanResolveConf.
	conf   conf.SolarmanConf
	blocks []solarmanBlock

	// logger never gets the data that was sent or received.
	logger *slog.Logger

	// unsupported holds the start of the optional blocks that the inverter answered with an exception. It does
	// not have them, so it is not asked for them again.
	unsupported sync.Map
}

// NewSolarmanDevice creates the device of an inverter behind a Solarman data logger. Its messages go to logger,
// with the attribute component.
func NewSolarmanDevice(cfg conf.SolarmanConf, logger *slog.Logger) (Device, error) {

	cfg, err := solarmanResolveConf(cfg)

	if err != nil {
		return nil, err
	}

	return &solarmanDevice{
		conf:   cfg,
		blocks: solarmanModels[cfg.Model],
		logger: logger.With("component", "solarman"),
	}, nil
}

// Read reads the registers once. It connects for every read and disconnects after it, so that the data logger
// is free for others in between.
func (s *solarmanDevice) Read(ctx context.Context) ([]metrics.Metric, error) {

	conn, err := s.dial(ctx)

	if err != nil {
		return nil, err
	}

	defer conn.Close()

	return conn.read(ctx, s.wanted(), s.markUnsupported)
}

// Stream connects once, reads the registers every interval and passes the metrics to emit, until ctx is done or a
// read fails. It closes the connection before it returns. It returns nil when ctx is done and the error when
// the stream fails, which is then started again by the caller. It blocks until then.
//
// A block of registers that has an interval of its own, like the data of the battery management system, is read
// less often than the others. What it gave last is passed to emit with the others every time, so that every emit
// has the metrics of all the blocks.
//
// emit is called on the goroutine of Stream, one call at a time. The connection stays open for the whole stream.
// Between the reads the frames that the data logger sends by itself, like its heartbeats, are answered, and a
// connection that it closes ends the stream at once.
func (s *solarmanDevice) Stream(ctx context.Context, emit func([]metrics.Metric)) error {

	// fail is nil for a run that ctx ended, which is not a failure.
	fail := func(err error) error {
		if ctx.Err() != nil {
			return nil
		}

		return err
	}

	// Connect, once.
	conn, err := s.dial(ctx)

	if err != nil {
		return fail(err)
	}

	defer conn.Close()

	// latest is what every block gave when it was read last, by the start of the block. next is when each block is
	// read again, a block that is not in it has not been read yet.
	latest := map[uint16][]metrics.Metric{}
	next := map[uint16]time.Time{}

	for {

		started := time.Now()

		due := s.due(s.wanted(), next, started)

		if len(due) > 0 {

			parts, err := conn.readBlocks(ctx, due, s.markUnsupported)

			if err != nil {
				return fail(err)
			}

			for i, block := range due {
				latest[block.start] = parts[i]
				next[block.start] = started.Add(block.interval)
			}

			// The blocks that were not read this time are in it with what they gave before. A block that turned out
			// not to be there is not wanted anymore.
			var list []metrics.Metric

			for _, block := range s.wanted() {
				list = append(list, latest[block.start]...)
			}

			emit(list)
		}

		// The next read starts an interval after the start of this one, at once when this one took longer. The data
		// logger is answered meanwhile, it closes a connection that does not answer its heartbeats.
		err := conn.keepAlive(ctx, max(0, s.conf.Interval-time.Since(started)))

		if err != nil {
			return fail(err)
		}

		if ctx.Err() != nil {
			return nil
		}
	}
}

// due returns the blocks that a cycle of a stream reads: the ones whose next time, in next by the start of the block,
// is at most half an interval away, which makes a block that has an interval of its own be read in the cycle
// that is closest to the end of that interval. A block with no interval, or that is not in next, is read in every cycle.
func (s *solarmanDevice) due(blocks []solarmanBlock, next map[uint16]time.Time, now time.Time) []solarmanBlock {

	var due []solarmanBlock

	for _, block := range blocks {

		if next[block.start].Sub(now) <= s.conf.Interval/2 {
			due = append(due, block)
		}
	}

	return due
}

// wanted are the blocks that a read asks for: the ones of the model, without the optional blocks that the
// inverter does not have.
func (s *solarmanDevice) wanted() []solarmanBlock {

	blocks := make([]solarmanBlock, 0, len(s.blocks))

	for _, block := range s.blocks {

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

// dial connects to the data logger.
func (s *solarmanDevice) dial(ctx context.Context) (*solarmanConn, error) {

	address := s.address()

	dialer := net.Dialer{Timeout: s.conf.Timeout}

	s.logger.Debug("Connecting to Solarman logger", "address", address)

	conn, err := dialer.DialContext(ctx, "tcp", address)

	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", address, err)
	}

	s.logger.Info("Connected to Solarman logger", "address", address)

	return &solarmanConn{
		conf:    s.conf,
		logger:  s.logger,
		address: address,
		conn:    conn,
		// Like pysolarman, the first sequence number is random. The data logger echoes it.
		seq: byte(rand.IntN(0xfe) + 1),
	}, nil
}

// solarmanConn is an open connection to a Solarman data logger.
type solarmanConn struct {
	conf   conf.SolarmanConf
	logger *slog.Logger

	// address is where the data logger is, as host and port.
	address string
	conn    net.Conn

	assembler proto.SolarmanV5Assembler

	// seq is the low byte of the sequence number of the last request.
	seq byte
}

// Close closes the connection.
func (c *solarmanConn) Close() error {

	c.logger.Debug("Disconnecting from Solarman logger", "address", c.address)

	err := c.conn.Close()

	if err == nil {
		c.logger.Info("Disconnected from Solarman logger", "address", c.address)
	}

	return err
}

// read reads the registers of the blocks and decodes them, all into one list. See readBlocks.
func (c *solarmanConn) read(ctx context.Context, blocks []solarmanBlock, unsupported func(solarmanBlock)) ([]metrics.Metric, error) {

	parts, err := c.readBlocks(ctx, blocks, unsupported)

	if err != nil {
		return nil, err
	}

	return slices.Concat(parts...), nil
}

// readBlocks reads the registers of the blocks and decodes them. The result has the metrics of every block, in the
// order of the blocks. An optional block that the inverter answers with an exception is skipped, its metrics are
// nil, and it is passed to unsupported, which can be nil.
func (c *solarmanConn) readBlocks(ctx context.Context, blocks []solarmanBlock, unsupported func(solarmanBlock)) ([][]metrics.Metric, error) {

	c.logger.Debug("Requesting the registers of the inverter")

	parts := make([][]metrics.Metric, len(blocks))

	for i, block := range blocks {

		registers, err := c.readBlock(ctx, block)

		if err != nil {

			// The inverter says with an exception that it does not have the registers of an optional block.
			var modbusErr *proto.ModbusError

			if block.optional && errors.As(err, &modbusErr) {
				c.logger.Warn("Skipping the registers from now on", "first", block.start, "last", block.start+block.count-1, "error", err)

				if unsupported != nil {
					unsupported(block)
				}

				continue
			}

			return nil, fmt.Errorf("read the registers %d to %d: %w", block.start, block.start+block.count-1, err)
		}

		parts[i] = block.layout.Decode(registers)
	}

	c.logger.Debug("Received the registers of the inverter")

	return parts, nil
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

	_, err = c.conn.Write(frame)

	if err != nil {
		return nil, c.ioError(ctx, err)
	}

	// Only the size is logged, never the data.
	c.logger.Debug("Sent to the data logger", "bytes", len(frame))

	buf := make([]byte, solarmanReadSize)

	for {

		n, err := c.conn.Read(buf)

		if err != nil {
			return nil, c.ioError(ctx, err)
		}

		c.logger.Debug("Received from the data logger", "bytes", n)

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

			c.answer(frame)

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

		if frameErr != nil {
			err = frameErr
			continue
		}

		registers, err = proto.ModbusReadResponse(modbus, request)
	}

	return registers, answered, err
}

// answer tells the data logger the time, which is what it wants as the answer to a frame of its own, like a
// heartbeat. A failure to do so shows in the next read.
func (c *solarmanConn) answer(frame []byte) {

	response := proto.SolarmanV5TimeResponse(frame, time.Now())

	// The deadline of an earlier read may be over.
	_ = c.conn.SetWriteDeadline(time.Now().Add(c.conf.Timeout))

	_, _ = c.conn.Write(response)
}

// keepAlive waits for d, which can be zero, and answers the frames that the data logger sends by itself in the
// meantime, like its heartbeats, so that it does not close a connection that stays silent between the reads. It
// returns nil when d has passed or ctx is done, and the error when the data logger closes the connection or it
// fails. Other frames that arrive, like the late answer to a request that was given up on, are dropped.
func (c *solarmanConn) keepAlive(ctx context.Context, d time.Duration) error {

	// A wait that is stopped by the context ends with the deadline in the past.
	stop := context.AfterFunc(ctx, func() { _ = c.conn.SetReadDeadline(time.Unix(1, 0)) })
	defer stop()

	err := c.conn.SetReadDeadline(time.Now().Add(d))

	if err != nil {
		return err
	}

	buf := make([]byte, solarmanReadSize)

	for {

		n, err := c.conn.Read(buf)

		if err != nil {

			var netErr net.Error

			// The deadline is how the wait ends.
			if ctx.Err() != nil || (errors.As(err, &netErr) && netErr.Timeout()) {
				return nil
			}

			return fmt.Errorf("wait for the next read: %w", err)
		}

		c.logger.Debug("Received from the data logger", "bytes", n)

		for _, frame := range c.assembler.Push(buf[:n]) {

			if proto.SolarmanV5IsProtocolFrame(frame) {
				c.answer(frame)
			}
		}
	}
}

// ioError is the error of the context when that is what stopped the connection.
func (c *solarmanConn) ioError(ctx context.Context, err error) error {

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
