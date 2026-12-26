package sef

import (
	"encoding/binary"
	"math"
	"slices"
	"time"
	"unicode/utf8"
	"uuid"
)

// Match exact types only: defined types may have custom SEF methods.
func appendScalar(dst []byte, v any) ([]byte, bool, error) {
	switch x := v.(type) {
	case time.Time:
		dst = appendTimestamp(append(slices.Grow(dst, 13), typeTimestamp), x)
	case time.Duration:
		dst = binary.LittleEndian.AppendUint64(append(slices.Grow(dst, 9), typeDuration), uint64(x))
	case uuid.UUID:
		dst = append(append(slices.Grow(dst, 17), typeUUID), x[:]...)
	case bool:
		dst = appendBool(append(slices.Grow(dst, 2), typeBool), x)
	case uint8:
		dst = append(dst, typeUint8, x)
	case uint16:
		dst = binary.LittleEndian.AppendUint16(append(slices.Grow(dst, 3), typeUint16), x)
	case uint32:
		dst = binary.LittleEndian.AppendUint32(append(slices.Grow(dst, 5), typeUint32), x)
	case uint64:
		dst = binary.LittleEndian.AppendUint64(append(slices.Grow(dst, 9), typeUint64), x)
	case uint:
		dst = binary.LittleEndian.AppendUint64(append(slices.Grow(dst, 9), typeUint64), uint64(x))
	case int8:
		dst = append(dst, typeInt8, byte(x))
	case int16:
		dst = binary.LittleEndian.AppendUint16(append(slices.Grow(dst, 3), typeInt16), uint16(x))
	case int32:
		dst = binary.LittleEndian.AppendUint32(append(slices.Grow(dst, 5), typeInt32), uint32(x))
	case int64:
		dst = binary.LittleEndian.AppendUint64(append(slices.Grow(dst, 9), typeInt64), uint64(x))
	case int:
		dst = binary.LittleEndian.AppendUint64(append(slices.Grow(dst, 9), typeInt64), uint64(x))
	case float32:
		dst = binary.LittleEndian.AppendUint32(append(slices.Grow(dst, 5), typeFloat32), canonicalFloat32(x))
	case float64:
		dst = binary.LittleEndian.AppendUint64(append(slices.Grow(dst, 9), typeFloat64), canonicalFloat64(x))
	case []byte:
		dst = appendBytes(append(slices.Grow(dst, len(x)+6), typeBytes), x)
	case string:
		if !utf8.ValidString(x) {
			return dst, true, encodeErrorf("sef: string is not well-formed UTF-8")
		}
		dst = appendBytes(append(slices.Grow(dst, len(x)+6), typeString), x)
	default:
		return dst, false, nil
	}

	return dst, true, nil
}

func appendTimestamp(dst []byte, value time.Time) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, uint64(value.Unix()))
	return binary.LittleEndian.AppendUint32(dst, uint32(value.Nanosecond()))
}

func appendBool(dst []byte, value bool) []byte {
	if value {
		return append(dst, 1)
	}
	return append(dst, 0)
}

func appendBytes[T string | []byte](dst []byte, value T) []byte {
	return append(appendVLQ(dst, uint64(len(value))), value...)
}

func (o UnmarshalOptions) unmarshalScalar(data []byte, v any) (bool, error) {
	d := decodeState{data: data}
	switch target := v.(type) {
	case *time.Time:
		return true, decodeScalar(&d, target, typeTimestamp, d.decodeTimestamp)
	case *time.Duration:
		return true, decodeScalar(&d, target, typeDuration, d.decodeDuration)
	case *uuid.UUID:
		return true, decodeScalar(&d, target, typeUUID, d.decodeUUID)
	case *bool:
		return true, decodeScalar(&d, target, typeBool, d.decodeBool)
	case *uint8:
		return true, decodeScalar(&d, target, typeUint8, d.readByte)
	case *uint16:
		return true, decodeScalar(&d, target, typeUint16, d.decodeUint16)
	case *uint32:
		return true, decodeScalar(&d, target, typeUint32, d.decodeUint32)
	case *uint64:
		return true, decodeScalar(&d, target, typeUint64, d.decodeUint64)
	case *uint:
		return true, decodeScalar(&d, target, typeUint64, d.decodeUint)
	case *int8:
		return true, decodeScalar(&d, target, typeInt8, d.decodeInt8)
	case *int16:
		return true, decodeScalar(&d, target, typeInt16, d.decodeInt16)
	case *int32:
		return true, decodeScalar(&d, target, typeInt32, d.decodeInt32)
	case *int64:
		return true, decodeScalar(&d, target, typeInt64, d.decodeInt64)
	case *int:
		return true, decodeScalar(&d, target, typeInt64, d.decodeInt)
	case *float32:
		return true, decodeScalar(&d, target, typeFloat32, d.decodeFloat32)
	case *float64:
		return true, decodeScalar(&d, target, typeFloat64, d.decodeFloat64)
	case *string:
		d.options = o.resolved()
		return true, decodeScalar(&d, target, typeString, d.decodeString)
	case *[]byte:
		d.options = o.resolved()
		return true, decodeScalar(&d, target, typeBytes, d.decodeBytes)
	default:
		return false, nil
	}
}

// Bind the reader to d at the call site so the state stays on the stack.
func decodeScalar[T any](d *decodeState, dst *T, tag byte, read func() (T, error)) error {
	if dst == nil {
		return errDecodeTarget
	}
	if len(d.data) == 0 {
		return d.errorf("empty input")
	}
	if d.data[0] != tag {
		var zero T
		return d.errorf("wire type does not match target %T (expected type bytes %02X)", zero, tag)
	}

	d.offset = 1
	value, err := read()
	if err != nil {
		return err
	}
	if err := d.finishValue(); err != nil {
		return err
	}

	*dst = value
	return nil
}

func (d *decodeState) decodeTimestamp() (time.Time, error) {
	if err := d.need(12); err != nil {
		return time.Time{}, err
	}

	sec := int64(binary.LittleEndian.Uint64(d.data[d.offset:]))
	ns := binary.LittleEndian.Uint32(d.data[d.offset+8:])
	if err := d.checkNanoseconds(ns); err != nil {
		return time.Time{}, err
	}

	d.offset += 12
	return time.Unix(sec, int64(ns)).UTC(), nil
}

func (d *decodeState) decodeDuration() (time.Duration, error) {
	value, err := d.decodeUint64()
	return time.Duration(value), err
}

func (d *decodeState) decodeUUID() (uuid.UUID, error) {
	if err := d.need(16); err != nil {
		return uuid.UUID{}, err
	}

	result := uuid.UUID(d.data[d.offset:])
	d.offset += 16
	return result, nil
}

func (d *decodeState) decodeBool() (bool, error) {
	b, err := d.readByte()
	if err != nil {
		return false, err
	}
	if b > 1 {
		return false, d.errorf("invalid bool payload 0x%02X", b)
	}
	return b == 1, nil
}

func (d *decodeState) decodeUint16() (uint16, error) {
	if err := d.need(2); err != nil {
		return 0, err
	}

	result := binary.LittleEndian.Uint16(d.data[d.offset:])
	d.offset += 2
	return result, nil
}

func (d *decodeState) decodeUint32() (uint32, error) {
	if err := d.need(4); err != nil {
		return 0, err
	}

	result := binary.LittleEndian.Uint32(d.data[d.offset:])
	d.offset += 4
	return result, nil
}

func (d *decodeState) decodeUint64() (uint64, error) {
	if err := d.need(8); err != nil {
		return 0, err
	}

	result := binary.LittleEndian.Uint64(d.data[d.offset:])
	d.offset += 8
	return result, nil
}

func (d *decodeState) decodeUint() (uint, error) {
	if err := d.need(8); err != nil {
		return 0, err
	}

	value := binary.LittleEndian.Uint64(d.data[d.offset:])
	if uint64(uint(value)) != value {
		return 0, d.errorf("uint64 value %d overflows uint", value)
	}

	d.offset += 8
	return uint(value), nil
}

func (d *decodeState) decodeInt8() (int8, error) {
	value, err := d.readByte()
	return int8(value), err
}

func (d *decodeState) decodeInt16() (int16, error) {
	value, err := d.decodeUint16()
	return int16(value), err
}

func (d *decodeState) decodeInt32() (int32, error) {
	value, err := d.decodeUint32()
	return int32(value), err
}

func (d *decodeState) decodeInt64() (int64, error) {
	value, err := d.decodeUint64()
	return int64(value), err
}

func (d *decodeState) decodeInt() (int, error) {
	if err := d.need(8); err != nil {
		return 0, err
	}

	value := int64(binary.LittleEndian.Uint64(d.data[d.offset:]))
	if int64(int(value)) != value {
		return 0, d.errorf("int64 value %d overflows int", value)
	}

	d.offset += 8
	return int(value), nil
}

func (d *decodeState) decodeFloat32() (float32, error) {
	if err := d.need(4); err != nil {
		return 0, err
	}

	bits := binary.LittleEndian.Uint32(d.data[d.offset:])
	if err := d.checkFloat32(bits); err != nil {
		return 0, err
	}

	d.offset += 4
	return math.Float32frombits(bits), nil
}

func (d *decodeState) decodeFloat64() (float64, error) {
	if err := d.need(8); err != nil {
		return 0, err
	}

	bits := binary.LittleEndian.Uint64(d.data[d.offset:])
	if err := d.checkFloat64(bits); err != nil {
		return 0, err
	}

	d.offset += 8
	return math.Float64frombits(bits), nil
}

func (d *decodeState) decodeString() (string, error) {
	s, err := d.readString()
	if err != nil {
		return "", err
	}
	return string(s), nil
}

func (d *decodeState) decodeBytes() ([]byte, error) {
	b, err := d.readBytes()
	if err != nil {
		return nil, err
	}
	return d.materializeBytes(b), nil
}
