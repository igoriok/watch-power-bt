// Package proto implements the binary protocols of the devices, without any I/O.
package proto

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"
	"strings"

	"watch-power-bt/io"
	"watch-power-bt/metrics"
)

// The binary format of the JK BMS protocol. The Bluetooth side is in devices/jk-bms-bt-conn.go.
// It is a port of the JK BMS support (JK02_24S / JK02_32S) of mpp-solar.

const (
	jkCommandCellData byte = 0x96
	jkCommandInfo     byte = 0x97

	jkRecordCellData byte = 0x02
	jkRecordInfo     byte = 0x03

	jkCommandSize   = 20
	jkFrameSize     = 300
	jkLongFrameSize = 320
	jkTypeOffset    = 4
)

// JkBmsBtProto selects the layout of the cell data record.
type JkBmsBtProto string

const (
	// JkBmsBtProtoJK02_24S is the layout used by BMS with up to 24 cells.
	JkBmsBtProtoJK02_24S JkBmsBtProto = "jk02_24s"
	// JkBmsBtProtoJK02_32S is the layout used by BMS with up to 32 cells.
	JkBmsBtProtoJK02_32S JkBmsBtProto = "jk02_32s"
)

var jkStartOfRecord = []byte{0x55, 0xaa, 0xeb, 0x90}

// jkTemperatureNotConnected is what the BMS reports, in 0.1 °C, for a temperature probe that is not connected.
const jkTemperatureNotConnected = -2000

// jkErrorNames are the errors of the bits of the errors bitmask, lowest bit first. Bit 3 is the current
// sensor anomaly, which the BMS reports regularly without it meaning anything, so it has no name.
var jkErrorNames = [32]string{
	"Wire resistance",
	"MOSFET overtemperature",
	"Cell count is not equal to settings",
	"",
	"Battery is fully charged",
	"Battery pack overvoltage",
	"Charge overcurrent",
	"Charge short circuit",
	"Charge overtemperature",
	"Charge undertemperature",
	"Coprocessor communication error",
	"Cell undervoltage",
	"Battery pack undervoltage",
	"Discharge overcurrent",
	"Discharge short circuit",
	"Discharge overtemperature",
	"Charging MOSFET abnormal",
	"Discharging MOSFET abnormal",
	"GPS disconnected",
	"Modify password in time",
	"Discharge on failed",
	"Battery overtemperature",
	"Temperature sensor anomaly",
	"PL module anomaly",
	"SCP release failed",
	"Discharge OCP II",
	"Discharge OCP III",
	"Discharge undertemperature alarm",
	"GPS remote lock",
}

// jkInfoLayout is the layout of a device info record. The record also holds the device passcode
// (offset 62, 16 bytes), the passcode (97, 5 bytes) and the setup passcode (118, 16 bytes), they are
// credentials of the BMS and are deliberately not decoded.
var jkInfoLayout = io.Layout{
	io.NewSegment(6, 16, io.String, metrics.NewString("device_model", "Model of the BMS")),
	io.NewSegment(22, 8, io.String, metrics.NewString("hardware_version", "Hardware version of the BMS")),
	io.NewSegment(30, 8, io.String, metrics.NewString("software_version", "Software version of the BMS")),
	io.NewSegment(38, 4, io.UInt32, metrics.NewCounter("device_uptime", "Time that the BMS has been running", "%d s")),
	io.NewSegment(42, 4, io.UInt32, metrics.NewCounter("power_on_times", "How many times the BMS was powered on", "%d")),
	io.NewSegment(46, 16, io.String, metrics.NewString("device_name", "Name of the BMS")),
	io.NewSegment(78, 8, io.String, metrics.NewString("manufacturing_date", "Manufacturing date of the BMS")),
	io.NewSegment(86, 11, io.String, metrics.NewString("serial_number", "Serial number of the BMS")),
	io.NewSegment(102, 16, io.String, metrics.NewString("user_data", "User data stored in the BMS")),
}

// The metrics that the cell data records of both layouts have, only at different offsets.
var (
	jkRecordCounter    = metrics.NewGauge("record_counter", "Counter of the cell data records, wraps around at 255", "%d")
	jkCellVoltage      = metrics.NewGauge("cell_voltage", "Voltage of the cell", "%.3f V")
	jkCellResistance   = metrics.NewGauge("cell_resistance", "Wire resistance of the cell", "%.3f Ω")
	jkAverageCellVolt  = metrics.NewGauge("average_cell_voltage", "Average voltage of the cells", "%.3f V")
	jkDeltaCellVolt    = metrics.NewGauge("delta_cell_voltage", "Difference between the highest and the lowest cell voltage", "%.3f V")
	jkBatteryVoltage   = metrics.NewGauge("battery_voltage", "Voltage of the battery", "%.3f V")
	jkBatteryPower     = metrics.NewGauge("battery_power", "Power of the battery, negative while discharging", "%.1f W")
	jkBatteryCurrent   = metrics.NewGauge("battery_current", "Current of the battery, negative while discharging", "%.3f A")
	jkBatteryTemp1     = metrics.NewGauge("battery_temperature_1", "Temperature of the first probe", "%.1f °C")
	jkBatteryTemp2     = metrics.NewGauge("battery_temperature_2", "Temperature of the second probe", "%.1f °C")
	jkMosTemperature   = metrics.NewGauge("mos_temperature", "Temperature of the MOSFETs", "%.1f °C")
	jkBatteryPercent   = metrics.NewGauge("battery_percent", "State of charge", "%d %%")
	jkCapacityRemain   = metrics.NewGauge("capacity_remaining", "Remaining capacity", "%.3f Ah")
	jkNominalCapacity  = metrics.NewGauge("nominal_capacity", "Nominal capacity", "%.3f Ah")
	jkCycleCount       = metrics.NewCounter("cycle_count", "Number of charging cycles", "%d")
	jkCycleCapacity    = metrics.NewCounter("cycle_capacity", "Total capacity of the charging cycles", "%.3f Ah")
	jkUptime           = metrics.NewCounter("uptime", "Time that the BMS has been running", "%d s")
	jkBalancingCurrent = metrics.NewGauge("balance_current", "Current of the balancer", "%.3f A")
)

// jk02_24sLayout is the layout of a cell data record of a BMS with up to 24 cells.
var jk02_24sLayout = slices.Concat(jkBmsBtCellSegments(24, 6, 64), jkBmsBtStatusSegments(0, 136, 2), io.Layout{
	io.NewSegment(5, 1, io.UInt8, jkRecordCounter),
	io.NewSegment(58, 2, io.Int16Div(1000), jkAverageCellVolt),
	io.NewSegment(60, 2, io.Int16Div(1000), jkDeltaCellVolt),
	io.NewSegment(62, 2, io.Int16Div(1000), metrics.NewGauge("balancer_current", "Current of the balancer", "%.3f A")),
	io.NewSegment(118, 4, io.UInt32Div(1000), jkBatteryVoltage),
	io.NewSegment(122, 4, jkBmsBtPower(118, 126), jkBatteryPower),
	io.NewSegment(126, 4, io.Int32Div(1000), jkBatteryCurrent),
	io.NewSegment(130, 2, jkBmsBtTemp, jkBatteryTemp1),
	io.NewSegment(132, 2, jkBmsBtTemp, jkBatteryTemp2),
	io.NewSegment(134, 2, jkBmsBtTemp, jkMosTemperature),
	io.NewSegment(141, 1, io.UInt8, jkBatteryPercent),
	io.NewSegment(142, 4, io.UInt32Div(1000), jkCapacityRemain),
	io.NewSegment(146, 4, io.UInt32Div(1000), jkNominalCapacity),
	io.NewSegment(150, 4, io.UInt32, jkCycleCount),
	io.NewSegment(154, 4, io.UInt32Div(1000), jkCycleCapacity),
	io.NewSegment(162, 4, io.UInt32, jkUptime),
})

// jk02_32sLayout is the layout of a cell data record of a BMS with up to 32 cells.
var jk02_32sLayout = slices.Concat(jkBmsBtCellSegments(32, 6, 80), jkBmsBtStatusSegments(32, 166, 4), io.Layout{
	io.NewSegment(5, 1, io.UInt8, jkRecordCounter),
	io.NewSegment(74, 2, io.Int16Div(1000), jkAverageCellVolt),
	io.NewSegment(76, 2, io.Int16Div(1000), jkDeltaCellVolt),
	io.NewSegment(144, 2, jkBmsBtTemp, jkMosTemperature),
	io.NewSegment(150, 4, io.UInt32Div(1000), jkBatteryVoltage),
	io.NewSegment(154, 4, jkBmsBtPower(150, 158), jkBatteryPower),
	io.NewSegment(158, 4, io.Int32Div(1000), jkBatteryCurrent),
	io.NewSegment(162, 2, jkBmsBtTemp, jkBatteryTemp1),
	io.NewSegment(164, 2, jkBmsBtTemp, jkBatteryTemp2),
	io.NewSegment(170, 2, io.Int16Div(1000), jkBalancingCurrent),
	io.NewSegment(173, 1, io.UInt8, jkBatteryPercent),
	io.NewSegment(174, 4, io.UInt32Div(1000), jkCapacityRemain),
	io.NewSegment(178, 4, io.UInt32Div(1000), jkNominalCapacity),
	io.NewSegment(182, 4, io.UInt32, jkCycleCount),
	io.NewSegment(186, 4, io.UInt32Div(1000), jkCycleCapacity),
	io.NewSegment(194, 4, io.UInt32, jkUptime),
})

// JkBmsBtBinaryHandler handles the binary side of the protocol: it builds the commands, reassembles the
// records that the BMS splits over several notifications and decodes them. Whoever talks to the BMS
// sends the commands and passes the notifications to push.
//
// The BMS may send records on its own, so complete records are kept until they are taken.
type JkBmsBtBinaryHandler struct {
	layout    io.Layout
	assembler jkBmsBtFrameAssembler
	frames    [][]byte
}

func NewJkBmsBtBinaryHandler(layout io.Layout) *JkBmsBtBinaryHandler {
	return &JkBmsBtBinaryHandler{layout: layout}
}

// InfoCommand returns the request for the device info record.
func (p *JkBmsBtBinaryHandler) InfoCommand() []byte {
	return jkBmsBtBuildCommand(jkCommandInfo)
}

// CellDataCommand returns the request for the cell data record.
func (p *JkBmsBtBinaryHandler) CellDataCommand() []byte {
	return jkBmsBtBuildCommand(jkCommandCellData)
}

// Discard drops the records received so far, complete or not. The BMS sends cell data on its own,
// so this is called before a request to make sure that the answer is not an older record.
func (p *JkBmsBtBinaryHandler) Discard() {

	p.assembler = jkBmsBtFrameAssembler{}
	p.frames = nil
}

// Push adds the bytes of a notification and returns the types of the records that became complete.
func (p *JkBmsBtBinaryHandler) Push(data []byte) []byte {

	var types []byte

	for _, frame := range p.assembler.push(data) {
		p.frames = append(p.frames, frame)
		types = append(types, frame[jkTypeOffset])
	}

	return types
}

// GetInfo decodes the first received device info record and drops the older records.
func (p *JkBmsBtBinaryHandler) GetInfo() ([]metrics.Metric, bool) {

	frame, ok := p.take(jkRecordInfo)

	if !ok {
		return nil, false
	}

	return jkInfoLayout.Decode(frame), true
}

// GetCellData decodes the first received cell data record and drops the older records.
func (p *JkBmsBtBinaryHandler) GetCellData() ([]metrics.Metric, bool) {

	frame, ok := p.take(jkRecordCellData)

	if !ok {
		return nil, false
	}

	return p.layout.Decode(frame), true
}

// take returns the first received record of the given type and drops the older ones.
func (p *JkBmsBtBinaryHandler) take(record byte) ([]byte, bool) {

	for i, frame := range p.frames {

		if frame[jkTypeOffset] == record {
			p.frames = p.frames[i+1:]
			return frame, true
		}
	}

	return nil, false
}

// jkBmsBtFrameAssembler reassembles records that the BMS splits over several notifications.
type jkBmsBtFrameAssembler struct {
	buf []byte
}

// push adds a notification and returns every record that is complete and has a valid checksum.
func (a *jkBmsBtFrameAssembler) push(data []byte) [][]byte {

	a.buf = append(a.buf, data...)

	var frames [][]byte

	for {
		start := bytes.Index(a.buf, jkStartOfRecord)

		if start < 0 {
			// Keep the tail, it may hold the beginning of a start of record marker.
			a.buf = a.buf[len(a.buf)-min(len(jkStartOfRecord)-1, len(a.buf)):]
			return frames
		}

		a.buf = a.buf[start:]

		size := a.completeSize()

		if size > 0 {
			frames = append(frames, bytes.Clone(a.buf[:size]))
			a.buf = a.buf[size:]
			continue
		}

		if len(a.buf) < jkLongFrameSize {
			// Not enough data to tell, the record may still be arriving.
			return frames
		}

		// Not a real start of record, look for the next one.
		a.buf = a.buf[1:]
	}
}

// completeSize returns the size of the complete record at the start of the buffer, or 0 if there is none.
// Like mpp-solar, a record is complete when it has one of the known sizes and its last byte
// is the checksum of the bytes before it.
func (a *jkBmsBtFrameAssembler) completeSize() int {

	for _, size := range [...]int{jkFrameSize, jkLongFrameSize} {

		if len(a.buf) >= size && jkBmsBtChecksum(a.buf[:size-1]) == a.buf[size-1] {
			return size
		}
	}

	return 0
}

// JkBmsBtLayoutFor returns the layout of the cell data record of the protocol, whose name is not
// case sensitive.
func JkBmsBtLayoutFor(protocol JkBmsBtProto) (io.Layout, error) {

	switch JkBmsBtProto(strings.ToLower(string(protocol))) {
	case JkBmsBtProtoJK02_24S:
		return jk02_24sLayout, nil
	case JkBmsBtProtoJK02_32S:
		return jk02_32sLayout, nil
	default:
		return nil, fmt.Errorf("unsupported JK BMS protocol %q, expected %s or %s", protocol, JkBmsBtProtoJK02_24S, JkBmsBtProtoJK02_32S)
	}
}

// jkBmsBtCellSegments returns the voltage and the resistance of every cell. The voltages and the
// resistances are 2 bytes each, one after another.
func jkBmsBtCellSegments(cells, voltageOffset, resistanceOffset int) io.Layout {

	segments := make(io.Layout, 0, cells*2)

	for i := 0; i < cells; i++ {

		voltage := voltageOffset + i*2

		cell := metrics.Label{Name: "cell", Value: fmt.Sprintf("%02d", i+1)}

		segments = append(segments,
			io.NewSegment(voltage, 2, jkBmsBtCellVoltage, jkCellVoltage.WithLabels(cell)),
			io.NewSegment(resistanceOffset+i*2, 2, jkBmsBtCellResistance(voltage), jkCellResistance.WithLabels(cell)),
		)
	}

	return segments
}

// jkBmsBtCellVoltage is a voltage in V. A cell that is not used reports zero, which has no value.
func jkBmsBtCellVoltage(frame, raw []byte) (interface{}, bool) {

	if binary.LittleEndian.Uint16(raw) == 0 {
		return nil, false
	}

	return io.Int16Div(1000)(frame, raw)
}

// jkBmsBtCellResistance returns the reader of a resistance in Ω of the cell whose voltage is at
// voltageOffset. It has no value when that cell is not used.
func jkBmsBtCellResistance(voltageOffset int) io.SegmentReader {

	return func(frame, raw []byte) (interface{}, bool) {

		if _, ok := jkBmsBtCellVoltage(frame, frame[voltageOffset:voltageOffset+2]); !ok {
			return nil, false
		}

		return io.Int16Div(1000)(frame, raw)
	}
}

// jkBmsBtStatusSegments returns the errors and the status flags of a cell data record. shift is how far
// the status area is moved by the cells after the 24th, 0 for 24 cells and 32 for 32 cells. The errors
// are the bitmask of size bytes at errorsOffset and their text.
func jkBmsBtStatusSegments(shift, errorsOffset, errorsSize int) io.Layout {

	return io.Layout{
		io.NewSegment(errorsOffset, errorsSize, jkBmsBtErrorsBitmask, metrics.NewGauge("errors_bitmask", "Bitmask of the errors of the BMS, one bit per error", "0x%x")),
		io.NewSegment(errorsOffset, errorsSize, jkBmsBtErrors, metrics.NewString("errors", "Errors of the BMS, separated by commas, empty if there are none")),
		io.NewSegment(140+shift, 1, io.UInt8, metrics.NewGauge("balancing_action", "What the balancer does: 0 off, 1 charging, 2 discharging", "%d")),
		io.NewSegment(158+shift, 1, io.UInt8, metrics.NewGauge("battery_health", "State of health", "%d %%")),
		io.NewSegment(159+shift, 1, io.Bool, metrics.NewBool("precharging_enabled", "Precharging is on")),
		io.NewSegment(166+shift, 1, io.Bool, metrics.NewBool("charging_enabled", "The charging MOSFET is on, so the battery can be charged")),
		io.NewSegment(167+shift, 1, io.Bool, metrics.NewBool("discharging_enabled", "The discharging MOSFET is on, so the battery can be discharged")),
		io.NewSegment(183+shift, 1, io.Bool, metrics.NewBool("heating", "Heating is on")),
	}
}

// jkBmsBtErrorsMask returns the errors bitmask of 2 or 4 bytes.
func jkBmsBtErrorsMask(raw []byte) uint32 {

	var mask uint32

	for i, b := range raw {
		mask |= uint32(b) << (8 * i)
	}

	return mask
}

// jkBmsBtErrorsBitmask is the errors bitmask.
func jkBmsBtErrorsBitmask(_, raw []byte) (interface{}, bool) {
	return jkBmsBtErrorsMask(raw), true
}

// jkBmsBtErrors is the text of the errors that are set in the errors bitmask, separated by commas.
// It is empty when there is no error.
func jkBmsBtErrors(_, raw []byte) (interface{}, bool) {

	mask := jkBmsBtErrorsMask(raw)

	var errs []string

	for bit, name := range jkErrorNames {

		if name != "" && mask&(1<<bit) != 0 {
			errs = append(errs, name)
		}
	}

	return strings.Join(errs, ", "), true
}

// jkBmsBtTemp is a temperature in °C. A probe that is not connected has no value.
func jkBmsBtTemp(frame, raw []byte) (interface{}, bool) {

	if int16(binary.LittleEndian.Uint16(raw)) == jkTemperatureNotConnected {
		return nil, false
	}

	return io.Int16Div(10)(frame, raw)
}

// jkBmsBtPower returns the reader of the power in W, which is the battery voltage times the current. The
// power field of the record is unsigned, it does not tell charging from discharging. The power is
// negative while discharging. voltageOffset and currentOffset are the offsets of the voltage and the current.
func jkBmsBtPower(voltageOffset, currentOffset int) io.SegmentReader {

	return func(frame, _ []byte) (interface{}, bool) {

		voltage := float64(binary.LittleEndian.Uint32(frame[voltageOffset:])) / 1000
		current := float64(int32(binary.LittleEndian.Uint32(frame[currentOffset:]))) / 1000

		return float32(voltage * current), true
	}
}

// jkBmsBtBuildCommand builds the 20 byte request: start of command, command code, zero padding and checksum.
func jkBmsBtBuildCommand(command byte) []byte {

	cmd := make([]byte, jkCommandSize)

	copy(cmd, []byte{0xaa, 0x55, 0x90, 0xeb})

	cmd[4] = command
	cmd[jkCommandSize-1] = jkBmsBtChecksum(cmd[:jkCommandSize-1])

	return cmd
}

func jkBmsBtChecksum(data []byte) byte {

	var sum byte

	for _, b := range data {
		sum += b
	}

	return sum
}
