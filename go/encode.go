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
	buf     []byte
	planner *Planner

	// The RFC §10.2.1 depth limit catches cycles up to the default depth; deeper paths need explicit tracking (RFC §8 rule 9).
	depth    int
	maxDepth int
	visiting map[visitKey]struct{}

	// Nested maps have separate pooled states, so each state needs only one scratch slice.
	pairs []mapPair
}

// visitKey distinguishes embedders because shadowing can change which fields of the same pointer are encoded.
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
	e.planner = nil
	encodeStatePool.Put(e)
}

func (e *encodeState) enter() error {
	e.depth++
	if e.depth > e.maxDepth {
		return encodeErrorf("sef: value nests deeper than %d levels (cyclic data?)", e.maxDepth)
	}
	return nil
}

// checkDescriptorDepth counts option and array bytes in one value head (RFC §10.2.1).
func (e *encodeState) checkDescriptorDepth(depth int, t reflect.Type) error {
	if depth > e.maxDepth {
		return encodeErrorf("sef: type %s has a descriptor nested %d levels, exceeding depth limit %d", t, depth, e.maxDepth)
	}
	return nil
}

// beginVisit must be paired with endVisit at the same depth on success.
func (e *encodeState) beginVisit(v reflect.Value) error {
	if e.depth <= defaultMaxDepth {
		return nil
	}
	return e.recordVisit(visitKeyOf(v))
}

func (e *encodeState) beginVisitKey(key visitKey) error {
	if e.depth <= defaultMaxDepth {
		return nil
	}
	return e.recordVisit(key)
}

func (e *encodeState) endVisitKey(key visitKey) {
	if e.depth > defaultMaxDepth {
		delete(e.visiting, key)
	}
}

// recordVisit stays separate so the depth guard can inline.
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

func encodeValue(e *encodeState, v reflect.Value) error {
	return e.planner.encodePlanFor(v.Type()).full.value(e, v)
}

func encodeAnyValue(e *encodeState, v reflect.Value) error {
	if v.IsNil() {
		return encodeErrorf("sef: cannot encode untyped nil: absence must be a typed nil pointer (option)")
	}
	return encodeValue(e, v.Elem())
}

func encodeRawValue(e *encodeState, raw []byte) error {
	if err := e.embedded(raw).validateMessage(); err != nil {
		return errors.Join(encodeErrorf("sef: Raw does not hold a valid message"), err)
	}

	e.buf = append(e.buf, raw...)
	return nil
}

// embedded counts depth from the insertion point (RFC §10.2.1) without imposing decoder-only size limits.
func (e *encodeState) embedded(data []byte) *decodeState {
	return &decodeState{
		data:  data,
		depth: e.depth,
		options: UnmarshalOptions{
			MaxDepth:         e.maxDepth,
			MaxElements:      math.MaxInt,
			MaxTotalElements: math.MaxInt,
			MaxByteLength:    math.MaxInt,
		},
	}
}

// canonicalFloat32 normalizes negative zero and NaNs per RFC §4.5.1.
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
