package devices

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"watch-power-bt/conf"
	"watch-power-bt/metrics"
	"watch-power-bt/proto"
)

const fakeSerial = 2612749371

// fakeLogger is a Solarman data logger on a local port that answers the read requests with the registers
// it is given. The fields say how it misbehaves.
type fakeLogger struct {
	listener net.Listener

	// registers are the values of the registers, by address. The others are 0.
	registers map[uint16]uint16

	// heartbeat makes it send a frame of its own in front of every answer, glued to it.
	heartbeat bool

	// staleAnswer makes it send an answer to another sequence number before the real one.
	staleAnswer bool

	// exception makes it answer with this modbus exception code, when it is not 0.
	exception byte

	// silent makes it read the requests and never answer.
	silent bool

	// rejectFrom makes it answer the requests for registers from this address on with an exception, like an
	// inverter that does not have them, when it is not 0.
	rejectFrom uint16

	// beat makes it send a heartbeat of its own at this interval, on every connection, when it is not 0.
	beat time.Duration

	accepts   atomic.Int32
	requests  atomic.Int32
	largest   atomic.Int32 // the most registers that a request asked for
	timeReply atomic.Int32 // the answers to the frames of its own that it got

	// repliesAtSixthRequest is the number of answers to its own frames that it had got when the sixth request
	// came, which is the first one of the second read: the first read has the five blocks of the model.
	repliesAtSixthRequest atomic.Int32

	// conns are the connections that it accepted, closeConns closes them.
	mu    sync.Mutex
	conns []net.Conn
}

func newFakeLogger(t *testing.T) *fakeLogger {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")

	if err != nil {
		t.Fatal(err)
	}

	l := &fakeLogger{listener: listener, registers: map[uint16]uint16{}}

	t.Cleanup(func() { listener.Close() })

	go l.accept()

	return l
}

func (l *fakeLogger) accept() {

	for {
		conn, err := l.listener.Accept()

		if err != nil {
			return
		}

		l.accepts.Add(1)

		l.mu.Lock()
		l.conns = append(l.conns, conn)
		l.mu.Unlock()

		go l.serve(conn)
	}
}

// closeConns closes the connections from the side of the logger.
func (l *fakeLogger) closeConns() {

	l.mu.Lock()
	defer l.mu.Unlock()

	for _, conn := range l.conns {
		_ = conn.Close()
	}
}

func (l *fakeLogger) serve(conn net.Conn) {

	defer conn.Close()

	if l.beat > 0 {

		done := make(chan struct{})
		defer close(done)

		go func() {

			ticker := time.NewTicker(l.beat)
			defer ticker.Stop()

			for {
				select {
				case <-done:
					return
				case <-ticker.C:
					if _, err := conn.Write(fakeV5(0x47, 1, 0xb5b50aa2, []byte{0})); err != nil {
						return
					}
				}
			}
		}()
	}

	var assembler proto.SolarmanV5Assembler

	buf := make([]byte, 1024)

	for {
		n, err := conn.Read(buf)

		if err != nil {
			return
		}

		for _, frame := range assembler.Push(buf[:n]) {

			// The time that the client answers the frames of the logger with.
			if frame[4] == 0x17 {
				l.timeReply.Add(1)
				continue
			}

			if l.requests.Add(1) == 6 {
				l.repliesAtSixthRequest.Store(l.timeReply.Load())
			}

			if l.silent {
				continue
			}

			_, _ = conn.Write(l.answer(frame))
		}
	}
}

// answer builds what the logger sends back for the request frame.
func (l *fakeLogger) answer(request []byte) []byte {

	// The Modbus request is after the 11 bytes of the V5 header and the 15 bytes of the payload before it,
	// the Modbus frame of a response starts one byte earlier because its payload head is 14 bytes.
	modbus := request[26 : len(request)-2]

	start := binary.BigEndian.Uint16(modbus[2:4])
	count := binary.BigEndian.Uint16(modbus[4:6])

	var response []byte

	if int32(count) > l.largest.Load() {
		l.largest.Store(int32(count))
	}

	switch {

	case l.exception != 0:
		response = fakeCRC([]byte{modbus[0], modbus[1] | 0x80, l.exception})

	case l.rejectFrom != 0 && start >= l.rejectFrom:
		response = fakeCRC([]byte{modbus[0], modbus[1] | 0x80, 2})

	default:

		response = []byte{modbus[0], modbus[1], byte(count * 2)}

		for i := range count {
			response = binary.BigEndian.AppendUint16(response, l.registers[start+i])
		}

		response = fakeCRC(response)
	}

	seq := request[5]

	var out []byte

	if l.heartbeat {
		out = append(out, fakeV5(0x47, seq, 0xb5b50aa2, []byte{0})...)
	}

	if l.staleAnswer {
		out = append(out, fakeV5Response(fakeSerial, seq+1, response)...)
	}

	return append(out, fakeV5Response(fakeSerial, seq, response)...)
}

func (l *fakeLogger) address() (string, int) {

	host, port, _ := net.SplitHostPort(l.listener.Addr().String())

	number, _ := strconv.Atoi(port)

	return host, number
}

func (l *fakeLogger) config() conf.SolarmanConf {

	host, port := l.address()

	return conf.SolarmanConf{
		Address: host,
		Serial:  fakeSerial,
		Port:    port,
		// The tests read all the blocks, the ones of the battery management system too.
		Model:   solarmanModelDeyeSG03LP1 + solarmanModelBMSSuffix,
		Timeout: 2 * time.Second,
	}
}

// fakeCRC adds the Modbus CRC.
func fakeCRC(frame []byte) []byte {

	crc := uint16(0xffff)

	for _, b := range frame {

		crc ^= uint16(b)

		for range 8 {

			if crc&1 != 0 {
				crc = crc>>1 ^ 0xa001
			} else {
				crc >>= 1
			}
		}
	}

	return binary.LittleEndian.AppendUint16(frame, crc)
}

// fakeV5 builds a V5 frame of the logger with the control code, the serial and the payload.
func fakeV5(control, seq byte, serial uint32, payload []byte) []byte {

	frame := []byte{0xa5, byte(len(payload)), byte(len(payload) >> 8), 0x10, control, seq, 0x00}

	frame = binary.LittleEndian.AppendUint32(frame, serial)
	frame = append(frame, payload...)

	var sum byte

	for _, b := range frame[1:] {
		sum += b
	}

	return append(frame, sum, 0x15)
}

// fakeV5Response builds the V5 frame that answers a request with the Modbus frame.
func fakeV5Response(serial uint32, seq byte, modbus []byte) []byte {

	payload := append([]byte{0x02, 0x01}, make([]byte, 12)...)

	return fakeV5(0x15, seq, serial, append(payload, modbus...))
}

func TestSolarmanDeviceRead(t *testing.T) {

	logger := newFakeLogger(t)

	logger.registers = map[uint16]uint16{
		183: 5328,   // 53.28 V
		184: 97,     // %
		169: 0xff6a, // -150 W
		182: 1250,   // 25.0 °C
		186: 1200,
		96:  0xe240, // the total PV energy is 0x0001e240 = 123456, so 12345.6 kWh
		97:  0x0001,
		78:  100,  // the SG03LP1 has the grid import in register 78 alone, 10.0 kWh
		79:  5001, // and the frequency of the grid in 79
		90:  1350, // 35.0 °C
		192: 5000, // 50.00 Hz
	}

	device, err := NewSolarmanDevice(logger.config(), discardLog)

	if err != nil {
		t.Fatal(err)
	}

	read, err := device.Read(context.Background())

	if err != nil {
		t.Fatal(err)
	}

	values := metrics.Values(read)

	if got := values["battery_voltage"]; got != float32(53.28) {
		t.Errorf("battery_voltage: got %v", got)
	}

	if got := values["battery_percent"]; got != uint16(97) {
		t.Errorf("battery_percent: got %v (%T)", got, got)
	}

	if got := values["grid_power"]; got != int16(-150) {
		t.Errorf("grid_power: got %v (%T)", got, got)
	}

	if got := values["dc_temperature"]; got != float32(35) {
		t.Errorf("dc_temperature: got %v", got)
	}

	if got := values["load_frequency"]; got != float32(50) {
		t.Errorf("load_frequency: got %v", got)
	}

	if got := values["battery_temperature"]; got != float32(25) {
		t.Errorf("battery_temperature: got %v", got)
	}

	if got := values["total_pv_energy"]; got != float32(12345.6) {
		t.Errorf("total_pv_energy: got %v", got)
	}

	if got := values["total_grid_import"]; got != float32(10) {
		t.Errorf("total_grid_import: got %v", got)
	}

	if got := values["grid_frequency"]; got != float32(50.01) {
		t.Errorf("grid_frequency: got %v", got)
	}

	// The five blocks were read, one request each.
	if got := logger.requests.Load(); got != 5 {
		t.Errorf("got %d requests, want 5", got)
	}

	// The metrics are described like the metrics of the other devices.
	for _, m := range read {
		if m.Name == "" || m.Description == "" || m.Type == 0 || m.Format == "" {
			t.Errorf("the metric %+v is not fully described", m.Def)
		}
	}
}

func TestSolarmanDeviceReadMisbehavingLogger(t *testing.T) {

	t.Run("answers the frames of the logger and finds the answer behind them", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.heartbeat = true
		logger.registers[184] = 55

		device, _ := NewSolarmanDevice(logger.config(), discardLog)

		read, err := device.Read(context.Background())

		if err != nil {
			t.Fatal(err)
		}

		if got := metrics.Values(read)["battery_percent"]; got != uint16(55) {
			t.Errorf("battery_percent: got %v", got)
		}

		// One frame of its own came with each of the five answers, the client answered all of them.
		deadline := time.Now().Add(2 * time.Second)

		for logger.timeReply.Load() < 5 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}

		if got := logger.timeReply.Load(); got != 5 {
			t.Errorf("the frames of the logger were answered %d times, want 5", got)
		}
	})

	t.Run("skips the answer to an earlier request", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.staleAnswer = true
		logger.registers[184] = 77

		device, _ := NewSolarmanDevice(logger.config(), discardLog)

		read, err := device.Read(context.Background())

		if err != nil {
			t.Fatal(err)
		}

		if got := metrics.Values(read)["battery_percent"]; got != uint16(77) {
			t.Errorf("battery_percent: got %v", got)
		}
	})

	t.Run("an exception of the inverter is the error", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.exception = 2

		device, _ := NewSolarmanDevice(logger.config(), discardLog)

		_, err := device.Read(context.Background())

		var modbusErr *proto.ModbusError

		if !errors.As(err, &modbusErr) || modbusErr.Code != 2 {
			t.Errorf("got error %v, want a modbus exception 2", err)
		}
	})

	t.Run("a logger that does not answer times out", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.silent = true

		cfg := logger.config()
		cfg.Timeout = 50 * time.Millisecond

		device, _ := NewSolarmanDevice(cfg, discardLog)

		started := time.Now()

		_, err := device.Read(context.Background())

		var netErr net.Error

		if !errors.As(err, &netErr) || !netErr.Timeout() {
			t.Errorf("got error %v, want a timeout", err)
		}

		if time.Since(started) > 5*time.Second {
			t.Errorf("the read took %v", time.Since(started))
		}
	})

	t.Run("a logger that cannot be reached", func(t *testing.T) {

		logger := newFakeLogger(t)
		cfg := logger.config()

		logger.listener.Close()

		device, _ := NewSolarmanDevice(cfg, discardLog)

		if _, err := device.Read(context.Background()); err == nil || !strings.Contains(err.Error(), "connect to") {
			t.Errorf("got error %v, want one about the connection", err)
		}
	})
}

// The data of the battery management system is read by the models with the suffix "-bms" only.
func TestSolarmanDeviceBMSModels(t *testing.T) {

	for _, enabled := range []bool{false, true} {

		t.Run(fmt.Sprintf("bms %v", enabled), func(t *testing.T) {

			logger := newFakeLogger(t)
			logger.registers[316] = 77

			cfg := logger.config()
			cfg.Model = solarmanModelDeyeSG03LP1

			if enabled {
				cfg.Model += solarmanModelBMSSuffix
			}

			device, err := NewSolarmanDevice(cfg, discardLog)

			if err != nil {
				t.Fatal(err)
			}

			read, err := device.Read(context.Background())

			if err != nil {
				t.Fatal(err)
			}

			_, got := metrics.Values(read)["bms_soc"]

			if got != enabled {
				t.Errorf("bms_soc present: %v, want %v", got, enabled)
			}

			// Four blocks without the battery management system, five with it.
			want := int32(4)

			if enabled {
				want = 5
			}

			if requests := logger.requests.Load(); requests != want {
				t.Errorf("got %d requests, want %d", requests, want)
			}
		})
	}
}

// Every read connects and disconnects after it, so that the data logger is free for others in between.
func TestSolarmanDeviceReadConnectsEveryTime(t *testing.T) {

	logger := newFakeLogger(t)

	device, err := NewSolarmanDevice(logger.config(), discardLog)

	if err != nil {
		t.Fatal(err)
	}

	for range 3 {
		if _, err := device.Read(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	if got := logger.accepts.Load(); got != 3 {
		t.Errorf("got %d connections, want one for every read", got)
	}
}

// The Stream method of the device connects once and keeps the connection for all the reads.
func TestSolarmanDeviceStreamMethod(t *testing.T) {

	t.Run("keeps one connection open for all the reads", func(t *testing.T) {

		logger := newFakeLogger(t)

		cfg := logger.config()
		cfg.Interval = 5 * time.Millisecond

		device, err := NewSolarmanDevice(cfg, discardLog)

		if err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var emitted [][]metrics.Metric

		err = device.(*solarmanDevice).Stream(ctx, func(metrics []metrics.Metric) {

			emitted = append(emitted, metrics)

			if len(emitted) == 3 {
				cancel()
			}
		})

		if err != nil {
			t.Fatalf("got error %v, a stopped stream has none", err)
		}

		if len(emitted) != 3 {
			t.Fatalf("got %d emits", len(emitted))
		}

		if got := logger.accepts.Load(); got != 1 {
			t.Errorf("got %d connections, want one for all the reads", got)
		}

		// Five blocks the first time. The energy block is read every 30 seconds and the data of the battery
		// management system once a minute, so the two reads after it have the three others.
		if got := logger.requests.Load(); got != 11 {
			t.Errorf("got %d requests, want 11", got)
		}
	})

	t.Run("a read that fails ends the stream with the error", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.exception = 2

		device, _ := NewSolarmanDevice(logger.config(), discardLog)

		err := device.(*solarmanDevice).Stream(context.Background(), func([]metrics.Metric) {
			t.Error("nothing was read")
		})

		var modbusErr *proto.ModbusError

		if !errors.As(err, &modbusErr) {
			t.Errorf("got error %v, want a modbus exception", err)
		}
	})

	t.Run("a logger that cannot be reached", func(t *testing.T) {

		logger := newFakeLogger(t)
		cfg := logger.config()

		logger.listener.Close()

		device, _ := NewSolarmanDevice(cfg, discardLog)

		err := device.(*solarmanDevice).Stream(context.Background(), func([]metrics.Metric) {
			t.Error("nothing was read")
		})

		if err == nil || !strings.Contains(err.Error(), "connect to") {
			t.Errorf("got error %v, want one about the connection", err)
		}
	})

	t.Run("stops with the context while the logger is silent", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.silent = true

		device, _ := NewSolarmanDevice(logger.config(), discardLog)

		ctx, cancel := context.WithCancel(context.Background())

		done := make(chan error, 1)

		go func() {
			done <- device.(*solarmanDevice).Stream(ctx, func([]metrics.Metric) {})
		}()

		// Wait until the request has been sent, so that the stream is waiting for the answer.
		for logger.requests.Load() == 0 {
			time.Sleep(time.Millisecond)
		}

		cancel()

		select {
		case err := <-done:
			if err != nil {
				t.Errorf("got error %v, a stopped stream has none", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the stream did not stop")
		}
	})
}

// A block with an interval of its own is read less often by the Stream method, and what it gave stays in every emit.
func TestSolarmanDeviceStreamBlockIntervals(t *testing.T) {

	logger := newFakeLogger(t)

	cfg := logger.config()
	cfg.Interval = 5 * time.Millisecond

	device, err := NewSolarmanDevice(cfg, discardLog)

	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	var emitted [][]metrics.Metric

	err = device.(*solarmanDevice).Stream(ctx, func(list []metrics.Metric) {

		emitted = append(emitted, list)

		if len(emitted) == 6 {
			cancel()
		}
	})

	if err != nil {
		t.Fatalf("got error %v, a stopped stream has none", err)
	}

	// Five blocks the first time, then the three that have no interval of their own (the state, the PV strings and
	// the live data), in the five reads after it.
	if got := logger.requests.Load(); got != 5+5*3 {
		t.Errorf("got %d requests, want %d", got, 5+5*3)
	}

	for i, list := range emitted {

		values := metrics.Values(list)

		// Metrics of the blocks that were read in every cycle, and of the ones that were read once.
		for _, name := range []string{"grid_power", "pv1_voltage", "day_pv_energy", "bms_soc"} {

			if _, ok := values[name]; !ok {
				t.Errorf("emit %d has no %s", i, name)
			}
		}
	}
}

func TestSolarmanDeviceDue(t *testing.T) {

	s := &solarmanDevice{conf: conf.SolarmanConf{Interval: 10 * time.Second}}

	fast := solarmanBlock{start: 1}
	slow := solarmanBlock{start: 2, interval: time.Minute}
	blocks := []solarmanBlock{fast, slow}

	starts := func(due []solarmanBlock) []uint16 {

		var got []uint16

		for _, block := range due {
			got = append(got, block.start)
		}

		return got
	}

	now := time.Now()

	t.Run("every block is read the first time", func(t *testing.T) {

		if got := starts(s.due(blocks, map[uint16]time.Time{}, now)); len(got) != 2 {
			t.Errorf("got %v, want both blocks", got)
		}
	})

	// Both were read at now, the slow one is read again a minute later, in the cycle that is closest to that.
	next := map[uint16]time.Time{1: now, 2: now.Add(time.Minute)}

	tests := []struct {
		name  string
		after time.Duration
		want  []uint16
	}{
		{"the block without an interval is read in every cycle", 10 * time.Second, []uint16{1}},
		{"a block that is far from its time waits", 50 * time.Second, []uint16{1}},
		{"just over half an interval before its time it waits", 54 * time.Second, []uint16{1}},
		{"within half an interval before its time it is read", 56 * time.Second, []uint16{1, 2}},
		{"at its time it is read", time.Minute, []uint16{1, 2}},
		{"after its time it is read", 70 * time.Second, []uint16{1, 2}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			got := starts(s.due(blocks, next, now.Add(tt.after)))

			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// While the Stream method waits for the next read, it answers the frames that the logger sends by itself and
// notices that the logger closes the connection.
func TestSolarmanDeviceStreamKeepAlive(t *testing.T) {

	t.Run("answers the heartbeats of the logger between the reads", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.beat = 10 * time.Millisecond

		cfg := logger.config()
		cfg.Interval = 200 * time.Millisecond

		device, err := NewSolarmanDevice(cfg, discardLog)

		if err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		emits := 0

		err = device.(*solarmanDevice).Stream(ctx, func([]metrics.Metric) {

			if emits++; emits == 2 {
				cancel()
			}
		})

		if err != nil {
			t.Fatalf("got error %v, a stopped stream has none", err)
		}

		// About twenty heartbeats came during the wait. They were answered then, not by the next read, which
		// had not started when the sixth request came.
		if got := logger.repliesAtSixthRequest.Load(); got < 5 {
			t.Errorf("got %d answers to the heartbeats before the second read, want at least 5", got)
		}
	})

	t.Run("a connection that the logger closes between the reads ends the stream at once", func(t *testing.T) {

		logger := newFakeLogger(t)

		cfg := logger.config()
		cfg.Interval = time.Minute

		device, _ := NewSolarmanDevice(cfg, discardLog)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		first := make(chan struct{}, 1)
		done := make(chan error, 1)

		go func() {
			done <- device.(*solarmanDevice).Stream(ctx, func([]metrics.Metric) {

				select {
				case first <- struct{}{}:
				default:
				}
			})
		}()

		select {
		case <-first:
		case <-time.After(5 * time.Second):
			t.Fatal("nothing was read")
		}

		logger.closeConns()

		select {
		case err := <-done:
			if err == nil {
				t.Error("a connection that is closed must end the stream with an error")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the stream did not notice that the connection was closed")
		}
	})
}

func TestSolarmanResolveConf(t *testing.T) {

	valid := conf.SolarmanConf{Address: "192.168.1.24", Serial: 123456789, Model: solarmanModelDeyeSG03LP1}

	t.Run("defaults", func(t *testing.T) {

		got, err := solarmanResolveConf(valid)

		if err != nil {
			t.Fatal(err)
		}

		want := conf.SolarmanConf{
			Address:      "192.168.1.24",
			Serial:       123456789,
			Port:         solarmanDefaultPort,
			SlaveID:      solarmanDefaultSlaveID,
			Model:        solarmanModelDeyeSG03LP1,
			MaxRegisters: solarmanDefaultMaxRegisters,
			Timeout:      solarmanDefaultTimeout,
			Interval:     solarmanDefaultInterval,
		}

		// A minute between the reads is what these data loggers can take.
		if solarmanDefaultInterval != time.Minute {
			t.Errorf("the default interval is %v", solarmanDefaultInterval)
		}

		if got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})

	t.Run("configured", func(t *testing.T) {

		cfg := conf.SolarmanConf{
			Address:      "logger",
			Serial:       1,
			Port:         8898,
			SlaveID:      2,
			Model:        "deye-sg02lp1",
			MaxRegisters: 16,
			Timeout:      time.Second,
			Interval:     2 * time.Second,
		}

		got, err := solarmanResolveConf(cfg)

		if err != nil || got != cfg {
			t.Errorf("got %+v, %v, want %+v", got, err, cfg)
		}
	})

	t.Run("the model is not case sensitive", func(t *testing.T) {

		cfg := valid
		cfg.Model = "Deye-SG03LP1"

		got, err := solarmanResolveConf(cfg)

		if err != nil || got.Model != solarmanModelDeyeSG03LP1 {
			t.Errorf("got %q, %v", got.Model, err)
		}
	})

	t.Run("does not change the given configuration", func(t *testing.T) {

		cfg := valid

		if _, err := solarmanResolveConf(cfg); err != nil || cfg != valid {
			t.Errorf("configuration was changed: %+v, %v", cfg, err)
		}
	})

	invalid := []struct {
		name   string
		mutate func(cfg *conf.SolarmanConf)
		want   string
	}{
		{"no address", func(c *conf.SolarmanConf) { c.Address = "" }, "address"},
		{"no serial", func(c *conf.SolarmanConf) { c.Serial = 0 }, "serial"},
		{"negative port", func(c *conf.SolarmanConf) { c.Port = -1 }, "port"},
		{"port too large", func(c *conf.SolarmanConf) { c.Port = 70000 }, "port"},
		{"negative timeout", func(c *conf.SolarmanConf) { c.Timeout = -time.Second }, "timeout"},
		{"negative interval", func(c *conf.SolarmanConf) { c.Interval = -time.Second }, "interval"},
		{"no model", func(c *conf.SolarmanConf) { c.Model = "" }, "model is required, expected deye-sg01lp1, deye-sg01lp1-bms, deye-sg02lp1, deye-sg02lp1-bms, deye-sg03lp1, deye-sg03lp1-bms, deye-sg05lp1, deye-sg05lp1-bms"},
		{"unknown model", func(c *conf.SolarmanConf) { c.Model = "toaster" }, "deye-sg01lp1"},
		{"negative max registers", func(c *conf.SolarmanConf) { c.MaxRegisters = -1 }, "max_registers"},
		{"too many max registers", func(c *conf.SolarmanConf) { c.MaxRegisters = 126 }, "max_registers"},
	}

	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {

			cfg := valid

			tt.mutate(&cfg)

			_, err := NewSolarmanDevice(cfg, discardLog)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got error %v, want one with %q", err, tt.want)
			}
		})
	}
}

// Every register of every model is inside the block that it is read with, a layout that reaches outside it
// would panic when the block is decoded.
func TestSolarmanModelsFitTheirBlocks(t *testing.T) {

	for model, blocks := range solarmanModels {

		// A metric is used once by the device, not just in its block. The metrics of the lines share a name and
		// differ by their label.
		names := map[string]bool{}

		for _, block := range blocks {

			size := int(block.count) * 2

			for _, s := range block.layout {

				if s.Offset < 0 || s.Offset+s.Size > size {
					t.Errorf("%s: %s at offset %d is outside the block %d to %d", model, s.Metric.Name, s.Offset, block.start, block.start+block.count-1)
				}

				if s.Metric.Name == "" || s.Metric.Description == "" || s.Metric.Type == 0 || s.Metric.Format == "" {
					t.Errorf("%s: the metric at offset %d is not fully described: %+v", model, s.Offset, s.Metric)
				}

				if names[s.Metric.Key()] {
					t.Errorf("%s: the metric %s is used twice", model, s.Metric.Key())
				}

				names[s.Metric.Key()] = true
			}

			// A request asks for at most 125 registers.
			if block.count == 0 || block.count > 125 {
				t.Errorf("%s: the block at %d asks for %d registers", model, block.start, block.count)
			}
		}
	}
}

func TestNewSolarmanDeviceFromConf(t *testing.T) {

	// The factory knows the type of the configuration.
	device, err := New(conf.SolarmanConf{Address: "logger", Serial: 1, Model: solarmanModelDeyeSG03LP1}, discardLog)

	if err != nil {
		t.Fatal(err)
	}

	if _, ok := device.(*solarmanDevice); !ok {
		t.Errorf("got %T", device)
	}
}

func TestSolarmanModels(t *testing.T) {

	// read reads the inverter of the model that the logger imitates.
	read := func(t *testing.T, logger *fakeLogger, model string) map[string]any {
		t.Helper()

		cfg := logger.config()
		cfg.Model = model

		device, err := NewSolarmanDevice(cfg, discardLog)

		if err != nil {
			t.Fatal(err)
		}

		read, err := device.Read(context.Background())

		if err != nil {
			t.Fatal(err)
		}

		return metrics.Values(read)
	}

	t.Run("the SG01LP1 keeps the grid import in the registers 78 and 79", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.registers = map[uint16]uint16{78: 100, 79: 1}

		values := read(t, logger, solarmanModelDeyeSG01LP1)

		// 0x00010064 = 65636, so 6563.6 kWh.
		if got := values["total_grid_import"]; got != float32(6563.6) {
			t.Errorf("total_grid_import: got %v", got)
		}

		if _, ok := values["grid_frequency"]; ok {
			t.Error("the SG01LP1 has no grid frequency in register 79")
		}

		if _, ok := values["pv3_power"]; ok {
			t.Error("the SG01LP1 has no third PV string")
		}
	})

	t.Run("the SG02LP1 keeps it in 78 and 80, has a third PV string and a grid power in tens of watts", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.registers = map[uint16]uint16{
			78:  100,
			79:  5001, // not the frequency of this model
			80:  1,
			169: 15,
			188: 300,
			113: 2500,
			114: 12,
		}

		values := read(t, logger, solarmanModelDeyeSG02LP1)

		if got := values["total_grid_import"]; got != float32(6563.6) {
			t.Errorf("total_grid_import: got %v", got)
		}

		if _, ok := values["grid_frequency"]; ok {
			t.Error("the SG02LP1 has no grid frequency in register 79")
		}

		if got := values["grid_power"]; got != int32(150) {
			t.Errorf("grid_power: got %v (%T), want 150 W", got, got)
		}

		if got := values["pv3_power"]; got != uint16(300) {
			t.Errorf("pv3_power: got %v", got)
		}

		if got := values["pv3_voltage"]; got != float32(250) {
			t.Errorf("pv3_voltage: got %v", got)
		}

		if got := values["pv3_current"]; got != float32(1.2) {
			t.Errorf("pv3_current: got %v", got)
		}
	})

	t.Run("the SG03LP1 has the grid import in register 78 and the frequency in 79", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.registers = map[uint16]uint16{78: 100, 79: 5001, 169: 0xfffb}

		values := read(t, logger, solarmanModelDeyeSG03LP1)

		if got := values["total_grid_import"]; got != float32(10) {
			t.Errorf("total_grid_import: got %v", got)
		}

		if got := values["grid_frequency"]; got != float32(50.01) {
			t.Errorf("grid_frequency: got %v", got)
		}

		if got := values["grid_power"]; got != int16(-5) {
			t.Errorf("grid_power: got %v (%T)", got, got)
		}

		if _, ok := values["pv3_power"]; ok {
			t.Error("the SG03LP1 has no third PV string")
		}
	})

	t.Run("the SG05LP1 reads with the map of the SG03LP1", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.registers = map[uint16]uint16{78: 100, 79: 5001, 80: 1, 178: 1500, 193: 5000, 59: 2, 84: 123, 154: 2301, 155: 2302, 156: 2303, 173: 100, 174: 200, 175: 300}

		values := read(t, logger, solarmanModelDeyeSG05LP1)

		// The high word is in register 80: 1 * 65536 + 100 = 65636, 6563.6 kWh.
		if got := values["total_grid_import"]; got != float32(6563.6) {
			t.Errorf("total_grid_import: got %v", got)
		}

		if got := values["load_power"]; got != int16(1500) {
			t.Errorf("load_power: got %v (%T)", got, got)
		}

		if got := values["output_frequency"]; got != float32(50) {
			t.Errorf("output_frequency: got %v", got)
		}

		if got := values["device_state"]; got != uint16(2) {
			t.Errorf("device_state: got %v (%T)", got, got)
		}

		if got := values["day_load_energy"]; got != float32(12.3) {
			t.Errorf("day_load_energy: got %v", got)
		}

		// The lines have the label line, the total has the same name without it.
		for key, want := range map[string]int16{`inverter_power{line="l1"}`: 100, `inverter_power{line="l2"}`: 200, "inverter_power": 300} {
			if got := values[key]; got != want {
				t.Errorf("%s: got %v, want %v", key, got, want)
			}
		}

		for name, want := range map[string]float32{`output_voltage{line="l1"}`: 230.1, `output_voltage{line="l2"}`: 230.2, "output_voltage": 230.3} {
			if got := values[name]; got != want {
				t.Errorf("%s: got %v, want %v", name, got, want)
			}
		}

		if got := values["grid_frequency"]; got != float32(50.01) {
			t.Errorf("grid_frequency: got %v", got)
		}

		// The voltages and the currents that the map reads besides the powers.
		logger.registers = map[uint16]uint16{167: 100, 168: 0xff9c, 169: 50, 152: 2300, 157: 2311, 158: 2312, 160: 150, 161: 0xff9c, 162: 25, 163: 0xfff6}

		values = read(t, logger, solarmanModelDeyeSG05LP1)

		// The lines of the grid power have the label line, the total has the same name without it.
		for key, want := range map[string]int16{`grid_power{line="l1"}`: 100, `grid_power{line="l2"}`: -100, "grid_power": 50} {
			if got := values[key]; got != want {
				t.Errorf("%s: got %v, want %v", key, got, want)
			}
		}

		for name, want := range map[string]float32{
			"grid_voltage":                   230,
			`load_voltage{line="l1"}`:        231.1,
			`load_voltage{line="l2"}`:        231.2,
			`grid_current{line="l1"}`:        1.5,
			`grid_current{line="l2"}`:        -1,
			`external_ct_current{line="l1"}`: 0.25,
			`external_ct_current{line="l2"}`: -0.1,
		} {
			if got := values[name]; got != want {
				t.Errorf("%s: got %v, want %v", name, got, want)
			}
		}
	})
}

func TestSolarmanBMSBlock(t *testing.T) {

	t.Run("the data of the battery management system is read when there is some", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.registers = map[uint16]uint16{312: 5800, 316: 80, 318: 0xfff6, 319: 253}

		device, _ := NewSolarmanDevice(logger.config(), discardLog)

		read, err := device.Read(context.Background())

		if err != nil {
			t.Fatal(err)
		}

		values := metrics.Values(read)

		if got := values["bms_charge_voltage"]; got != float32(58) {
			t.Errorf("bms_charge_voltage: got %v", got)
		}

		if got := values["bms_soc"]; got != uint16(80) {
			t.Errorf("bms_soc: got %v", got)
		}

		if got := values["bms_current"]; got != int16(-10) {
			t.Errorf("bms_current: got %v", got)
		}

		if got := values["bms_temperature"]; got != float32(25.3) {
			t.Errorf("bms_temperature: got %v", got)
		}
	})

	t.Run("an exception of the inverter fails the read, and the block is asked for again by the next one", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.rejectFrom = 312

		device, _ := NewSolarmanDevice(logger.config(), discardLog)

		for range 2 {

			_, err := device.Read(context.Background())

			var modbusErr *proto.ModbusError

			if !errors.As(err, &modbusErr) {
				t.Errorf("got error %v, want a modbus exception", err)
			}
		}

		// Every read asks for the four blocks that work and the one that does not.
		if got := logger.requests.Load(); got != 10 {
			t.Errorf("got %d requests, want 10", got)
		}
	})

	t.Run("an exception of the inverter fails the read of any block", func(t *testing.T) {

		logger := newFakeLogger(t)
		logger.rejectFrom = 150

		device, _ := NewSolarmanDevice(logger.config(), discardLog)

		_, err := device.Read(context.Background())

		var modbusErr *proto.ModbusError

		if !errors.As(err, &modbusErr) {
			t.Errorf("got error %v, want a modbus exception", err)
		}
	})
}

func TestSolarmanLogsTheRead(t *testing.T) {

	log, buf := newTestLog()

	logger := newFakeLogger(t)
	logger.registers = map[uint16]uint16{184: 5555}

	device, err := NewSolarmanDevice(logger.config(), log)

	if err != nil {
		t.Fatal(err)
	}

	if _, err := device.Read(context.Background()); err != nil {
		t.Fatal(err)
	}

	got := buf.String()

	// One message for the whole read, not one for every request.
	if n := strings.Count(got, "level=DEBUG msg=\"Requesting the registers of the inverter\" component=solarman\n"); n != 1 {
		t.Errorf("the log has the message of the read %d times, want once:\n%s", n, got)
	}

	// And one that confirms that the registers arrived.
	if n := strings.Count(got, "level=DEBUG msg=\"Received the registers of the inverter\" component=solarman\n"); n != 1 {
		t.Errorf("the log has the confirmation %d times, want once:\n%s", n, got)
	}

	// Every request that was sent is logged with its size, and the data that came back with its size.
	if n, want := strings.Count(got, "msg=\"Sent to the data logger\" component=solarman bytes="), int(logger.requests.Load()); n != want {
		t.Errorf("the log has %d sent messages, want %d, one for each request:\n%s", n, want, got)
	}

	if !strings.Contains(got, "msg=\"Received from the data logger\" component=solarman bytes=") {
		t.Errorf("the log has no message about the data that was received:\n%s", got)
	}

	// Only what is asked for is logged, never what the inverter answered.
	if strings.Contains(got, "5555") {
		t.Errorf("the log has the value of a register:\n%s", got)
	}
}

func TestSolarmanMaxRegisters(t *testing.T) {

	logger := newFakeLogger(t)

	logger.registers = map[uint16]uint16{
		96:  0xe240, // 12345.6 kWh, in the second request of the first block
		97:  0x0001,
		108: 123, // 12.3 kWh, in the last request of the first block
		169: 0xff6a,
		183: 5328, // in the last request of the second block
		184: 97,
		316: 80,
	}

	cfg := logger.config()
	cfg.MaxRegisters = 16

	device, err := NewSolarmanDevice(cfg, discardLog)

	if err != nil {
		t.Fatal(err)
	}

	read, err := device.Read(context.Background())

	if err != nil {
		t.Fatal(err)
	}

	// No request asks for more than 16 registers: the blocks of 39 and 44 take 3 requests each, the ones of 1,
	// 4 and 8 take 1 each.
	if got := logger.largest.Load(); got != 16 {
		t.Errorf("the largest request asked for %d registers, want 16", got)
	}

	if got := logger.requests.Load(); got != 9 {
		t.Errorf("got %d requests, want 9", got)
	}

	// What is read with several requests is put together again.
	values := metrics.Values(read)

	if got := values["total_pv_energy"]; got != float32(12345.6) {
		t.Errorf("total_pv_energy: got %v", got)
	}

	if got := values["day_pv_energy"]; got != float32(12.3) {
		t.Errorf("day_pv_energy: got %v", got)
	}

	if got := values["grid_power"]; got != int16(-150) {
		t.Errorf("grid_power: got %v", got)
	}

	if got := values["battery_voltage"]; got != float32(53.28) {
		t.Errorf("battery_voltage: got %v", got)
	}

	if got := values["bms_soc"]; got != uint16(80) {
		t.Errorf("bms_soc: got %v", got)
	}
}
