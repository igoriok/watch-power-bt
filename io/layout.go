// Package io describes the layout of binary records as a list of segments and decodes records with it.
package io

import (
	"encoding/binary"
	"strings"

	"watch-power-bt/metrics"
)

// Segment is a field of a record: the Size bytes at Offset, read by Reader and reported as the metric
// that Metric describes.
type Segment struct {
	Offset int
	Size   int
	Reader SegmentReader
	Metric metrics.Def
}

// NewSegment returns the segment of the given field.
func NewSegment(offset, size int, reader SegmentReader, def metrics.Def) Segment {
	return Segment{Offset: offset, Size: size, Reader: reader, Metric: def}
}

// Layout describes the fields of a record as a list of segments.
type Layout []Segment

// Decode returns the metric of every segment of the record, in the order of the layout. A segment
// whose reader reports that there is no value is left out.
func (l Layout) Decode(frame []byte) []metrics.Metric {

	decoded := make([]metrics.Metric, 0, len(l))

	for _, s := range l {

		value, ok := s.Reader(frame, frame[s.Offset:s.Offset+s.Size])

		if ok {
			decoded = append(decoded, metrics.Metric{Def: s.Metric, Value: value})
		}
	}

	return decoded
}

// SegmentReader reads the value of a segment from its bytes. raw is the segment, frame is the whole
// record for readers that depend on other fields. ok is false when the segment has no value.
type SegmentReader func(frame, raw []byte) (value any, ok bool)

// value makes a SegmentReader of a function that always has a value and only needs the segment.
func value(read func(raw []byte) any) SegmentReader {

	return func(_, raw []byte) (any, bool) {
		return read(raw), true
	}
}

// The readers of the numbers, which are little-endian.
var (
	UInt8  = value(func(raw []byte) any { return raw[0] })
	UInt16 = value(func(raw []byte) any { return binary.LittleEndian.Uint16(raw) })
	UInt32 = value(func(raw []byte) any { return binary.LittleEndian.Uint32(raw) })

	// Bool is true when the byte is not zero.
	Bool = value(func(raw []byte) any { return raw[0] != 0 })

	// String is ASCII text that ends at the first 0x00, what follows it is padding or leftovers and is ignored.
	// Bytes that are not valid UTF-8 are dropped, so the value is safe as a label or a payload.
	String = value(func(raw []byte) any {

		text, _, _ := strings.Cut(string(raw), "\x00")

		return strings.ToValidUTF8(text, "")
	})
)

// The readers of the numbers of Modbus registers, which are big-endian.
var (
	UInt16BE = value(func(raw []byte) any { return binary.BigEndian.Uint16(raw) })
	Int16BE  = value(func(raw []byte) any { return int16(binary.BigEndian.Uint16(raw)) })
)

// UInt16BEDiv converts a big-endian uint16 to a float32 and divides it by divisor.
func UInt16BEDiv(divisor float32) SegmentReader {
	return value(func(raw []byte) any {
		return float32(binary.BigEndian.Uint16(raw)) / divisor
	})
}

// Int16BEDiv converts a big-endian int16 to a float32 and divides it by divisor.
func Int16BEDiv(divisor float32) SegmentReader {
	return value(func(raw []byte) any {
		return float32(int16(binary.BigEndian.Uint16(raw))) / divisor
	})
}

// Int16Div converts an int16 to a float32 and divides it by divisor.
func Int16Div(divisor float32) SegmentReader {
	return value(func(raw []byte) any {
		return float32(int16(binary.LittleEndian.Uint16(raw))) / divisor
	})
}

// UInt16Div converts a uint16 to a float32 and divides it by divisor.
func UInt16Div(divisor float32) SegmentReader {
	return value(func(raw []byte) any {
		return float32(binary.LittleEndian.Uint16(raw)) / divisor
	})
}

// UInt32Div converts a uint32 to a float32 and divides it by divisor.
func UInt32Div(divisor float32) SegmentReader {
	return value(func(raw []byte) any {
		return float32(binary.LittleEndian.Uint32(raw)) / divisor
	})
}

// Int32Div converts an int32 to a float32 and divides it by divisor.
func Int32Div(divisor float32) SegmentReader {
	return value(func(raw []byte) any {
		return float32(int32(binary.LittleEndian.Uint32(raw))) / divisor
	})
}
