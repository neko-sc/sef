package sef

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"unicode/utf8"
)

type decodeState struct {
	data          []byte
	offset        int
	depth         int
	totalElements int
	options       UnmarshalOptions
}

func (d *decodeState) errorf(format string, args ...any) error {
	return &DecodeError{Offset: d.offset, Message: fmt.Sprintf(format, args...)}
}

func (d *decodeState) need(n int) error {
	if len(d.data)-d.offset < n {
		return d.errorf("truncated: need %d more bytes, have %d", n, len(d.data)-d.offset)
	}
	return nil
}

func (d *decodeState) readByte() (byte, error) {
	if d.offset >= len(d.data) {
		return 0, d.errorf("truncated")
	}
	b := d.data[d.offset]
	d.offset++
	return b, nil
}

// validateMessage fully validates data as exactly one value (RFC §3.1).
func (d *decodeState) validateMessage() error {
	if len(d.data) == 0 {
		return d.errorf("empty input")
	}
	if err := d.skipValue(); err != nil {
		return err
	}
	if d.offset != len(d.data) {
		return d.errorf("%d trailing bytes after value", len(d.data)-d.offset)
	}
	return nil
}

func (d *decodeState) enter() error {
	d.depth++
	if d.depth > d.options.MaxDepth {
		return d.errorf("nesting exceeds depth limit %d", d.options.MaxDepth)
	}
	return nil
}

// readLength reads a VLQ and bounds it against a limit (element count or byte
// length, per RFC §10.2).
func (d *decodeState) readLength(limit int, what string) (int, error) {
	n, err := d.readVLQ()
	if err != nil {
		return 0, err
	}
	return d.checkLength(n, limit, what)
}

func (d *decodeState) checkLength(n uint64, limit int, what string) (int, error) {
	if n > uint64(math.MaxInt) {
		return 0, d.errorf("%s %d exceeds platform maximum %d", what, n, math.MaxInt)
	}
	if n > uint64(limit) {
		return 0, d.errorf("%s %d exceeds limit %d", what, n, limit)
	}
	return int(n), nil
}

func (d *decodeState) chargeElements(count int) error {
	if count >= d.options.MaxTotalElements-d.totalElements {
		return d.errorf("total element limit exceeded")
	}
	d.totalElements += count + 1
	return nil
}

// readDescriptor consumes one complete type descriptor (RFC §5) and returns
// its bytes. A full self-describing value starts with exactly one descriptor
// followed by its payload, so this also parses value heads.
func (d *decodeState) readDescriptor() ([]byte, error) {
	start := d.offset
	if err := d.parseDescriptor(0); err != nil {
		return nil, err
	}
	return d.data[start:d.offset], nil
}

func (d *decodeState) parseDescriptor(depth int) error {
	if depth > d.options.MaxDepth {
		return d.errorf("descriptor nesting exceeds depth limit %d", d.options.MaxDepth)
	}
	b, err := d.readByte()
	if err != nil {
		return err
	}
	switch {
	case b == typeBool || b == typeAny || b == typeFloat32 || b == typeFloat64 ||
		b == typeBytes || b == typeString || b == typeMap || b == typeUnion ||
		(b >= typeUint8 && b <= typeUint64) || (b >= typeInt8 && b <= typeInt64):
		return nil
	case b == typeOption:
		if d.offset < len(d.data) && d.data[d.offset] == typeAny {
			return d.errorf("descriptor sequence 03 02: option(any) is invalid (RFC 5.3)")
		}
		return d.parseDescriptor(depth + 1)
	case b == typeArray:
		if d.offset < len(d.data) && d.data[d.offset] == typeUint8 {
			return d.errorf("descriptor sequence 40 10: array(uint8) is invalid, byte sequences are bytes (RFC 5.3)")
		}
		return d.parseDescriptor(depth + 1)
	case b >= typeTimestamp && b <= typeUUID:
		return nil
	case b >= 0xC0 && b <= 0xCF:
		return d.errorf("unknown tag %d", b-0xC0)
	default:
		return d.errorf("reserved type byte 0x%02X", b)
	}
}

// skipValue consumes one complete self-describing value, fully validating it
// (RFC §8a). It is the engine behind Validate, unknown-key skipping, and Raw.
func (d *decodeState) skipValue() error {
	descriptor, err := d.readDescriptor()
	if err != nil {
		return err
	}
	if descriptor[0] == typeAny {
		return d.errorf("0x02 (any) is not a value type byte")
	}
	return d.skipPayload(descriptor)
}

// skipPayload consumes and validates one payload of the type described by
// the descriptor argument. Payloads under a descriptor contain no descriptor
// bytes at any depth (RFC §5.1); descriptor bytes reappear only at `any`
// elements and inside maps, where full values start.
func (d *decodeState) skipPayload(descriptor []byte) error {
	switch b := descriptor[0]; b {
	case typeBool:
		payloadByte, err := d.readByte()
		if err != nil {
			return err
		}
		if payloadByte > 1 {
			return d.errorf("invalid bool payload 0x%02X", payloadByte)
		}
		return nil
	case typeAny:
		return d.skipValue()
	case typeOption:
		if err := d.enter(); err != nil {
			return err
		}
		payloadByte, err := d.readByte()
		if err != nil {
			return err
		}
		switch payloadByte {
		case 0:
			d.depth--
			return nil
		case 1:
			if err := d.skipPayload(descriptor[1:]); err != nil {
				return err
			}
			d.depth--
			return nil
		default:
			return d.errorf("invalid option presence byte 0x%02X", payloadByte)
		}
	case typeUint8, typeInt8:
		return d.skip(1)
	case typeUint16, typeInt16:
		return d.skip(2)
	case typeUint32, typeInt32:
		return d.skip(4)
	case typeUint64, typeInt64, typeDuration:
		return d.skip(8)
	case typeFloat32:
		if err := d.need(4); err != nil {
			return err
		}
		if err := d.checkFloat32(binary.LittleEndian.Uint32(d.data[d.offset:])); err != nil {
			return err
		}
		d.offset += 4
		return nil
	case typeFloat64:
		if err := d.need(8); err != nil {
			return err
		}
		if err := d.checkFloat64(binary.LittleEndian.Uint64(d.data[d.offset:])); err != nil {
			return err
		}
		d.offset += 8
		return nil
	case typeBytes:
		n, err := d.readLength(d.options.MaxByteLength, "byte length")
		if err != nil {
			return err
		}
		return d.skip(n)
	case typeString:
		_, err := d.readString()
		return err
	case typeArray:
		count, err := d.readLength(d.options.MaxElements, "element count")
		if err != nil {
			return err
		}
		if err := d.chargeElements(count); err != nil {
			return err
		}
		if err := d.enter(); err != nil {
			return err
		}
		for range count {
			if err := d.skipPayload(descriptor[1:]); err != nil {
				return err
			}
		}
		d.depth--
		return nil
	case typeMap:
		return d.skipMapPayload()
	case typeUnion:
		return d.skipUnionPayload()
	case typeTimestamp:
		if err := d.need(12); err != nil {
			return err
		}
		if err := d.checkNanoseconds(binary.LittleEndian.Uint32(d.data[d.offset+8:])); err != nil {
			return err
		}
		d.offset += 12
		return nil
	case typeUUID:
		return d.skip(16)
	default:
		return d.errorf("reserved type byte 0x%02X", b)
	}
}

func (d *decodeState) skipUnionPayload() error {
	if _, err := d.readUnionName(); err != nil {
		return err
	}
	if err := d.chargeElements(1); err != nil {
		return err
	}
	if err := d.enter(); err != nil {
		return err
	}
	if err := d.skipValue(); err != nil {
		return err
	}
	d.depth--
	return nil
}

func (d *decodeState) skip(n int) error {
	if err := d.need(n); err != nil {
		return err
	}
	d.offset += n
	return nil
}

// readString consumes a string payload (length VLQ + UTF-8 data), validating
// the encoding, and returns the raw data bytes.
func (d *decodeState) readString() ([]byte, error) {
	n, err := d.readLength(d.options.MaxByteLength, "byte length")
	if err != nil {
		return nil, err
	}
	if err := d.need(n); err != nil {
		return nil, err
	}
	s := d.data[d.offset : d.offset+n]
	if !utf8.Valid(s) {
		return nil, d.errorf("string payload is not well-formed UTF-8")
	}
	d.offset += n
	return s, nil
}

func (d *decodeState) readUnionName() ([]byte, error) {
	n, err := d.readLength(d.options.MaxByteLength, "union name length")
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, d.errorf("union name must not be empty")
	}
	if err := d.need(n); err != nil {
		return nil, err
	}
	name := d.data[d.offset : d.offset+n]
	if !utf8.Valid(name) {
		return nil, d.errorf("union name is not well-formed UTF-8")
	}
	d.offset += n
	return name, nil
}

func (d *decodeState) checkFloat32(bits uint32) error {
	if bits == negZeroBits32 {
		return d.errorf("negative zero float32 is not canonical")
	}
	if bits&exponentMask32 == exponentMask32 && bits&mantissaMask32 != 0 && bits != canonicalNaN32 {
		return d.errorf("non-canonical float32 NaN bit pattern %08X", bits)
	}
	return nil
}

func (d *decodeState) checkFloat64(bits uint64) error {
	if bits == negZeroBits64 {
		return d.errorf("negative zero float64 is not canonical")
	}
	if bits&exponentMask64 == exponentMask64 && bits&mantissaMask64 != 0 && bits != canonicalNaN64 {
		return d.errorf("non-canonical float64 NaN bit pattern %016X", bits)
	}
	return nil
}

func (d *decodeState) checkNanoseconds(ns uint32) error {
	if ns > 999_999_999 {
		return d.errorf("timestamp nanoseconds %d out of range 0–999999999", ns)
	}
	return nil
}

// checkKeyOrder enforces key ordering and uniqueness (RFC §4.9.2) against
// the previous key's complete encoded bytes; nil previous means the first key.
func displayMapKey(key []byte) string {
	switch key[0] {
	case typeUint8:
		return fmt.Sprintf("uint8(%d)", key[1])
	case typeUint16:
		return fmt.Sprintf("uint16(%d)", binary.LittleEndian.Uint16(key[1:]))
	case typeUint32:
		return fmt.Sprintf("uint32(%d)", binary.LittleEndian.Uint32(key[1:]))
	case typeUint64:
		return fmt.Sprintf("uint64(%d)", binary.LittleEndian.Uint64(key[1:]))
	case typeInt8:
		return fmt.Sprintf("int8(%d)", int8(key[1]))
	case typeInt16:
		return fmt.Sprintf("int16(%d)", int16(binary.LittleEndian.Uint16(key[1:])))
	case typeInt32:
		return fmt.Sprintf("int32(%d)", int32(binary.LittleEndian.Uint32(key[1:])))
	case typeInt64:
		return fmt.Sprintf("int64(%d)", int64(binary.LittleEndian.Uint64(key[1:])))
	default:
		return ""
	}
}

func (d *decodeState) checkKeyOrder(previous, key []byte) error {
	if previous == nil {
		return nil
	}
	switch bytes.Compare(previous, key) {
	case 0:
		return d.errorf("duplicate map key")
	case 1:
		return d.errorf("map keys out of canonical order")
	}
	return nil
}

// readMapKey validates and consumes one map key, returning its complete
// encoded bytes and enforcing key-type, ordering, and duplicate rules
// (RFC §4.9.1–4.9.2) against the previous key.
func (d *decodeState) readMapKey(previous []byte) ([]byte, error) {
	if d.offset >= len(d.data) {
		return nil, d.errorf("truncated")
	}
	if b := d.data[d.offset]; !scalarKeyType(b) {
		return nil, d.errorf("type 0x%02X is not a valid map key type", b)
	}
	start := d.offset
	if err := d.skipValue(); err != nil {
		return nil, err
	}
	key := d.data[start:d.offset]
	if err := d.checkKeyOrder(previous, key); err != nil {
		return nil, err
	}
	return key, nil
}

func (d *decodeState) skipMapPayload() error {
	count, err := d.readLength(d.options.MaxElements, "element count")
	if err != nil {
		return err
	}
	if err := d.chargeElements(count); err != nil {
		return err
	}
	if err := d.enter(); err != nil {
		return err
	}
	var previous []byte
	for range count {
		key, err := d.readMapKey(previous)
		if err != nil {
			return err
		}
		previous = key
		if err := d.skipValue(); err != nil {
			return err
		}
	}
	d.depth--
	return nil
}
