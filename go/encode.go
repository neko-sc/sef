package sef

import (
	"encoding/binary"
	"errors"
	"math"
	"reflect"
	"sync"
	"unsafe"
)

var nativeLittleEndian = binary.NativeEndian.Uint16([]byte{0x01, 0x00}) == 1

type encodeState struct {
	buf []byte
	// depth is the value nesting depth of RFC §10.2.1, counted exactly as the
	// decoder counts it, so that an encoder and a decoder configured with the
	// same MaxDepth accept the same values. The depth limit doubles as the
	// cycle detector required by RFC §8 rule 9 up to the default limit;
	// beyond it, visiting records the reference values on the current path.
	depth    int
	maxDepth int
	visiting map[visitKey]struct{}
	// pairs is scratch for map encoding, reused across values. Each nested
	// map uses its own pooled state, so one slice per state suffices.
	pairs []mapPair
}

// A visitKey identifies a pointer, map, or slice by its referent, type, and
// (for slices) length: the same key twice on one path is a cycle. An embedded
// pointer also records the struct that flattens it, since which of the
// referent's fields get encoded depends on that struct's shadowing.
type visitKey struct {
	pointer  unsafe.Pointer
	typ      reflect.Type
	length   int
	embedder reflect.Type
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
	e.visiting = nil
	encodeStatePool.Put(e)
}

func (e *encodeState) enter() error {
	e.depth++
	if e.depth > e.maxDepth {
		return encodeErrorf("sef: value nests deeper than %d levels (cyclic data?)", e.maxDepth)
	}
	return nil
}

// checkDescriptorDepth enforces the descriptor nesting limit (RFC §10.2.1) for a
// value head holding depth option and array bytes.
func (e *encodeState) checkDescriptorDepth(depth int, t reflect.Type) error {
	if depth > e.maxDepth {
		return encodeErrorf("sef: type %s has a descriptor nested %d levels, exceeding depth limit %d", t, depth, e.maxDepth)
	}
	return nil
}

// beginVisit records the pointer, map, or slice v on the current path once the
// depth exceeds the default limit, where the depth limit alone no longer bounds
// a cycle cheaply. Every successful call is paired with endVisit at the same
// depth.
func (e *encodeState) beginVisit(v reflect.Value) error {
	if e.depth <= defaultMaxDepth {
		return nil
	}
	return e.recordVisit(visitKeyOf(v))
}

// recordVisit is the slow path of beginVisit, split off so the depth guard
// inlines at every pointer, map, and slice.
func (e *encodeState) recordVisit(key visitKey) error {
	if _, ok := e.visiting[key]; ok {
		return encodeErrorf("sef: cyclic data: %s refers back to itself", key.typ)
	}
	if e.visiting == nil {
		e.visiting = make(map[visitKey]struct{})
	}
	e.visiting[key] = struct{}{}
	return nil
}

func (e *encodeState) endVisit(v reflect.Value) {
	if e.depth > defaultMaxDepth {
		delete(e.visiting, visitKeyOf(v))
	}
}

func visitKeyOf(v reflect.Value) visitKey {
	key := visitKey{pointer: v.UnsafePointer(), typ: v.Type()}
	if v.Kind() == reflect.Slice {
		key.length = v.Len()
	}
	return key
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
	if err := e.embedded(raw).validateMessage(); err != nil {
		return errors.Join(encodeErrorf("sef: Raw does not hold a valid message"), err)
	}
	e.buf = append(e.buf, raw...)
	return nil
}

// embedded prepares validation of a complete value spliced in verbatim (Raw
// or Marshaler output). Its depth counts from the embedding position against
// the encoder's depth limit (RFC §10.2.1); the element and byte length limits
// are at their maximum because the encoder does not enforce them on ordinary
// values either.
func (e *encodeState) embedded(data []byte) *decodeState {
	return &decodeState{data: data, depth: e.depth, options: UnmarshalOptions{
		MaxDepth:         e.maxDepth,
		MaxElements:      math.MaxInt,
		MaxTotalElements: math.MaxInt,
		MaxByteLength:    math.MaxInt,
	}}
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
