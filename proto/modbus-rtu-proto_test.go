package proto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"testing"
)

// modbusResponse builds the response of a read request with the registers.
func modbusResponse(slave, function byte, registers ...uint16) []byte {

	frame := []byte{slave, function, byte(len(registers) * 2)}

	for _, register := range registers {
		frame = binary.BigEndian.AppendUint16(frame, register)
	}

	return modbusAppendCRC(frame)
}

func TestModbusCRC16(t *testing.T) {

	// Known requests, the CRC goes into the frame with the low byte first.
	tests := []struct {
		frame []byte
		crc   []byte
	}{
		{[]byte{0x01, 0x03, 0x00, 0x00, 0x00, 0x0a}, []byte{0xc5, 0xcd}},
		{[]byte{0x01, 0x03, 0x00, 0x00, 0x00, 0x01}, []byte{0x84, 0x0a}},
	}

	for _, tt := range tests {

		got := modbusAppendCRC(bytes.Clone(tt.frame))

		if want := append(bytes.Clone(tt.frame), tt.crc...); !bytes.Equal(got, want) {
			t.Errorf("got % x, want % x", got, want)
		}
	}
}

func TestModbusReadRequest(t *testing.T) {

	got := ModbusReadRequest(1, ModbusReadHoldingRegisters, 0, 10)

	if want := []byte{0x01, 0x03, 0x00, 0x00, 0x00, 0x0a, 0xc5, 0xcd}; !bytes.Equal(got, want) {
		t.Errorf("got % x, want % x", got, want)
	}

	got = ModbusReadRequest(2, ModbusReadInputRegisters, 33022, 6)

	if len(got) != 8 || got[1] != 0x04 || binary.BigEndian.Uint16(got[2:4]) != 33022 || binary.BigEndian.Uint16(got[4:6]) != 6 {
		t.Errorf("got % x", got)
	}

	if !modbusValidCRC(got) {
		t.Errorf("% x has no valid CRC", got)
	}
}

func TestModbusReadResponse(t *testing.T) {

	request := ModbusReadRequest(1, ModbusReadHoldingRegisters, 183, 2)

	t.Run("returns the bytes of the registers", func(t *testing.T) {

		got, err := ModbusReadResponse(modbusResponse(1, 3, 5328, 97), request)

		if err != nil {
			t.Fatal(err)
		}

		if want := []byte{0x14, 0xd0, 0x00, 0x61}; !bytes.Equal(got, want) {
			t.Errorf("got % x, want % x", got, want)
		}
	})

	t.Run("an exception is a ModbusError", func(t *testing.T) {

		exception := modbusAppendCRC([]byte{1, 0x83, 0x02})

		_, err := ModbusReadResponse(exception, request)

		var modbusErr *ModbusError

		if !errors.As(err, &modbusErr) || modbusErr.Code != 2 {
			t.Fatalf("got error %v, want a modbus exception 2", err)
		}

		if want := "modbus exception 2: illegal data address"; err.Error() != want {
			t.Errorf("got %q, want %q", err.Error(), want)
		}
	})

	t.Run("a CRC that is sent twice is repaired", func(t *testing.T) {

		doubled := append(modbusResponse(1, 3, 5328, 97), 0, 0)

		got, err := ModbusReadResponse(doubled, request)

		if err != nil {
			t.Fatal(err)
		}

		if want := []byte{0x14, 0xd0, 0x00, 0x61}; !bytes.Equal(got, want) {
			t.Errorf("got % x, want % x", got, want)
		}
	})

	t.Run("two zero bytes that are not a second CRC are not removed", func(t *testing.T) {

		// A frame that is not valid and ends with zeros, but without them it is not valid either.
		frame := append(modbusResponse(1, 3, 1, 2)[:7], 0xde, 0xad, 0, 0)

		if _, ok := modbusStripDoubleCRC(frame); ok {
			t.Error("the zeros were taken for a second CRC")
		}

		if _, err := ModbusReadResponse(frame, request); err == nil {
			t.Error("a frame with a bad CRC was accepted")
		}
	})

	t.Run("a frame is not stripped when it is valid as it is", func(t *testing.T) {

		// The registers are 0, the frame ends with its CRC. It is read as it is.
		frame := modbusResponse(1, 3, 0, 0)

		got, err := ModbusReadResponse(frame, request)

		if err != nil || !bytes.Equal(got, []byte{0, 0, 0, 0}) {
			t.Errorf("got % x, %v", got, err)
		}
	})

	failures := []struct {
		name  string
		frame []byte
		want  error
	}{
		{"too short", []byte{1, 3, 0}, ErrModbusShort},
		{"bad CRC", append(modbusResponse(1, 3, 1, 2)[:7], 0xde, 0xad), ErrModbusCRC},
		{"another slave", modbusResponse(2, 3, 1, 2), ErrModbusSlave},
		{"another function", modbusResponse(1, 4, 1, 2), ErrModbusFunction},
		{"fewer registers than asked for", modbusResponse(1, 3, 1), ErrModbusSize},
	}

	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {

			if _, err := ModbusReadResponse(tt.frame, request); !errors.Is(err, tt.want) {
				t.Errorf("got error %v, want %v", err, tt.want)
			}
		})
	}

	t.Run("a request that is not one", func(t *testing.T) {

		if _, err := ModbusReadResponse(modbusResponse(1, 3, 1, 2), []byte{1}); !errors.Is(err, ErrModbusShort) {
			t.Errorf("got error %v", err)
		}
	})
}

func TestModbusErrorUnknownCode(t *testing.T) {

	if got, want := (&ModbusError{Code: 99}).Error(), "modbus exception 99: unknown"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}
