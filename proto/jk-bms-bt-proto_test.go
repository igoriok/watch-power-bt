package proto

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"math"
	"reflect"
	"strings"
	"testing"

	"watch-power-bt/io"
	"watch-power-bt/metrics"
)

// Records taken from the mpp-solar test suite.
const jk02_24sRecordHex = "55aaeb9002b52e0d280dfa0c2e0d2f0d220d220d130d190d1d0d1d0d170d1f0d160dfb0c1f0d00000000000000000000000000000000ffff00001c0d350004029b00c600a000b300bc00cc00be00b100b4002d013d01b000a100ab00b200ad0000000000000000000000000000000000000000000000bcd1000000000000000000001e0116013c010000000000636b0c0300400d030000000000dc4d010064000000781e16000101480a000000000000000000000000070101000000980400000000260141400000000037feffff00000001000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000080"

const jk02_32sRecord = "U\xaa\xeb\x90\x02a6\x0c8\x0c)\x0c:\x0c5\x0c:\x0c8\x0c:\x0c\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\xff\x00\x00\x009\x0c\x1c\x00\x03\x028\x009\x008\x008\x008\x008\x007\x008\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\xdc\x00\x00\x00\x00\x00\xc5a\x00\x00\xb2E\x03\x00\x88\xde\xff\xff\xd4\x00\xca\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\xc0E\x04\x00\x0b\x00\x00\x00\xf2\xe00\x00d\x00\x00\x00\xae\x170\x00\x01\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\xff\x00\x01\x00\x00\x00\xfc\x03#\x00*\x00\xca\xfa@@\x00\x00\x00\x00\xc6\t\xa1\x1b\x00\x01\x00\x01\xbb\x05\x00\x00\x8a\xd4O\x00\x00\x00\x00\x00\xdc\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\xfe\xff\x7f\xdc\x0f\x01\x00\x00\x00\x00\x00\x00Q"

// Device info records taken from the mpp-solar test suite.
const jkInfoRecord1Hex = "55aaeb9003f14a4b2d42324132345300000000000000332e300000000000332e322e330000000876450004000000506f7765722057616c6c203100000000313233340000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000c2"

const jkInfoRecord2Hex = "55aaeb9003b54a4b2d42443641323053313050000000342e300000000000342e312e37000000541d1600040000004e6f7468696e67204a4b31000000000031323334000000000000000000000000323030373038000032303036323834303735000000000000496e707574205573657264617461000031323334353600000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000c4"

func mustDecodeHex(t *testing.T, s string) []byte {
	t.Helper()

	b, err := hex.DecodeString(s)

	if err != nil {
		t.Fatal(err)
	}

	return b
}

// decodeLayout returns the values of the record by name.
func decodeLayout(layout io.Layout, frame []byte) map[string]interface{} {
	return metrics.Values(layout.Decode(frame))
}

func assertFloat32(t *testing.T, data map[string]interface{}, key string, want float64) {
	t.Helper()

	got, ok := data[key].(float32)

	if !ok {
		t.Fatalf("%s: got %T, want float32", key, data[key])
	}

	if math.Abs(float64(got)-want) > 0.0005 {
		t.Errorf("%s: got %v, want %v", key, got, want)
	}
}

func TestJkBmsBtBuildCommand(t *testing.T) {

	tests := []struct {
		name    string
		command byte
		want    []byte
	}{
		{"info", jkCommandInfo, []byte{0xaa, 0x55, 0x90, 0xeb, 0x97, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x11}},
		{"cell data", jkCommandCellData, []byte{0xaa, 0x55, 0x90, 0xeb, 0x96, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x10}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := jkBmsBtBuildCommand(tt.command); !bytes.Equal(got, tt.want) {
				t.Errorf("got % x, want % x", got, tt.want)
			}
		})
	}
}

func TestJkFrameAssembler(t *testing.T) {

	record := mustDecodeHex(t, jk02_24sRecordHex)

	if len(record) != jkFrameSize {
		t.Fatalf("fixture length: got %d, want %d", len(record), jkFrameSize)
	}

	notify := func(a *jkBmsBtFrameAssembler, data []byte) [][]byte {
		var frames [][]byte

		for len(data) > 0 {
			n := min(20, len(data))
			frames = append(frames, a.push(data[:n])...)
			data = data[n:]
		}

		return frames
	}

	t.Run("record split over notifications", func(t *testing.T) {
		frames := notify(&jkBmsBtFrameAssembler{}, record)

		if len(frames) != 1 || !bytes.Equal(frames[0], record) {
			t.Errorf("got %d frames, want the record", len(frames))
		}
	})

	t.Run("garbage before record and two records in a row", func(t *testing.T) {
		stream := append([]byte{0x01, 0x55, 0xaa, 0x02}, record...)
		stream = append(stream, record...)

		frames := notify(&jkBmsBtFrameAssembler{}, stream)

		if len(frames) != 2 {
			t.Errorf("got %d frames, want 2", len(frames))
		}
	})

	t.Run("start of record marker split between notifications", func(t *testing.T) {
		a := &jkBmsBtFrameAssembler{}

		frames := a.push(record[:2])
		frames = append(frames, a.push(record[2:])...)

		if len(frames) != 1 {
			t.Errorf("got %d frames, want 1", len(frames))
		}
	})

	t.Run("bad checksum is dropped", func(t *testing.T) {
		corrupt := bytes.Clone(record)
		corrupt[jkFrameSize-1]++

		frames := notify(&jkBmsBtFrameAssembler{}, corrupt)

		if len(frames) != 0 {
			t.Errorf("got %d frames, want 0", len(frames))
		}
	})

	t.Run("bad record is skipped and next record is found", func(t *testing.T) {
		corrupt := bytes.Clone(record)
		corrupt[jkFrameSize-1]++

		frames := notify(&jkBmsBtFrameAssembler{}, append(corrupt, record...))

		if len(frames) != 1 || !bytes.Equal(frames[0], record) {
			t.Errorf("got %d frames, want the valid record", len(frames))
		}
	})

	// Same data as the 300 byte record with padding, the checksum is the last byte.
	long := append(bytes.Clone(record[:jkFrameSize-1]), make([]byte, jkLongFrameSize-jkFrameSize)...)
	long = append(long, jkBmsBtChecksum(long))

	t.Run("320 byte record", func(t *testing.T) {
		frames := notify(&jkBmsBtFrameAssembler{}, long)

		if len(frames) != 1 || !bytes.Equal(frames[0], long) {
			t.Fatalf("got %d frames, want the 320 byte record", len(frames))
		}

		got := decodeLayout(jk02_24sLayout, frames[0])
		want := decodeLayout(jk02_24sLayout, record)

		if !reflect.DeepEqual(got, want) {
			t.Errorf("decoded %v, want %v", got, want)
		}
	})

	t.Run("300 and 320 byte records in a row", func(t *testing.T) {
		stream := append(bytes.Clone(long), record...)
		stream = append(stream, long...)

		frames := notify(&jkBmsBtFrameAssembler{}, stream)

		if len(frames) != 3 {
			t.Errorf("got %d frames, want 3", len(frames))
		}
	})

	t.Run("320 byte record with bad checksum is dropped", func(t *testing.T) {
		corrupt := bytes.Clone(long)
		corrupt[jkLongFrameSize-1]++

		frames := notify(&jkBmsBtFrameAssembler{}, append(corrupt, record...))

		if len(frames) != 1 || !bytes.Equal(frames[0], record) {
			t.Errorf("got %d frames, want the valid record", len(frames))
		}
	})

	t.Run("incomplete record", func(t *testing.T) {
		frames := notify(&jkBmsBtFrameAssembler{}, record[:jkFrameSize-1])

		if len(frames) != 0 {
			t.Errorf("got %d frames, want 0", len(frames))
		}
	})
}

func TestJk02_24SDecode(t *testing.T) {

	frames := (&jkBmsBtFrameAssembler{}).push(mustDecodeHex(t, jk02_24sRecordHex))

	if len(frames) != 1 {
		t.Fatalf("got %d frames, want 1", len(frames))
	}

	data := decodeLayout(jk02_24sLayout, frames[0])

	want := map[string]float64{
		`cell_voltage{cell="01"}`:    3.374,
		`cell_voltage{cell="03"}`:    3.322,
		`cell_voltage{cell="16"}`:    3.359,
		`cell_resistance{cell="01"}`: 0.155,
		`cell_resistance{cell="16"}`: 0.173,
		"average_cell_voltage":       3.356,
		"delta_cell_voltage":         0.053,
		"battery_voltage":            53.692,
		"battery_power":              0,
		"battery_current":            0,
		"battery_temperature_1":      28.6,
		"battery_temperature_2":      27.8,
		"mos_temperature":            31.6,
		"capacity_remaining":         199.787,
		"nominal_capacity":           200,
		"cycle_capacity":             85.468,
	}

	for key, value := range want {
		assertFloat32(t, data, key, value)
	}

	if got := data["battery_percent"]; got != uint8(99) {
		t.Errorf("battery_percent: got %v, want 99", got)
	}

	if got := data["cycle_count"]; got != uint32(0) {
		t.Errorf("cycle_count: got %v, want 0", got)
	}

	// 16D18H39M52S
	if got := data["uptime"]; got != uint32(16*86400+18*3600+39*60+52) {
		t.Errorf("uptime: got %v", got)
	}

	if _, ok := data[`cell_voltage{cell="17"}`]; ok {
		t.Error("unused cell 17 must not be reported")
	}

	if _, ok := data["balance_current"]; ok {
		t.Error("jk02 record has no balance current")
	}

	// The record counter is the byte after the record type, the balancer current 2 bytes at offset 62.
	if got := data["record_counter"]; got != frames[0][5] {
		t.Errorf("record_counter: got %v, want %v", got, frames[0][5])
	}

	assertFloat32(t, data, "balancer_current", float64(int16(binary.LittleEndian.Uint16(frames[0][62:64])))/1000)
}

func TestJk02_32SDecode(t *testing.T) {

	frames := (&jkBmsBtFrameAssembler{}).push([]byte(jk02_32sRecord))

	if len(frames) != 1 {
		t.Fatalf("got %d frames, want 1", len(frames))
	}

	data := decodeLayout(jk02_32sLayout, frames[0])

	var sum float64

	cells := 0

	for key, value := range data {
		if strings.HasPrefix(key, "cell_voltage{") {
			sum += float64(value.(float32))
			cells++
		}
	}

	if cells != 8 {
		t.Errorf("got %d cells, want 8", cells)
	}

	assertFloat32(t, data, `cell_voltage{cell="01"}`, 3.126)

	// The pack voltage is measured separately, it must be close to the sum of the cells.
	if pack := float64(data["battery_voltage"].(float32)); math.Abs(pack-sum) > 0.05 {
		t.Errorf("battery_voltage: got %v, cells sum to %v", pack, sum)
	}

	// The balance current is 2 bytes at offset 170, just before the unused byte and the battery percent.
	balance := float64(int16(binary.LittleEndian.Uint16(frames[0][170:172]))) / 1000

	assertFloat32(t, data, "balance_current", balance)

	if percent := frames[0][173]; data["battery_percent"] != percent {
		t.Errorf("battery_percent: got %v, want %v", data["battery_percent"], percent)
	}
}

func TestJkDecodeInfo(t *testing.T) {

	tests := []struct {
		name string
		hex  string
		want map[string]interface{}
	}{
		{"JK-B2A24S", jkInfoRecord1Hex, map[string]interface{}{
			"device_model":       "JK-B2A24S",
			"hardware_version":   "3.0",
			"software_version":   "3.2.3",
			"device_uptime":      uint32(0x457608),
			"power_on_times":     uint32(4),
			"device_name":        "Power Wall 1",
			"manufacturing_date": "",
			"serial_number":      "",
			"user_data":          "",
		}},
		{"JK-BD6A20S10P", jkInfoRecord2Hex, map[string]interface{}{
			"device_model":       "JK-BD6A20S10P",
			"hardware_version":   "4.0",
			"software_version":   "4.1.7",
			"device_uptime":      uint32(0x161d54),
			"power_on_times":     uint32(4),
			"device_name":        "Nothing JK1",
			"manufacturing_date": "200708",
			"serial_number":      "2006284075",
			"user_data":          "Input Userdata",
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			frames := (&jkBmsBtFrameAssembler{}).push(mustDecodeHex(t, tt.hex))

			if len(frames) != 1 || frames[0][jkTypeOffset] != jkRecordInfo {
				t.Fatalf("got %d frames, want one info record", len(frames))
			}

			got := decodeLayout(jkInfoLayout, frames[0])

			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// The passcodes are credentials of the BMS, they must not end up in the output.
func TestJkDecodeInfoOmitsPasscodes(t *testing.T) {

	// Both records contain the passcodes "1234" and "123456".
	for _, hexRecord := range []string{jkInfoRecord1Hex, jkInfoRecord2Hex} {

		info := decodeLayout(jkInfoLayout, mustDecodeHex(t, hexRecord))

		for key, value := range info {

			if s, ok := value.(string); ok && (s == "1234" || s == "123456") {
				t.Errorf("%s holds a passcode", key)
			}

			if strings.Contains(key, "passcode") {
				t.Errorf("unexpected key %s", key)
			}
		}
	}
}

func TestJkBmsBtLayoutFor(t *testing.T) {

	for _, protocol := range []JkBmsBtProto{JkBmsBtProtoJK02_24S, JkBmsBtProtoJK02_32S} {
		if _, err := JkBmsBtLayoutFor(protocol); err != nil {
			t.Errorf("%s: %v", protocol, err)
		}
	}

	// The name is not case sensitive.
	if _, err := JkBmsBtLayoutFor("JK02_32S"); err != nil {
		t.Errorf("JK02_32S: %v", err)
	}

	if _, err := JkBmsBtLayoutFor("unknown"); err == nil {
		t.Error("expected an error for an unknown protocol")
	}

	// The old names are no longer protocols.
	for _, old := range []JkBmsBtProto{"jk02", "jk02_32"} {
		if _, err := JkBmsBtLayoutFor(old); err == nil {
			t.Errorf("%s: expected an error", old)
		}
	}
}

func TestJkBmsBtBinaryHandler(t *testing.T) {

	info := mustDecodeHex(t, jkInfoRecord2Hex)
	cells := mustDecodeHex(t, jk02_24sRecordHex)

	// The BMS sends notifications of at most 20 bytes.
	feed := func(p *JkBmsBtBinaryHandler, data []byte) []byte {
		var types []byte

		for len(data) > 0 {
			n := min(20, len(data))
			types = append(types, p.Push(data[:n])...)
			data = data[n:]
		}

		return types
	}

	t.Run("commands", func(t *testing.T) {
		p := NewJkBmsBtBinaryHandler(jk02_24sLayout)

		if !bytes.Equal(p.InfoCommand(), jkBmsBtBuildCommand(jkCommandInfo)) {
			t.Error("unexpected info command")
		}

		if !bytes.Equal(p.CellDataCommand(), jkBmsBtBuildCommand(jkCommandCellData)) {
			t.Error("unexpected cell data command")
		}
	})

	t.Run("nothing is available before a record is complete", func(t *testing.T) {
		p := NewJkBmsBtBinaryHandler(jk02_24sLayout)

		feed(p, cells[:jkFrameSize-1])

		if _, ok := p.GetCellData(); ok {
			t.Error("got cell data from an incomplete record")
		}

		if _, ok := p.GetInfo(); ok {
			t.Error("got device info that was never received")
		}
	})

	t.Run("discard drops the records received so far", func(t *testing.T) {
		p := NewJkBmsBtBinaryHandler(jk02_24sLayout)

		feed(p, cells)
		feed(p, info[:100])

		p.Discard()

		if _, ok := p.GetCellData(); ok {
			t.Error("got cell data that was discarded")
		}

		// The rest of the discarded partial record must not turn into a record.
		feed(p, info[100:])

		if _, ok := p.GetInfo(); ok {
			t.Error("got a device info record that was only partly received before the discard")
		}

		// New records are received as usual.
		feed(p, cells)

		if _, ok := p.GetCellData(); !ok {
			t.Error("no cell data received after the discard")
		}
	})

	t.Run("push reports the type of the completed records", func(t *testing.T) {
		p := NewJkBmsBtBinaryHandler(jk02_24sLayout)

		types := feed(p, append(bytes.Clone(info), cells...))

		if !bytes.Equal(types, []byte{jkRecordInfo, jkRecordCellData}) {
			t.Errorf("got record types % x", types)
		}
	})

	t.Run("records are decoded by type", func(t *testing.T) {
		p := NewJkBmsBtBinaryHandler(jk02_24sLayout)

		feed(p, append(bytes.Clone(info), cells...))

		gotInfo, ok := p.GetInfo()

		if !ok || metrics.Values(gotInfo)["device_model"] != "JK-BD6A20S10P" {
			t.Errorf("got device info %v, %v", gotInfo, ok)
		}

		gotCells, ok := p.GetCellData()

		if !ok {
			t.Fatal("no cell data")
		}

		assertFloat32(t, metrics.Values(gotCells), "battery_voltage", 53.692)
	})

	t.Run("a record is taken once", func(t *testing.T) {
		p := NewJkBmsBtBinaryHandler(jk02_24sLayout)

		feed(p, cells)

		if _, ok := p.GetCellData(); !ok {
			t.Fatal("no cell data")
		}

		if _, ok := p.GetCellData(); ok {
			t.Error("the same record was taken twice")
		}
	})

	t.Run("taking a record drops the older ones", func(t *testing.T) {
		p := NewJkBmsBtBinaryHandler(jk02_24sLayout)

		// An older cell data record, then the info, then a newer cell data record.
		feed(p, cells)
		feed(p, info)
		feed(p, cells)

		if _, ok := p.GetInfo(); !ok {
			t.Fatal("no device info")
		}

		// The cell data record before the info is gone, the one after it is still there.
		if _, ok := p.GetCellData(); !ok {
			t.Fatal("the newer cell data record was dropped")
		}

		if _, ok := p.GetCellData(); ok {
			t.Error("the older cell data record was kept")
		}
	})

	t.Run("uses the layout it was created with", func(t *testing.T) {
		p := NewJkBmsBtBinaryHandler(jk02_32sLayout)

		feed(p, []byte(jk02_32sRecord))

		cells, ok := p.GetCellData()

		if !ok {
			t.Fatal("no cell data")
		}

		data := metrics.Values(cells)

		assertFloat32(t, data, `cell_voltage{cell="01"}`, 3.126)

		if _, ok := data["balance_current"]; !ok {
			t.Error("jk02_32 record has a balance current")
		}
	})
}

// Every metric of a layout is described, has a name that is only used once and a value of the kind
// that its type says.
func TestJkBmsBtMetricsAreDescribed(t *testing.T) {

	tests := []struct {
		name   string
		layout io.Layout
		frame  []byte
	}{
		{"jk02_24s", jk02_24sLayout, mustDecodeHex(t, jk02_24sRecordHex)},
		{"jk02_32s", jk02_32sLayout, []byte(jk02_32sRecord)},
		{"info", jkInfoLayout, mustDecodeHex(t, jkInfoRecord1Hex)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			names := map[string]bool{}

			for _, s := range tt.layout {

				def := s.Metric

				if def.Name == "" || def.Description == "" || def.Type == 0 || def.Format == "" {
					t.Errorf("the metric at offset %d is not fully described: %+v", s.Offset, def)
				}

				// Metrics with the same name, like the cells, differ by their labels.
				if names[def.Key()] {
					t.Errorf("the metric %s is used twice", def.Key())
				}

				names[def.Key()] = true
			}

			for _, m := range tt.layout.Decode(tt.frame) {

				var ok bool

				switch m.Type {
				case metrics.Counter, metrics.Gauge:
					switch m.Value.(type) {
					case float32, uint8, uint16, uint32, int16, int32:
						ok = true
					}
				case metrics.Bool:
					_, ok = m.Value.(bool)
				case metrics.String:
					_, ok = m.Value.(string)
				}

				if !ok {
					t.Errorf("%s is a %s but its value is a %T", m.Name, m.Type, m.Value)
				}
			}
		})
	}
}

// The format of a metric has the unit, so a value is written like "53.692 V".
func TestJkBmsBtMetricText(t *testing.T) {

	text := map[string]string{}

	for _, m := range jk02_24sLayout.Decode(mustDecodeHex(t, jk02_24sRecordHex)) {
		text[m.Key()] = m.String()
	}

	want := map[string]string{
		`cell_voltage{cell="01"}`:    "3.374 V",
		`cell_resistance{cell="01"}`: "0.155 Ω",
		"battery_voltage":            "53.692 V",
		"battery_power":              "0.0 W",
		"battery_current":            "0.000 A",
		"battery_percent":            "99 %",
		"battery_health":             "100 %",
		"mos_temperature":            "31.6 °C",
		"capacity_remaining":         "199.787 Ah",
		"cycle_capacity":             "85.468 Ah",
		"cycle_count":                "0",
		"uptime":                     "1449592 s",
		"charging_enabled":           "true",
		"errors":                     "",
		"balancing_action":           "0",
		"average_cell_voltage":       "3.356 V",
	}

	for name, value := range want {
		if got, ok := text[name]; !ok || got != value {
			t.Errorf("%s: got %q, want %q", name, got, value)
		}
	}
}

func TestJkBmsBtStatusDecode(t *testing.T) {

	// The offsets of the fields, which are 32 bytes further in the record with 32 cells.
	type offsets struct {
		voltage, current, uptime       int
		mos, temp1, temp2              int
		errors, errorsSize             int
		balancing, health, charging    int
		discharging, heating, precharg int
	}

	tests := []struct {
		name       string
		layout     io.Layout
		at         offsets
		errorsMask uint32
		wantErrors string
	}{
		{
			name:   "jk02_24s",
			layout: jk02_24sLayout,
			at: offsets{
				voltage: 118, current: 126, uptime: 162,
				mos: 134, temp1: 130, temp2: 132,
				errors: 136, errorsSize: 2,
				balancing: 140, health: 158, precharg: 159, charging: 166, discharging: 167, heating: 183,
			},
			// Bit 3 is the current sensor anomaly, which is not reported.
			errorsMask: 1<<1 | 1<<3 | 1<<12,
			wantErrors: "MOSFET overtemperature, Battery pack undervoltage",
		},
		{
			name:   "jk02_32s",
			layout: jk02_32sLayout,
			at: offsets{
				voltage: 150, current: 158, uptime: 194,
				mos: 144, temp1: 162, temp2: 164,
				errors: 166, errorsSize: 4,
				balancing: 172, health: 190, precharg: 191, charging: 198, discharging: 199, heating: 215,
			},
			errorsMask: 1<<0 | 1<<28,
			wantErrors: "Wire resistance, GPS remote lock",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			at := tt.at
			frame := make([]byte, jkFrameSize)

			// 50 V, discharging with 2 A.
			discharge := int32(-2000)

			binary.LittleEndian.PutUint32(frame[at.voltage:], 50000)
			binary.LittleEndian.PutUint32(frame[at.current:], uint32(discharge))
			binary.LittleEndian.PutUint32(frame[at.uptime:], 3600)

			// The first probe is not connected.
			notConnected := int16(-2000)

			binary.LittleEndian.PutUint16(frame[at.temp1:], uint16(notConnected))
			binary.LittleEndian.PutUint16(frame[at.temp2:], 253)
			binary.LittleEndian.PutUint16(frame[at.mos:], 300)

			for i := 0; i < at.errorsSize; i++ {
				frame[at.errors+i] = byte(tt.errorsMask >> (8 * i))
			}

			frame[at.balancing] = 2
			frame[at.health] = 97
			frame[at.charging] = 1
			frame[at.heating] = 1

			data := decodeLayout(tt.layout, frame)

			assertFloat32(t, data, "battery_power", -100)
			assertFloat32(t, data, "battery_temperature_2", 25.3)
			assertFloat32(t, data, "mos_temperature", 30)

			if _, ok := data["battery_temperature_1"]; ok {
				t.Error("a probe that is not connected must not be reported")
			}

			want := map[string]interface{}{
				"errors":              tt.wantErrors,
				"errors_bitmask":      tt.errorsMask,
				"balancing_action":    uint8(2),
				"battery_health":      uint8(97),
				"precharging_enabled": false,
				"charging_enabled":    true,
				"discharging_enabled": false,
				"heating":             true,
				"uptime":              uint32(3600),
			}

			for key, value := range want {
				if got := data[key]; got != value {
					t.Errorf("%s: got %v (%T), want %v (%T)", key, got, got, value, value)
				}
			}
		})
	}

	t.Run("no errors", func(t *testing.T) {

		data := decodeLayout(jk02_24sLayout, make([]byte, jkFrameSize))

		if got, ok := data["errors"]; !ok || got != "" {
			t.Errorf("errors: got %q, %v, want an empty text", got, ok)
		}
	})
}
