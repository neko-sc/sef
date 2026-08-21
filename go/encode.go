package sef

import (
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"sync"
)

// maxEncodeDepth bounds value nesting during encoding. It doubles as the
// cycle detector required by RFC §8 rule 7: a cyclic in-memory structure
// exceeds any finite depth.
const maxEncodeDepth = 32

var nativeLittleEndian = binary.NativeEndian.Uint16([]byte{0x01, 0x00}) == 1

type encodeState struct {
	buf   []byte
	depth int
	// pairs is scratch for map encoding, reused across values. Each nested
	// map uses its own pooled state, so one slice per state suffices.
	pairs []mapPair
}

var encodeStatePool = sync.Pool{New: func() any { return new(encodeState) }}

func getEncodeState() *encodeState {
	e, ok := encodeStatePool.Get().(*encodeState)
	if !ok {
		panic("sef: encode state pool contains an unexpected type")
	}
	e.buf = e.buf[:0]
	e.depth = 0
	return e
}

func putEncodeState(e *encodeState) {
	if cap(e.buf) > 1<<20 {
		e.buf = nil
	}
	if cap(e.pairs) > 1<<12 {
		e.pairs = nil
	}
	encodeStatePool.Put(e)
}

func (e *encodeState) enter() error {
	e.depth++
	if e.depth > maxEncodeDepth {
		return encodeErrorf("sef: value nests deeper than 32 levels (cyclic data?)")
	}
	return nil
}

// encodeValue appends the complete self-describing encoding of a concrete value.
func encodeValue(e *encodeState, v reflect.Value) error {
	return encodePlanFor(v.Type()).full(e, v)
}

// encodeAnyValue encodes the dynamic value inside an interface.
func encodeAnyValue(e *encodeState, v reflect.Value) error {
	if v.IsNil() {
		return encodeErrorf("sef: cannot encode untyped nil: absence must be a typed nil pointer (option)")
	}
	return encodeValue(e, v.Elem())
}

func encodeRawValue(e *encodeState, v reflect.Value) error {
	raw := v.Bytes()
	if err := Validate(raw); err != nil {
		return errors.Join(encodeErrorf("sef: Raw does not hold a valid message"), err)
	}
	e.buf = append(e.buf, raw...)
	return nil
}

// canonicalFloat32 applies encode-time float canonicalization (RFC §4.5.1):
// negative zero becomes positive zero, every NaN becomes the canonical NaN.
func canonicalFloat32(f float32) uint32 {
	bits := math.Float32bits(f)
	if bits == negZeroBits32 {
		return 0
	}
	if bits&exponentMask32 == exponentMask32 && bits&mantissaMask32 != 0 {
		return canonicalNaN32
	}
	return bits
}

func canonicalFloat64(f float64) uint64 {
	bits := math.Float64bits(f)
	if bits == negZeroBits64 {
		return 0
	}
	if bits&exponentMask64 == exponentMask64 && bits&mantissaMask64 != 0 {
		return canonicalNaN64
	}
	return bits
}
