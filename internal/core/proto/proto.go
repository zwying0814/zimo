package proto

import (
	"encoding/binary"
	"fmt"
	"math"
	"unicode/utf8"
)

type Kind uint8

const (
	Varint Kind = iota
	Fixed64
	Bytes
	Fixed32
)

type Value struct {
	Kind Kind
	U64  uint64
	U32  uint32
	Data []byte
}

func (v Value) AsU64() (uint64, error) {
	if v.Kind != Varint {
		return 0, fmt.Errorf("proto: expected varint, got kind %d", v.Kind)
	}
	return v.U64, nil
}

func (v Value) AsBool() (bool, error) {
	value, err := v.AsU64()
	return value != 0, err
}

func (v Value) AsF32() (float32, error) {
	if v.Kind != Fixed32 {
		return 0, fmt.Errorf("proto: expected fixed32 float, got kind %d", v.Kind)
	}
	return math.Float32frombits(v.U32), nil
}

func (v Value) AsF64() (float64, error) {
	switch v.Kind {
	case Fixed64:
		return math.Float64frombits(v.U64), nil
	case Fixed32:
		return float64(math.Float32frombits(v.U32)), nil
	default:
		return 0, fmt.Errorf("proto: expected float, got kind %d", v.Kind)
	}
}

func (v Value) AsBytes() ([]byte, error) {
	if v.Kind != Bytes {
		return nil, fmt.Errorf("proto: expected bytes, got kind %d", v.Kind)
	}
	return v.Data, nil
}

func (v Value) AsString() (string, error) {
	data, err := v.AsBytes()
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("proto: string field is not valid UTF-8")
	}
	return string(data), nil
}

type Reader struct {
	data []byte
	pos  int
}

func NewReader(data []byte) *Reader {
	return &Reader{data: data}
}

func (r *Reader) Done() bool {
	return r.pos >= len(r.data)
}

func (r *Reader) varint() (uint64, error) {
	var value uint64
	for shift := uint(0); shift < 70; shift += 7 {
		if r.pos >= len(r.data) {
			return 0, fmt.Errorf("proto: truncated varint")
		}
		b := r.data[r.pos]
		r.pos++
		value |= uint64(b&0x7f) << shift
		if b&0x80 == 0 {
			return value, nil
		}
	}
	return 0, fmt.Errorf("proto: varint longer than 10 bytes")
}

func (r *Reader) take(n int) ([]byte, error) {
	if n < 0 || r.pos > len(r.data)-n {
		return nil, fmt.Errorf("proto: truncated field at byte %d", r.pos)
	}
	out := r.data[r.pos : r.pos+n]
	r.pos += n
	return out, nil
}

func (r *Reader) Next() (uint32, Value, bool, error) {
	if r.Done() {
		return 0, Value{}, false, nil
	}
	key, err := r.varint()
	if err != nil {
		return 0, Value{}, false, err
	}
	field64 := key >> 3
	if field64 > math.MaxUint32 {
		return 0, Value{}, false, fmt.Errorf("proto: field number out of range")
	}
	field := uint32(field64)
	if field == 0 {
		return 0, Value{}, false, fmt.Errorf("proto: field number 0")
	}
	switch key & 7 {
	case 0:
		value, err := r.varint()
		if err != nil {
			return 0, Value{}, false, err
		}
		return field, Value{Kind: Varint, U64: value}, true, nil
	case 1:
		data, err := r.take(8)
		if err != nil {
			return 0, Value{}, false, err
		}
		return field, Value{Kind: Fixed64, U64: binary.LittleEndian.Uint64(data)}, true, nil
	case 2:
		size, err := r.varint()
		if err != nil {
			return 0, Value{}, false, err
		}
		if size > uint64(len(r.data)-r.pos) {
			return 0, Value{}, false, fmt.Errorf("proto: length-delimited field exceeds input")
		}
		data, err := r.take(int(size))
		if err != nil {
			return 0, Value{}, false, err
		}
		return field, Value{Kind: Bytes, Data: data}, true, nil
	case 5:
		data, err := r.take(4)
		if err != nil {
			return 0, Value{}, false, err
		}
		return field, Value{Kind: Fixed32, U32: binary.LittleEndian.Uint32(data)}, true, nil
	default:
		return 0, Value{}, false, fmt.Errorf("proto: unsupported wire type %d", key&7)
	}
}

func ForEach(data []byte, visit func(field uint32, value Value) error) error {
	reader := NewReader(data)
	for {
		field, value, ok, err := reader.Next()
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		if err := visit(field, value); err != nil {
			return err
		}
	}
}
