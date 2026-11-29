package io

import (
	"testing"

	"watch-power-bt/metrics"
)

func TestLayoutDecode(t *testing.T) {

	voltage := metrics.NewGauge("voltage", "Voltage in V", "%.1f")
	count := metrics.NewCounter("count", "Number of cycles", "%d")
	unused := metrics.NewGauge("unused", "Never has a value", "%d")

	noValue := func(_, _ []byte) (any, bool) { return nil, false }

	layout := Layout{
		NewSegment(0, 2, UInt16Div(10), voltage),
		NewSegment(2, 1, UInt8, count),
		NewSegment(3, 1, noValue, unused),
	}

	metrics := layout.Decode([]byte{0x78, 0x09, 0x07, 0x00})

	if len(metrics) != 2 {
		t.Fatalf("got %d metrics, want 2: %+v", len(metrics), metrics)
	}

	// In the order of the layout, with the description of the segment and without the segment that has no value.
	if metrics[0].Name != voltage.Name || metrics[0].Description != voltage.Description || metrics[0].Value != float32(242.4) {
		t.Errorf("got %+v", metrics[0])
	}

	if metrics[1].Name != count.Name || metrics[1].Description != count.Description || metrics[1].Value != uint8(7) {
		t.Errorf("got %+v", metrics[1])
	}
}

func TestReaders(t *testing.T) {

	tests := []struct {
		name   string
		reader SegmentReader
		raw    []byte
		want   any
	}{
		{"UInt8", UInt8, []byte{7}, uint8(7)},
		{"UInt16", UInt16, []byte{0x34, 0x12}, uint16(0x1234)},
		{"UInt32", UInt32, []byte{0x78, 0x56, 0x34, 0x12}, uint32(0x12345678)},
		{"Bool true", Bool, []byte{2}, true},
		{"Bool false", Bool, []byte{0}, false},
		{"String drops the padding", String, []byte{'J', 'K', 0, 0}, "JK"},
		{"String stops at the first 0x00", String, []byte{'J', 'K', 0, 'x', 'y', 0}, "JK"},
		{"String drops invalid UTF-8", String, []byte{'J', 0xbf, 'K', 0}, "JK"},
		{"Int16Div", Int16Div(10), []byte{0xfb, 0xff}, float32(-0.5)},
		{"UInt16Div", UInt16Div(100), []byte{0x28, 0x14}, float32(51.6)},
		{"UInt32Div", UInt32Div(1000), []byte{0xe8, 0x03, 0, 0}, float32(1)},
		{"Int32Div", Int32Div(1000), []byte{0x30, 0xf8, 0xff, 0xff}, float32(-2)},
		{"UInt16BE", UInt16BE, []byte{0x12, 0x34}, uint16(0x1234)},
		{"Int16BE", Int16BE, []byte{0xff, 0xfb}, int16(-5)},
		{"UInt16BEDiv", UInt16BEDiv(10), []byte{0x09, 0x78}, float32(242.4)},
		{"Int16BEDiv", Int16BEDiv(100), []byte{0xff, 0x9c}, float32(-1)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {

			got, ok := tt.reader(nil, tt.raw)

			if !ok || got != tt.want {
				t.Errorf("got %v (%T), %v, want %v (%T)", got, got, ok, tt.want, tt.want)
			}
		})
	}
}
