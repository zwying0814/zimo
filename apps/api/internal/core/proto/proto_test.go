package proto

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestReader(t *testing.T) {
	data := []byte{0x08, 0x96, 0x01, 0x15}
	fixed := make([]byte, 4)
	binary.LittleEndian.PutUint32(fixed, math.Float32bits(1.5))
	data = append(data, fixed...)
	data = append(data, 0x1a, 0x02, 'o', 'k')

	var fields []uint32
	var values []Value
	if err := ForEach(data, func(field uint32, value Value) error {
		fields = append(fields, field)
		values = append(values, value)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 3 || fields[0] != 1 || fields[1] != 2 || fields[2] != 3 {
		t.Fatalf("fields = %v", fields)
	}
	value, _ := values[0].AsU64()
	if value != 150 {
		t.Fatalf("varint = %d", value)
	}
	f32, err := values[1].AsF32()
	if err != nil || f32 != 1.5 {
		t.Fatalf("fixed32 = %v, %v", f32, err)
	}
	text, err := values[2].AsString()
	if err != nil || text != "ok" {
		t.Fatalf("bytes = %q, %v", text, err)
	}
}

func TestReaderRejectsTruncatedFields(t *testing.T) {
	for _, data := range [][]byte{{0x08}, {0x12, 0x05, 'x'}, {0x0b}} {
		if err := ForEach(data, func(uint32, Value) error { return nil }); err == nil {
			t.Fatalf("expected error for %x", data)
		}
	}
}
