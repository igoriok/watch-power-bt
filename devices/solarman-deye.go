package devices

import (
	"encoding/binary"
	"time"

	"watch-power-bt/io"
	"watch-power-bt/metrics"
	"watch-power-bt/proto"
)

// solarmanBlock is a range of registers that is read as one record. The registers are two bytes each, so the
// register at address is at (address - start) * 2 in the record.
type solarmanBlock struct {
	function byte
	start    uint16
	count    uint16

	// interval is the shortest time between two reads of the block in a stream. A block without one is read in
	// every cycle of the stream, which is every interval of the configuration.
	interval time.Duration

	layout io.Layout
}

// How often a stream reads the blocks that change slowly. ha-solarman reads the data of the battery management
// system once a minute, and its meter data, which are energy counters like the energy block, every 30 seconds.
const (
	solarmanDeyeBMSInterval    = time.Minute
	solarmanDeyeEnergyInterval = 30 * time.Second
)

// The models whose registers are known, the single-phase hybrid inverters of Deye (which Sunsynk sells as well).
// Their registers differ in a few places, so each model has its own.
const (
	solarmanModelDeyeSG01LP1 = "deye-sg01lp1"
	solarmanModelDeyeSG02LP1 = "deye-sg02lp1"
	solarmanModelDeyeSG03LP1 = "deye-sg03lp1"

	// The SG05LP1 (SUN-xK-SG05LP1-EU) has no register map of its own that is known. It is the successor of the
	// SG03LP1, so it reads with that map, as a compatibility mode. Check the values against the display.
	solarmanModelDeyeSG05LP1 = "deye-sg05lp1"
)

// solarmanModelBMSSuffix is added to the name of a model to get the model that reads the data of the battery
// management system too, like "deye-sg03lp1-bms". Only an inverter with a battery that talks to it has them.
const solarmanModelBMSSuffix = "-bms"

// solarmanModels are the registers of the inverters that can be read, by model. Every model is there twice, as
// it is and with the suffix solarmanModelBMSSuffix.
var solarmanModels = solarmanDeyeModels(map[string]solarmanDeyeVariant{
	solarmanModelDeyeSG01LP1: {totalGridImport: solarmanDeyeImport32(79)},
	solarmanModelDeyeSG02LP1: {totalGridImport: solarmanDeyeImport32(80), pv3: true, gridPowerFactor: 10},
	solarmanModelDeyeSG03LP1: {totalGridImport: solarmanDeyeImport16AndFrequency},
	solarmanModelDeyeSG05LP1: {totalGridImport: solarmanDeyeImport32AndFrequency(80)},
})

// solarmanDeyeModels builds the blocks of every variant, for the model without and with the data of the battery
// management system.
func solarmanDeyeModels(variants map[string]solarmanDeyeVariant) map[string][]solarmanBlock {

	models := make(map[string][]solarmanBlock, len(variants)*2)

	for name, variant := range variants {

		models[name] = solarmanDeyeBlocks(variant)

		variant.bms = true

		models[name+solarmanModelBMSSuffix] = solarmanDeyeBlocks(variant)
	}

	return models
}

// solarmanRegister is the segment of the 16 bit register at address of the block that starts at start.
func solarmanRegister(start, address uint16, reader io.SegmentReader, def metrics.Def) io.Segment {
	return io.NewSegment(int(address-start)*2, 2, reader, def)
}

// solarmanEnergy32 is the segment of a 32 bit value that is in two registers, the low word first. The
// words are not always next to each other, so each has its address.
func solarmanEnergy32(start, low, high uint16, divisor float32, def metrics.Def) io.Segment {

	read := func(frame, _ []byte) (any, bool) {

		lowWord := binary.BigEndian.Uint16(frame[int(low-start)*2:])
		highWord := binary.BigEndian.Uint16(frame[int(high-start)*2:])

		return float32(uint32(highWord)<<16|uint32(lowWord)) / divisor, true
	}

	return io.NewSegment(int(low-start)*2, 2, read, def)
}

// solarmanTemperature is a temperature in °C that the inverter reports as tenths of a degree with an
// offset of 1000, so that it can be negative.
func solarmanTemperature(_, raw []byte) (any, bool) {
	return float32(int(binary.BigEndian.Uint16(raw))-1000) / 10, true
}

// solarmanInt16Times is a signed 16 bit value that is multiplied by factor, as a whole number.
func solarmanInt16Times(factor int32) io.SegmentReader {

	return func(_, raw []byte) (any, bool) {
		return int32(int16(binary.BigEndian.Uint16(raw))) * factor, true
	}
}

// solarmanDeyeVariant is what differs between the single-phase hybrid inverters of Deye.
type solarmanDeyeVariant struct {
	// totalGridImport are the segments of the energy that was taken from the grid in total, which is kept
	// differently by each model. They get the start of the block.
	totalGridImport func(start uint16) io.Layout

	// pv3 is whether the inverter has a third PV string.
	pv3 bool

	// gridPowerFactor is what the grid power is multiplied with, when it is not reported in watts. A value
	// that is not set (zero) is 1.
	gridPowerFactor int32

	// bms is whether the data of the battery management system is read.
	bms bool
}

// solarmanDeyeImport32 is the total energy from the grid in two registers, 78 and high.
func solarmanDeyeImport32(high uint16) func(start uint16) io.Layout {

	return func(start uint16) io.Layout {
		return io.Layout{
			solarmanEnergy32(start, 78, high, 10, metrics.NewCounter("total_grid_import", "Energy taken from the grid in total", "%.1f kWh")),
		}
	}
}

// solarmanDeyeImport16AndFrequency is the total energy from the grid in register 78 alone, which leaves 79 for
// the frequency of the grid. This is how the SG03LP1 has it.
func solarmanDeyeImport16AndFrequency(start uint16) io.Layout {

	return io.Layout{
		solarmanRegister(start, 78, io.UInt16BEDiv(10), metrics.NewCounter("total_grid_import", "Energy taken from the grid in total", "%.1f kWh")),
		solarmanRegister(start, 79, io.UInt16BEDiv(100), metrics.NewGauge("grid_frequency", "Frequency of the grid", "%.2f Hz")),
	}
}

// solarmanDeyeImport32AndFrequency is the total energy from the grid in registers 78 and high, with the
// frequency of the grid in 79. When high is 0, the value is the one of register 78 alone, so it is the same
// as the SG03LP1 has it, but it does not stop at 6553.5 kWh. This is how the Deye protocol document has it.
func solarmanDeyeImport32AndFrequency(high uint16) func(start uint16) io.Layout {

	return func(start uint16) io.Layout {

		layout := solarmanDeyeImport32(high)(start)

		return append(layout, solarmanRegister(start, 79, io.UInt16BEDiv(100), metrics.NewGauge("grid_frequency", "Frequency of the grid", "%.2f Hz")))
	}
}

// The registers of the Deye hybrid inverters are holding registers. The addresses and scales are the ones of
// the register tables that users of these inverters report to work (deye-inverter-mqtt).
func solarmanDeyeBlocks(v solarmanDeyeVariant) []solarmanBlock {

	if v.gridPowerFactor == 0 {
		v.gridPowerFactor = 1
	}

	blocks := []solarmanBlock{
		solarmanDeyeState(),
		solarmanDeyeEnergy(v),
		solarmanDeyePV(v),
		solarmanDeyeLive(v),
	}

	if v.bms {
		blocks = append(blocks, solarmanDeyeBMS())
	}

	return blocks
}

// solarmanDeyeState is the block of the state of the inverter, register 59: 0 standby, 1 self-test, 2 normal,
// 3 alarm, 4 fault.
func solarmanDeyeState() solarmanBlock {

	const start = 59

	return solarmanBlock{
		function: proto.ModbusReadHoldingRegisters,
		start:    start,
		count:    1,
		layout: io.Layout{
			solarmanRegister(start, 59, io.UInt16BE, metrics.NewGauge("device_state", "State of the inverter: 0 standby, 1 self-test, 2 normal, 3 alarm, 4 fault", "%d")),
		},
	}
}

// solarmanDeyeEnergy is the block of the energy of the day and in total, the frequency of the grid and the
// temperatures, registers 70 to 108. It changes slowly, so a stream reads it less often.
func solarmanDeyeEnergy(v solarmanDeyeVariant) solarmanBlock {

	const (
		start = 70
		last  = 108
	)

	kwh := func(name, description string) metrics.Def {
		return metrics.NewGauge(name, description, "%.1f kWh")
	}

	total := func(name, description string) metrics.Def {
		return metrics.NewCounter(name, description, "%.1f kWh")
	}

	layout := io.Layout{
		solarmanRegister(start, 70, io.UInt16BEDiv(10), kwh("day_battery_charge", "Energy that the battery was charged with today")),
		solarmanRegister(start, 71, io.UInt16BEDiv(10), kwh("day_battery_discharge", "Energy that the battery gave today")),
		solarmanEnergy32(start, 72, 73, 10, total("total_battery_charge", "Energy that the battery was charged with in total")),
		solarmanEnergy32(start, 74, 75, 10, total("total_battery_discharge", "Energy that the battery gave in total")),
		solarmanRegister(start, 76, io.UInt16BEDiv(10), kwh("day_grid_import", "Energy taken from the grid today")),
		solarmanRegister(start, 77, io.UInt16BEDiv(10), kwh("day_grid_export", "Energy given to the grid today")),
	}

	layout = append(layout, v.totalGridImport(start)...)

	layout = append(layout,
		solarmanEnergy32(start, 81, 82, 10, total("total_grid_export", "Energy given to the grid in total")),
		solarmanRegister(start, 84, io.UInt16BEDiv(10), kwh("day_load_energy", "Energy that the load took today")),
		solarmanEnergy32(start, 85, 86, 10, total("total_load_energy", "Energy that the load took in total")),
		solarmanRegister(start, 90, solarmanTemperature, metrics.NewGauge("dc_temperature", "Temperature of the DC side of the inverter", "%.1f °C")),
		solarmanRegister(start, 91, solarmanTemperature, metrics.NewGauge("ac_temperature", "Temperature of the AC side of the inverter", "%.1f °C")),
		solarmanEnergy32(start, 96, 97, 10, total("total_pv_energy", "Energy of the PV strings in total")),
		solarmanRegister(start, 108, io.UInt16BEDiv(10), kwh("day_pv_energy", "Energy of the PV strings today")),
	)

	return solarmanBlock{
		function: proto.ModbusReadHoldingRegisters,
		start:    start,
		count:    last - start + 1,
		interval: solarmanDeyeEnergyInterval,
		layout:   layout,
	}
}

// solarmanDeyePV is the block of the voltage and the current of the PV strings, registers 109 to 112, or to 114
// with a third PV string. They follow the sun, so a stream reads them in every cycle.
func solarmanDeyePV(v solarmanDeyeVariant) solarmanBlock {

	const start = 109

	last := uint16(112)

	layout := io.Layout{
		solarmanRegister(start, 109, io.UInt16BEDiv(10), metrics.NewGauge("pv1_voltage", "Voltage of the first PV string", "%.1f V")),
		solarmanRegister(start, 110, io.UInt16BEDiv(10), metrics.NewGauge("pv1_current", "Current of the first PV string", "%.1f A")),
		solarmanRegister(start, 111, io.UInt16BEDiv(10), metrics.NewGauge("pv2_voltage", "Voltage of the second PV string", "%.1f V")),
		solarmanRegister(start, 112, io.UInt16BEDiv(10), metrics.NewGauge("pv2_current", "Current of the second PV string", "%.1f A")),
	}

	if v.pv3 {
		last = 114

		layout = append(layout,
			solarmanRegister(start, 113, io.UInt16BEDiv(10), metrics.NewGauge("pv3_voltage", "Voltage of the third PV string", "%.1f V")),
			solarmanRegister(start, 114, io.UInt16BEDiv(10), metrics.NewGauge("pv3_current", "Current of the third PV string", "%.1f A")),
		)
	}

	return solarmanBlock{
		function: proto.ModbusReadHoldingRegisters,
		start:    start,
		count:    last - start + 1,
		layout:   layout,
	}
}

// solarmanDeyeLive is the block of the power of the grid, the inverter, the PV strings and the battery,
// registers 150 to 193.
func solarmanDeyeLive(v solarmanDeyeVariant) solarmanBlock {

	const start = 150

	power := func(name, description string) metrics.Def {
		return metrics.NewGauge(name, description+", the sign is the one that the inverter reports", "%d W")
	}

	gridPower := io.SegmentReader(io.Int16BE)

	if v.gridPowerFactor != 1 {
		gridPower = solarmanInt16Times(v.gridPowerFactor)
	}

	// The values of the lines have the label line, l1 or l2. The total of a metric that has one, like the power
	// of the inverter, has the same name and no label.
	l1 := metrics.Label{Name: "line", Value: "l1"}
	l2 := metrics.Label{Name: "line", Value: "l2"}

	var (
		gridVoltage     = metrics.NewGauge("grid_voltage", "Voltage of the grid, on a line or in total", "%.1f V")
		outputVoltage   = metrics.NewGauge("output_voltage", "Voltage of the output of the inverter, of a line or in total", "%.1f V")
		loadVoltage     = metrics.NewGauge("load_voltage", "Voltage of the load on a line", "%.1f V")
		gridCurrent     = metrics.NewGauge("grid_current", "Current of the grid on a line, the sign is the one that the inverter reports", "%.2f A")
		externalCTCurr  = metrics.NewGauge("external_ct_current", "Current that the external CT measures on a line, the sign is the one that the inverter reports", "%.2f A")
		inverterCurrent = metrics.NewGauge("inverter_current", "Current of the inverter on a line", "%.2f A")
		gridPowerDef    = power("grid_power", "Power of the grid, on a line or in total")
		externalCT      = power("external_ct_power", "Power that the external CT measures, on a line or in total")
		inverterPower   = power("inverter_power", "Power of the inverter, on a line or in total")
		loadPower       = power("load_power", "Power of the load, on a line or in total")
	)

	layout := io.Layout{
		solarmanRegister(start, 150, io.UInt16BEDiv(10), gridVoltage.WithLabels(l1)),
		solarmanRegister(start, 151, io.UInt16BEDiv(10), gridVoltage.WithLabels(l2)),
		solarmanRegister(start, 152, io.UInt16BEDiv(10), gridVoltage),
		solarmanRegister(start, 154, io.UInt16BEDiv(10), outputVoltage.WithLabels(l1)),
		solarmanRegister(start, 155, io.UInt16BEDiv(10), outputVoltage.WithLabels(l2)),
		solarmanRegister(start, 156, io.UInt16BEDiv(10), outputVoltage),
		solarmanRegister(start, 157, io.UInt16BEDiv(10), loadVoltage.WithLabels(l1)),
		solarmanRegister(start, 158, io.UInt16BEDiv(10), loadVoltage.WithLabels(l2)),
		solarmanRegister(start, 160, io.Int16BEDiv(100), gridCurrent.WithLabels(l1)),
		solarmanRegister(start, 161, io.Int16BEDiv(100), gridCurrent.WithLabels(l2)),
		solarmanRegister(start, 162, io.Int16BEDiv(100), externalCTCurr.WithLabels(l1)),
		solarmanRegister(start, 163, io.Int16BEDiv(100), externalCTCurr.WithLabels(l2)),
		solarmanRegister(start, 164, io.Int16BEDiv(100), inverterCurrent.WithLabels(l1)),
		solarmanRegister(start, 165, io.Int16BEDiv(100), inverterCurrent.WithLabels(l2)),
		solarmanRegister(start, 166, io.UInt16BE, metrics.NewGauge("micro_inverter_power", "Power of the micro inverter that is connected to the inverter", "%d W")),
		solarmanRegister(start, 167, io.Int16BE, gridPowerDef.WithLabels(l1)),
		solarmanRegister(start, 168, io.Int16BE, gridPowerDef.WithLabels(l2)),
		solarmanRegister(start, 169, gridPower, gridPowerDef),
		solarmanRegister(start, 170, io.Int16BE, externalCT.WithLabels(l1)),
		solarmanRegister(start, 171, io.Int16BE, externalCT.WithLabels(l2)),
		solarmanRegister(start, 172, io.Int16BE, externalCT),
		solarmanRegister(start, 173, io.Int16BE, inverterPower.WithLabels(l1)),
		solarmanRegister(start, 174, io.Int16BE, inverterPower.WithLabels(l2)),
		solarmanRegister(start, 175, io.Int16BE, inverterPower),
		solarmanRegister(start, 176, io.Int16BE, loadPower.WithLabels(l1)),
		solarmanRegister(start, 177, io.Int16BE, loadPower.WithLabels(l2)),
		solarmanRegister(start, 178, io.Int16BE, loadPower),
		solarmanRegister(start, 182, solarmanTemperature, metrics.NewGauge("battery_temperature", "Temperature of the battery", "%.1f °C")),
		solarmanRegister(start, 183, io.UInt16BEDiv(100), metrics.NewGauge("battery_voltage", "Voltage of the battery", "%.2f V")),
		solarmanRegister(start, 184, io.UInt16BE, metrics.NewGauge("battery_percent", "State of charge of the battery", "%d %%")),
		solarmanRegister(start, 186, io.UInt16BE, metrics.NewGauge("pv1_power", "Power of the first PV string", "%d W")),
		solarmanRegister(start, 187, io.UInt16BE, metrics.NewGauge("pv2_power", "Power of the second PV string", "%d W")),
	}

	if v.pv3 {
		layout = append(layout, solarmanRegister(start, 188, io.UInt16BE, metrics.NewGauge("pv3_power", "Power of the third PV string", "%d W")))
	}

	layout = append(layout,
		solarmanRegister(start, 189, io.UInt16BE, metrics.NewGauge("battery_status", "Status of the battery as the inverter reports it", "%d")),
		solarmanRegister(start, 190, io.Int16BE, power("battery_power", "Power of the battery")),
		solarmanRegister(start, 191, io.Int16BEDiv(100), metrics.NewGauge("battery_current", "Current of the battery, the sign is the one that the inverter reports", "%.2f A")),
		solarmanRegister(start, 192, io.UInt16BEDiv(100), metrics.NewGauge("load_frequency", "Frequency of the load", "%.2f Hz")),
		solarmanRegister(start, 193, io.UInt16BEDiv(100), metrics.NewGauge("output_frequency", "Frequency of the output of the inverter", "%.2f Hz")),
	)

	return solarmanBlock{
		function: proto.ModbusReadHoldingRegisters,
		start:    start,
		count:    193 - start + 1,
		layout:   layout,
	}
}

// solarmanDeyeBMS is the block of what the battery management system of the battery tells the inverter,
// registers 312 to 319. An inverter without a battery that talks to it does not have them.
func solarmanDeyeBMS() solarmanBlock {

	const start = 312

	return solarmanBlock{
		function: proto.ModbusReadHoldingRegisters,
		start:    start,
		count:    319 - start + 1,
		interval: solarmanDeyeBMSInterval,
		layout: io.Layout{
			solarmanRegister(start, 312, io.UInt16BEDiv(100), metrics.NewGauge("bms_charge_voltage", "Voltage that the battery management system wants the battery charged with", "%.2f V")),
			solarmanRegister(start, 313, io.UInt16BEDiv(100), metrics.NewGauge("bms_discharge_voltage", "Voltage that the battery management system allows the battery to be discharged to", "%.2f V")),
			solarmanRegister(start, 314, io.UInt16BE, metrics.NewGauge("bms_charge_current_limit", "Current that the battery management system allows for charging", "%d A")),
			solarmanRegister(start, 315, io.UInt16BE, metrics.NewGauge("bms_discharge_current_limit", "Current that the battery management system allows for discharging", "%d A")),
			solarmanRegister(start, 316, io.UInt16BE, metrics.NewGauge("bms_soc", "State of charge that the battery management system reports", "%d %%")),
			solarmanRegister(start, 317, io.UInt16BEDiv(100), metrics.NewGauge("bms_voltage", "Voltage that the battery management system reports", "%.2f V")),
			solarmanRegister(start, 318, io.Int16BE, metrics.NewGauge("bms_current", "Current that the battery management system reports, the sign is the one that the inverter reports", "%d A")),
			solarmanRegister(start, 319, io.UInt16BEDiv(10), metrics.NewGauge("bms_temperature", "Temperature that the battery management system reports", "%.1f °C")),
		},
	}
}
