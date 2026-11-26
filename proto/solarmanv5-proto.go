package proto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// The Solarman V5 protocol of the Wi-Fi data loggers of inverters, on TCP port 8899. A V5 frame carries a
// Modbus RTU frame to the inverter and back. It is a port of pysolarmanv5 (docs/solarmanv5_protocol.rst).
// All fields of the V5 frame are little-endian, the Modbus frame inside it is not.

const (
	solarmanV5Start byte = 0xa5
	solarmanV5End   byte = 0x15

	// The control codes, the second byte of the control code. A response has the code of its request
	// minus 0x30.
	solarmanV5Handshake byte = 0x41
	solarmanV5Data      byte = 0x42
	solarmanV5Info      byte = 0x43
	solarmanV5Request   byte = 0x45
	solarmanV5Heartbeat byte = 0x47
	solarmanV5Report    byte = 0x48

	// solarmanV5FrameType says that the frame is for the inverter.
	solarmanV5FrameType byte = 0x02

	solarmanV5HeaderSize  = 11
	solarmanV5TrailerSize = 2

	// solarmanV5Framing is what the frame has besides the payload, the length field counts the payload.
	solarmanV5Framing = solarmanV5HeaderSize + solarmanV5TrailerSize

	// solarmanV5RequestHead is the payload before the Modbus frame of a request: the frame type,
	// the sensor type and three times. The head of a response is the frame type, a status and three times.
	solarmanV5RequestHead  = 15
	solarmanV5ResponseHead = 14

	// solarmanV5ModbusOffset is where the Modbus frame starts in a response.
	solarmanV5ModbusOffset = solarmanV5HeaderSize + solarmanV5ResponseHead

	// solarmanV5MaxPayload is the longest payload that is believed, a larger length is garbage.
	solarmanV5MaxPayload = 1024
)

// Errors of a V5 response that is not valid, in the order that they are checked.
var (
	ErrSolarmanV5Short     = errors.New("V5 frame is too short")
	ErrSolarmanV5Markers   = errors.New("V5 frame has an invalid start or end")
	ErrSolarmanV5Checksum  = errors.New("V5 frame has an invalid checksum")
	ErrSolarmanV5Sequence  = errors.New("V5 frame has not the sequence number of the request")
	ErrSolarmanV5Serial    = errors.New("V5 frame is from another data logger")
	ErrSolarmanV5Control   = errors.New("V5 frame has not the control code of a response")
	ErrSolarmanV5FrameType = errors.New("V5 frame is not from the inverter")
	ErrSolarmanV5Modbus    = errors.New("V5 frame has no valid modbus frame")
)

// SolarmanV5Request builds the V5 frame that carries the Modbus request to the data logger with the serial.
// The low byte of seq is what the logger echoes in its answer.
func SolarmanV5Request(serial uint32, seq uint16, modbus []byte) []byte {

	length := solarmanV5RequestHead + len(modbus)

	frame := make([]byte, 0, solarmanV5Framing+length)

	frame = append(frame, solarmanV5Start)
	frame = binary.LittleEndian.AppendUint16(frame, uint16(length))
	frame = append(frame, 0x10, solarmanV5Request)
	frame = binary.LittleEndian.AppendUint16(frame, seq)
	frame = binary.LittleEndian.AppendUint32(frame, serial)

	frame = append(frame, solarmanV5FrameType)
	frame = append(frame, make([]byte, solarmanV5RequestHead-1)...) // the sensor type and the three times
	frame = append(frame, modbus...)

	return solarmanV5Seal(frame)
}

// SolarmanV5Response checks the V5 frame that answers the request with the serial of the logger and the
// low byte seq of the sequence number, and returns the Modbus frame in it. A frame that is shorter than
// a Modbus frame holds the code of an exception, which is a *ModbusError.
func SolarmanV5Response(frame []byte, serial uint32, seq byte) ([]byte, error) {

	if len(frame) < solarmanV5Framing {
		return nil, ErrSolarmanV5Short
	}

	if frame[0] != solarmanV5Start || frame[len(frame)-1] != solarmanV5End {
		return nil, ErrSolarmanV5Markers
	}

	if frame[len(frame)-2] != solarmanV5Checksum(frame[1:len(frame)-2]) {
		return nil, ErrSolarmanV5Checksum
	}

	if frame[5] != seq {
		return nil, ErrSolarmanV5Sequence
	}

	// The serial of the logger is not a secret, and it is what a wrong configuration needs to be fixed.
	if got := binary.LittleEndian.Uint32(frame[7:11]); got != serial {
		return nil, fmt.Errorf("%w: it is %d, the configured one is %d", ErrSolarmanV5Serial, got, serial)
	}

	if frame[4] != solarmanV5Request-0x30 {
		return nil, ErrSolarmanV5Control
	}

	if len(frame) < solarmanV5ModbusOffset+solarmanV5TrailerSize || frame[11] != solarmanV5FrameType {
		return nil, ErrSolarmanV5FrameType
	}

	modbus := frame[solarmanV5ModbusOffset : len(frame)-solarmanV5TrailerSize]

	if len(modbus) < modbusMinFrame {

		// The logger answers an error with the code of the exception where the Modbus frame should be.
		if len(modbus) > 0 && modbus[0] >= 0x01 && modbus[0] <= 0x0b {
			return nil, fmt.Errorf("V5 frame: %w", &ModbusError{Code: modbus[0]})
		}

		return nil, ErrSolarmanV5Modbus
	}

	return modbus, nil
}

// SolarmanV5IsProtocolFrame tells whether the frame is one that the logger sends by itself, a handshake, data,
// info, heartbeat or report. It is not the answer to a request, but it wants an answer of its own,
// see SolarmanV5TimeResponse.
func SolarmanV5IsProtocolFrame(frame []byte) bool {

	if len(frame) < 5 {
		return false
	}

	switch frame[4] {
	case solarmanV5Handshake, solarmanV5Data, solarmanV5Info, solarmanV5Heartbeat, solarmanV5Report:
		return true
	default:
		return false
	}
}

// SolarmanV5TimeResponse builds the answer to a frame that the logger sent by itself, which tells it the time.
func SolarmanV5TimeResponse(request []byte, now time.Time) []byte {

	frame := make([]byte, 0, solarmanV5Framing+10)

	frame = append(frame, solarmanV5Start)
	frame = binary.LittleEndian.AppendUint16(frame, 10)
	frame = append(frame, 0x10, request[4]-0x30)

	// The first byte of the sequence number is the one of the request plus one.
	frame = append(frame, request[5]+1, request[6])
	frame = append(frame, request[7:11]...)

	frame = binary.LittleEndian.AppendUint16(frame, 0x0100)
	frame = binary.LittleEndian.AppendUint32(frame, uint32(now.Unix()))
	frame = binary.LittleEndian.AppendUint32(frame, 0)

	return solarmanV5Seal(frame)
}

// SolarmanV5Assembler cuts the bytes that the logger sends into V5 frames, which can arrive in pieces
// or together.
type SolarmanV5Assembler struct {
	buf []byte
}

// Push adds the bytes that were received and returns the frames that are complete and valid, in order.
// Bytes in front of the start of a frame and frames that have no valid end or checksum are dropped.
func (a *SolarmanV5Assembler) Push(data []byte) [][]byte {

	a.buf = append(a.buf, data...)

	var frames [][]byte

	for {
		start := bytes.IndexByte(a.buf, solarmanV5Start)

		if start < 0 {
			a.buf = nil
			return frames
		}

		a.buf = a.buf[start:]

		if len(a.buf) < 3 {
			return frames
		}

		payload := int(binary.LittleEndian.Uint16(a.buf[1:3]))

		if payload > solarmanV5MaxPayload {
			// Not the start of a frame, look for the next one.
			a.buf = a.buf[1:]
			continue
		}

		size := solarmanV5Framing + payload

		if len(a.buf) < size {
			return frames
		}

		frame := a.buf[:size]

		if frame[size-1] != solarmanV5End || frame[size-2] != solarmanV5Checksum(frame[1:size-2]) {
			a.buf = a.buf[1:]
			continue
		}

		frames = append(frames, bytes.Clone(frame))

		a.buf = a.buf[size:]
	}
}

// solarmanV5Checksum is the sum of the bytes, modulo 256.
func solarmanV5Checksum(data []byte) byte {

	var sum byte

	for _, b := range data {
		sum += b
	}

	return sum
}

// solarmanV5Seal adds the checksum, which is of everything but the start, and the end.
func solarmanV5Seal(frame []byte) []byte {
	return append(frame, solarmanV5Checksum(frame[1:]), solarmanV5End)
}
