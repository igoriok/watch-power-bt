package proto

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

// v5Response builds the V5 frame that a data logger answers a request with, like pysolarmanv5 does for
// its tests: the payload is the frame type, a status, three times and the Modbus frame.
func v5Response(serial uint32, seq byte, modbus []byte) []byte {

	length := solarmanV5ResponseHead + len(modbus)

	frame := []byte{solarmanV5Start, byte(length), byte(length >> 8), 0x10, 0x15, seq, 0x00}

	frame = binary.LittleEndian.AppendUint32(frame, serial)
	frame = append(frame, solarmanV5FrameType, 0x01)
	frame = append(frame, make([]byte, 12)...)
	frame = append(frame, modbus...)

	return solarmanV5Seal(frame)
}

func hexBytes(t *testing.T, s string) []byte {
	t.Helper()

	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))

	if err != nil {
		t.Fatal(err)
	}

	return b
}

// The keep-alive frame of the data logger that pysolarmanv5 uses in its tests.
const v5Heartbeat = "a5010010478d69b5b50aa2006415"

func TestSolarmanV5Request(t *testing.T) {

	modbus := ModbusReadRequest(1, ModbusReadHoldingRegisters, 0, 10)

	got := SolarmanV5Request(0x01020304, 7, modbus)

	// start, length 15 + 8, control code 10 45, sequence 07 00, serial 04 03 02 01, the frame type 02, the
	// sensor type and three times that are zero, the Modbus frame, the checksum and the end.
	want := hexBytes(t, "a5 1700 10 45 0700 04030201 02 "+strings.Repeat("00", 14)+" 01 03 00 00 00 0a c5 cd 1f 15")

	if !bytes.Equal(got, want) {
		t.Errorf("got  % x\nwant % x", got, want)
	}
}

func TestSolarmanV5Response(t *testing.T) {

	const serial = 2612749371

	modbus := modbusResponse(1, 3, 5328, 97)

	t.Run("returns the Modbus frame", func(t *testing.T) {

		got, err := SolarmanV5Response(v5Response(serial, 0x2a, modbus), serial, 0x2a)

		if err != nil {
			t.Fatal(err)
		}

		if !bytes.Equal(got, modbus) {
			t.Errorf("got % x, want % x", got, modbus)
		}
	})

	t.Run("a response to a request that this code built", func(t *testing.T) {

		request := SolarmanV5Request(serial, 0x012a, ModbusReadRequest(1, 3, 183, 2))

		// The logger changes the control code of the request into the one of a response and echoes
		// the sequence number, the rest is checked by the Modbus layer.
		if request[5] != 0x2a {
			t.Fatalf("the sequence number is % x", request[5:7])
		}
	})

	failures := []struct {
		name   string
		mutate func(frame []byte) []byte
		want   error
	}{
		{"too short", func(f []byte) []byte { return f[:8] }, ErrSolarmanV5Short},
		{"start", func(f []byte) []byte { f[0] = 0xa4; return f }, ErrSolarmanV5Markers},
		{"end", func(f []byte) []byte { f[len(f)-1] = 0x16; return f }, ErrSolarmanV5Markers},
		{"checksum", func(f []byte) []byte { f[len(f)-2]++; return f }, ErrSolarmanV5Checksum},
		{"sequence", func(f []byte) []byte { return v5Response(serial, 0x2b, modbus) }, ErrSolarmanV5Sequence},
		{"serial", func(f []byte) []byte { return v5Response(serial+1, 0x2a, modbus) }, ErrSolarmanV5Serial},
		{"control code", func(f []byte) []byte { f[4] = 0x45; return solarmanV5Reseal(f) }, ErrSolarmanV5Control},
		{"frame type", func(f []byte) []byte { f[11] = 0x01; return solarmanV5Reseal(f) }, ErrSolarmanV5FrameType},
		{"no Modbus frame", func(f []byte) []byte { return v5Response(serial, 0x2a, nil) }, ErrSolarmanV5Modbus},
	}

	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {

			frame := tt.mutate(v5Response(serial, 0x2a, modbus))

			if _, err := SolarmanV5Response(frame, serial, 0x2a); !errors.Is(err, tt.want) {
				t.Errorf("got error %v, want %v", err, tt.want)
			}
		})
	}

	t.Run("the code of an exception where the Modbus frame should be", func(t *testing.T) {

		// pysolarmanv5 tests this with a frame of two bytes, the code and a zero.
		frame := v5Response(serial, 0x2a, []byte{0x02, 0x00})

		_, err := SolarmanV5Response(frame, serial, 0x2a)

		var modbusErr *ModbusError

		if !errors.As(err, &modbusErr) || modbusErr.Code != 2 {
			t.Errorf("got error %v, want a modbus exception 2", err)
		}
	})
}

// solarmanV5Reseal gives a frame whose bytes were changed a valid checksum again.
func solarmanV5Reseal(frame []byte) []byte {
	return solarmanV5Seal(frame[:len(frame)-solarmanV5TrailerSize])
}

func TestSolarmanV5IsProtocolFrame(t *testing.T) {

	if !SolarmanV5IsProtocolFrame(hexBytes(t, v5Heartbeat)) {
		t.Error("the heartbeat is a protocol frame")
	}

	for _, code := range []byte{solarmanV5Handshake, solarmanV5Data, solarmanV5Info, solarmanV5Heartbeat, solarmanV5Report} {

		frame := []byte{0xa5, 1, 0, 0x10, code, 0, 0, 0, 0, 0, 0, 0}

		if !SolarmanV5IsProtocolFrame(frame) {
			t.Errorf("code %#x is a protocol frame", code)
		}
	}

	if SolarmanV5IsProtocolFrame(v5Response(1, 1, modbusResponse(1, 3, 1))) {
		t.Error("the answer to a request is not a protocol frame")
	}

	if SolarmanV5IsProtocolFrame([]byte{0xa5, 0}) {
		t.Error("a frame that is too short is not a protocol frame")
	}
}

func TestSolarmanV5TimeResponse(t *testing.T) {

	now := time.Unix(1700000000, 0)

	got := SolarmanV5TimeResponse(hexBytes(t, v5Heartbeat), now)

	// start, length 10, control code 10 17 (0x47 - 0x30), the sequence number with the first byte plus one,
	// the serial of the request, 00 01, the time, 0, the checksum and the end.
	want := append(hexBytes(t, "a5 0a00 10 17 8e69 b5b50aa2 0001"), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)

	// The time is the four bytes after the 00 01.
	binary.LittleEndian.PutUint32(want[13:], uint32(now.Unix()))

	want = solarmanV5Seal(want[:len(want)-2])

	if !bytes.Equal(got, want) {
		t.Errorf("got  % x\nwant % x", got, want)
	}

	// The logger can read it as a frame.
	assembler := &SolarmanV5Assembler{}

	if frames := assembler.Push(got); len(frames) != 1 {
		t.Errorf("got %d frames out of the time response", len(frames))
	}
}

func TestSolarmanV5Assembler(t *testing.T) {

	const serial = 1234

	first := v5Response(serial, 1, modbusResponse(1, 3, 10, 20))
	second := hexBytes(t, v5Heartbeat)

	t.Run("a frame in pieces", func(t *testing.T) {

		a := &SolarmanV5Assembler{}

		var frames [][]byte

		for i := 0; i < len(first); i += 5 {
			frames = append(frames, a.Push(first[i:min(i+5, len(first))])...)
		}

		if len(frames) != 1 || !bytes.Equal(frames[0], first) {
			t.Errorf("got %d frames: % x", len(frames), frames)
		}
	})

	t.Run("two frames in one read, in order", func(t *testing.T) {

		a := &SolarmanV5Assembler{}

		frames := a.Push(append(bytes.Clone(second), first...))

		if len(frames) != 2 || !bytes.Equal(frames[0], second) || !bytes.Equal(frames[1], first) {
			t.Errorf("got %d frames: % x", len(frames), frames)
		}
	})

	t.Run("bytes in front of a frame are dropped", func(t *testing.T) {

		a := &SolarmanV5Assembler{}

		frames := a.Push(append([]byte{0x41, 0x54, 0x2b, 0x0d}, first...))

		if len(frames) != 1 || !bytes.Equal(frames[0], first) {
			t.Errorf("got %d frames: % x", len(frames), frames)
		}
	})

	t.Run("a frame with a bad checksum is dropped and the next one is found", func(t *testing.T) {

		a := &SolarmanV5Assembler{}

		bad := bytes.Clone(first)
		bad[len(bad)-2]++

		frames := a.Push(append(bad, second...))

		if len(frames) != 1 || !bytes.Equal(frames[0], second) {
			t.Errorf("got %d frames: % x", len(frames), frames)
		}
	})

	t.Run("a length that cannot be right is skipped", func(t *testing.T) {

		a := &SolarmanV5Assembler{}

		frames := a.Push(append([]byte{0xa5, 0xff, 0xff, 0x00}, first...))

		if len(frames) != 1 || !bytes.Equal(frames[0], first) {
			t.Errorf("got %d frames: % x", len(frames), frames)
		}
	})

	t.Run("nothing but garbage gives no frame and is forgotten", func(t *testing.T) {

		a := &SolarmanV5Assembler{}

		if frames := a.Push([]byte{1, 2, 3}); len(frames) != 0 {
			t.Errorf("got %d frames", len(frames))
		}

		if frames := a.Push(first); len(frames) != 1 {
			t.Errorf("got %d frames after the garbage", len(frames))
		}
	})

	t.Run("the frames are copies", func(t *testing.T) {

		a := &SolarmanV5Assembler{}

		data := bytes.Clone(first)

		frames := a.Push(data)

		data[0] = 0

		if frames[0][0] != solarmanV5Start {
			t.Error("the frame shares the memory of the data that was pushed")
		}
	})
}
