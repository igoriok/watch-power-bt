package proto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

// The Modbus RTU frames of the read requests. The Solarman V5 data loggers carry them to the inverter.

// Modbus function codes of the read requests.
const (
	ModbusReadHoldingRegisters byte = 0x03
	ModbusReadInputRegisters   byte = 0x04
)

// modbusMinFrame is the size of the shortest frame, an exception: slave, function, code and the CRC.
const modbusMinFrame = 5

// ModbusError is the exception that the inverter answered a request with.
type ModbusError struct {
	Code byte
}

func (e *ModbusError) Error() string {

	names := map[byte]string{
		0x01: "illegal function",
		0x02: "illegal data address",
		0x03: "illegal data value",
		0x04: "server device failure",
		0x05: "acknowledge",
		0x06: "server device busy",
		0x08: "memory parity error",
		0x0a: "gateway path unavailable",
		0x0b: "gateway target device failed to respond",
	}

	name, ok := names[e.Code]

	if !ok {
		name = "unknown"
	}

	return fmt.Sprintf("modbus exception %d: %s", e.Code, name)
}

// Errors of a Modbus response that is not valid.
var (
	ErrModbusShort    = errors.New("modbus frame is too short")
	ErrModbusCRC      = errors.New("modbus frame has an invalid CRC")
	ErrModbusSlave    = errors.New("modbus frame is from another slave")
	ErrModbusFunction = errors.New("modbus frame answers another function")
	ErrModbusSize     = errors.New("modbus frame has not the size of the registers that were asked for")
)

// ModbusReadRequest builds the request that reads count registers from start. function is
// ModbusReadHoldingRegisters or ModbusReadInputRegisters.
func ModbusReadRequest(slave, function byte, start, count uint16) []byte {

	frame := []byte{slave, function}

	frame = binary.BigEndian.AppendUint16(frame, start)
	frame = binary.BigEndian.AppendUint16(frame, count)

	return modbusAppendCRC(frame)
}

// ModbusReadResponse checks the response of a read request and returns the bytes of the registers,
// two per register and big-endian. A response of the inverter with an exception is a *ModbusError.
// Some loggers send the CRC twice, which is repaired.
func ModbusReadResponse(frame, request []byte) ([]byte, error) {

	if len(request) < modbusMinFrame+1 {
		return nil, fmt.Errorf("the request is not a read request: %w", ErrModbusShort)
	}

	registers, err := modbusParseRead(frame, request)

	if err == nil {
		return registers, nil
	}

	// A CRC that was added twice is the CRC of the frame with its own CRC, so such a frame passes the
	// check of the CRC and only fails on its size. Try again without the two bytes.
	if stripped, ok := modbusStripDoubleCRC(frame); ok {

		registers, errStripped := modbusParseRead(stripped, request)

		if errStripped == nil {
			return registers, nil
		}
	}

	return nil, err
}

// modbusParseRead checks the response of a read request as it is.
func modbusParseRead(frame, request []byte) ([]byte, error) {

	if len(frame) < modbusMinFrame {
		return nil, ErrModbusShort
	}

	if !modbusValidCRC(frame) {
		return nil, ErrModbusCRC
	}

	if frame[0] != request[0] {
		return nil, ErrModbusSlave
	}

	if frame[1] == request[1]|0x80 {
		return nil, &ModbusError{Code: frame[2]}
	}

	if frame[1] != request[1] {
		return nil, ErrModbusFunction
	}

	size := int(binary.BigEndian.Uint16(request[4:6])) * 2

	if int(frame[2]) != size || len(frame) != 3+size+2 {
		return nil, ErrModbusSize
	}

	return frame[3 : 3+size], nil
}

// modbusCRC16 is the CRC of Modbus RTU: polynomial 0xA001, start value 0xFFFF.
func modbusCRC16(data []byte) uint16 {

	crc := uint16(0xffff)

	for _, b := range data {

		crc ^= uint16(b)

		for i := 0; i < 8; i++ {

			if crc&1 != 0 {
				crc = crc>>1 ^ 0xa001
			} else {
				crc >>= 1
			}
		}
	}

	return crc
}

// modbusAppendCRC adds the CRC, low byte first.
func modbusAppendCRC(frame []byte) []byte {
	return binary.LittleEndian.AppendUint16(frame, modbusCRC16(frame))
}

// modbusValidCRC tells whether the last two bytes are the CRC of the bytes before them.
func modbusValidCRC(frame []byte) bool {
	return binary.LittleEndian.Uint16(frame[len(frame)-2:]) == modbusCRC16(frame[:len(frame)-2])
}

// modbusStripDoubleCRC removes the two zero bytes that some loggers add to a frame, as if the CRC was
// added twice. ok is false when the frame does not end with them or what is left has no valid CRC.
func modbusStripDoubleCRC(frame []byte) (stripped []byte, ok bool) {

	if len(frame) < modbusMinFrame+2 || !bytes.HasSuffix(frame, []byte{0, 0}) {
		return frame, false
	}

	stripped = frame[:len(frame)-2]

	if !modbusValidCRC(stripped) {
		return frame, false
	}

	return stripped, true
}
