package sef

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
	"unsafe"
	"uuid"

	googleuuid "github.com/google/uuid"
)

type encodeFunc func(e *encodeState, v reflect.Value) error

// An encodePlan is the compiled encoder for one Go type. head holds the type
// byte plus descriptor (static per type); payload writes the payload only
// (used where a shared descriptor already stated the type); full writes a
// complete self-describing value.
type encodePlan struct {
	head    []byte
	payload encodeFunc
	full    encodeFunc
	// receiverError, set only on Marshaler plans, reports why calling
	// MarshalSEF on a value would panic.
	receiverError func(v reflect.Value) error
	err           error
}

func (p *encodePlan) fail(err error) {
	p.err = err
	fn := func(*encodeState, reflect.Value) error { return err }
	p.payload, p.full = fn, fn
}

var encodePlans planCache[encodePlan]

func encodePlanFor(t reflect.Type) *encodePlan    { return encodePlans.For(t, buildEncodePlan) }
func encodePlanLocked(t reflect.Type) *encodePlan { return encodePlans.locked(t, buildEncodePlan) }

func buildEncodePlan(p *encodePlan, t reflect.Type) {
	if t.Kind() == reflect.Interface && t.NumMethod() != 0 {
		buildOrdinaryEncodePlan(p, t)
		return
	}
	if t.Implements(marshalerType) {
		buildMarshalerEncodePlan(p, t, false)
		return
	}
	if t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(marshalerType) {
		buildMarshalerEncodePlan(p, t, true)
		return
	}
	buildOrdinaryEncodePlan(p, t)
}

func buildDynamicUnionEncodePlan(p *encodePlan) {
	p.head = []byte{typeUnion}
	p.payload = func(e *encodeState, v reflect.Value) error {
		variant := v.Field(0).String()
		if variant == "" {
			return encodeErrorf("sef: union variant name must not be empty")
		}
		if !utf8.ValidString(variant) {
			return encodeErrorf("sef: union variant name is not well-formed UTF-8")
		}
		value := v.Field(1)
		if value.IsNil() {
			return encodeErrorf("sef: cannot encode untyped nil: absence must be a typed nil pointer (option)")
		}
		e.buf = appendVLQ(e.buf, uint64(len(variant)))
		e.buf = append(e.buf, variant...)
		if err := e.enter(); err != nil {
			return err
		}
		if err := encodeAnyValue(e, value); err != nil {
			return err
		}
		e.depth--
		return nil
	}
	p.full = func(e *encodeState, v reflect.Value) error {
		e.buf = append(e.buf, typeUnion)
		return p.payload(e, v)
	}
}

func buildRegisteredUnionEncodePlan(p *encodePlan, t reflect.Type) {
	spec := unionSpecFor(t)
	if spec == nil {
		p.fail(encodeErrorf("sef: cannot encode unregistered non-empty interface type %s; call RegisterUnion", t))
		return
	}
	type encoder struct {
		variant unionVariantSpec
		plan    *encodePlan
		pointer bool
	}
	encoders := make(map[reflect.Type]encoder, len(spec.byType))
	for typ, variant := range spec.byType {
		plan, pointer := unionVariantEncodePlan(variant)
		encoders[typ] = encoder{variant: variant, plan: plan, pointer: pointer}
	}
	p.head = []byte{typeUnion}
	p.payload = func(e *encodeState, v reflect.Value) error {
		if v.IsNil() {
			return encodeErrorf("sef: cannot encode nil %s union", t)
		}
		value := v.Elem()
		entry, ok := encoders[value.Type()]
		if !ok {
			return encodeErrorf("sef: dynamic type %s is not registered for union %s", value.Type(), t)
		}
		e.buf = append(e.buf, entry.variant.encodedName...)
		if err := e.enter(); err != nil {
			return err
		}
		if !entry.pointer {
			if err := entry.plan.full(e, value); err != nil {
				return err
			}
			e.depth--
			return nil
		}
		if value.IsNil() {
			return encodeErrorf("sef: cannot encode nil pointer variant %s for union %s", value.Type(), t)
		}
		// A pointer variant is dereferenced here rather than by an option plan,
		// so it must join the cycle tracking itself.
		if err := e.beginVisit(value); err != nil {
			return err
		}
		if err := entry.plan.full(e, value.Elem()); err != nil {
			return err
		}
		e.endVisit(value)
		e.depth--
		return nil
	}
	p.full = func(e *encodeState, v reflect.Value) error {
		e.buf = append(e.buf, typeUnion)
		return p.payload(e, v)
	}
}

func buildMarshalerEncodePlan(p *encodePlan, t reflect.Type, address bool) {
	// *T borrows a value-receiver MarshalSEF from T, which Go cannot call
	// through a nil pointer, and SEF has no untyped null to write instead.
	valueReceiver := t.Kind() == reflect.Pointer && t.Elem().Implements(marshalerType)
	base := t
	if t.Kind() == reflect.Pointer {
		base = t.Elem()
	}
	promotion := marshalerPromotion(base)
	p.receiverError = func(v reflect.Value) error {
		if v.Kind() == reflect.Pointer && v.IsNil() {
			if valueReceiver {
				return encodeErrorf("sef: cannot encode nil %s: %s.MarshalSEF has a value receiver", t, t.Elem())
			}
			if promotion != nil {
				return encodeErrorf("sef: cannot encode nil %s: %s.MarshalSEF is promoted from an embedded field", t, t.Elem())
			}
		}
		embedded := reflect.Indirect(v)
		for _, step := range promotion {
			embedded = embedded.Field(step.index)
			if step.dereferenced && embedded.IsNil() {
				return encodeErrorf("sef: cannot encode %s: MarshalSEF is promoted through nil embedded %s", t, step.typ)
			}
			if embedded.Kind() == reflect.Interface {
				// The promoted method calls MarshalSEF on the dynamic value,
				// whose own plan knows when that receiver is uncallable.
				return encodePlanFor(embedded.Elem().Type()).receiverError(embedded.Elem())
			}
			embedded = reflect.Indirect(embedded)
		}
		return nil
	}
	p.full = func(e *encodeState, v reflect.Value) error {
		if err := p.receiverError(v); err != nil {
			return err
		}
		start := len(e.buf)
		marshalerValue := v
		if address {
			if !v.CanAddr() {
				addressable := reflect.New(t)
				addressable.Elem().Set(v)
				v = addressable.Elem()
			}
			marshalerValue = v.Addr()
		}
		data, err := marshalerValue.Interface().(Marshaler).MarshalSEF() //nolint:errcheck // Method-set check above proves this assertion.
		if err != nil {
			e.buf = e.buf[:start]
			return err
		}
		if err := e.embedded(data).validateMessage(); err != nil {
			e.buf = e.buf[:start]
			return errors.Join(encodeErrorf("sef: %s.MarshalSEF returned an invalid value", marshalerValue.Type()), err)
		}
		e.buf = append(e.buf, data...)
		return nil
	}
	p.payload = func(*encodeState, reflect.Value) error {
		return encodeErrorf("sef: custom SEF type %s cannot appear under a type descriptor", t)
	}
}

// A promotionStep is one embedded field on the path through which a struct
// inherits MarshalSEF. dereferenced marks the pointers and interfaces that the
// compiler-generated promotion wrapper dereferences, so they must not be nil.
type promotionStep struct {
	typ          reflect.Type
	index        int
	dereferenced bool
}

// marshalerPromotion returns the embedded field path through which t or *t
// inherits MarshalSEF, or nil when the method is declared on t or *t.
// Following Go's selector rule, the provider is the shallowest embedded field
// whose method set holds MarshalSEF; the compiler has proven it unique.
func marshalerPromotion(t reflect.Type) []promotionStep {
	if t.Kind() != reflect.Struct || declaresMarshaler(t) {
		return nil
	}
	type candidate struct {
		typ  reflect.Type
		path []promotionStep
	}
	level := []candidate{{typ: t}}
	visited := []reflect.Type{t}
	for len(level) > 0 {
		var next []candidate
		for _, current := range level {
			for i := range current.typ.NumField() {
				field := current.typ.Field(i)
				embedded := field.Type
				pointer := embedded.Kind() == reflect.Pointer
				if pointer {
					embedded = embedded.Elem()
				}
				if !field.Anonymous || slices.Contains(visited, embedded) ||
					!embedded.Implements(marshalerType) && !reflect.PointerTo(embedded).Implements(marshalerType) {
					continue
				}
				path := append(slices.Clone(current.path), promotionStep{typ: field.Type, index: i, dereferenced: pointer})
				if embedded.Kind() == reflect.Struct && !declaresMarshaler(embedded) {
					visited = append(visited, embedded)
					next = append(next, candidate{typ: embedded, path: path})
					continue
				}
				// The provider declares MarshalSEF. A pointer-receiver method
				// accepts a nil embedded pointer as its receiver; a value
				// receiver or an interface needs a non-nil one.
				path[len(path)-1].dereferenced = embedded.Kind() == reflect.Interface || pointer && embedded.Implements(marshalerType)
				return path
			}
		}
		level = next
	}
	return nil
}

// declaresMarshaler reports whether t declares MarshalSEF on t or *t itself.
// Reflection lists declared and promoted methods alike; only the wrappers the
// compiler generates for promotion are positioned at <autogenerated>.
func declaresMarshaler(t reflect.Type) bool {
	method, ok := t.MethodByName("MarshalSEF")
	if !ok {
		method, ok = reflect.PointerTo(t).MethodByName("MarshalSEF")
	}
	if !ok {
		return false
	}
	file, _ := runtime.FuncForPC(method.Func.Pointer()).FileLine(method.Func.Pointer())
	return file != "<autogenerated>"
}

func buildOrdinaryEncodePlan(p *encodePlan, t reflect.Type) {
	if t == bytesKeyType {
		p.head = []byte{typeBytes}
		p.payload = func(e *encodeState, v reflect.Value) error {
			s := v.Field(0).String()
			e.buf = appendVLQ(e.buf, uint64(len(s)))
			e.buf = append(e.buf, s...)
			return nil
		}
		p.full = func(e *encodeState, v reflect.Value) error {
			s := v.Field(0).String()
			e.buf = appendVLQ(append(e.buf, typeBytes), uint64(len(s)))
			e.buf = append(e.buf, s...)
			return nil
		}
		return
	}
	if t == rawType {
		p.full = encodeRawValue
		p.payload = func(*encodeState, reflect.Value) error {
			return encodeErrorf("sef: Raw cannot appear under a type descriptor")
		}
		return
	}
	if t == unionGoType {
		buildDynamicUnionEncodePlan(p)
		return
	}
	if t.Kind() == reflect.Interface {
		if t.NumMethod() != 0 {
			buildRegisteredUnionEncodePlan(p, t)
			return
		}
		// Behind the `any` descriptor an element is a full value, so payload
		// and full coincide.
		p.payload, p.full = encodeAnyValue, encodeAnyValue
		return
	}
	head, err := descriptorForOrdinary(t)
	if err != nil {
		p.fail(err)
		return
	}
	payload, err := buildEncodePayload(t)
	if err != nil {
		p.fail(err)
		return
	}
	p.head = head
	p.payload = payload
	if fused := fusedScalarFull(t); fused != nil {
		p.full = fused
		return
	}
	descriptorDepth := len(head) - 1
	p.full = func(e *encodeState, v reflect.Value) error {
		if err := e.checkDescriptorDepth(descriptorDepth, t); err != nil {
			return err
		}
		e.buf = append(e.buf, head...)
		return payload(e, v)
	}
}

// fusedScalarFull returns a single-closure full-value encoder for scalar
// types, avoiding the head-append plus payload-call pair on the hottest
// paths (map values, map keys, any elements).
func fusedScalarFull(t reflect.Type) encodeFunc {
	switch t {
	case timeType, uuidType, googleUUIDType, bytesKeyType:
		return nil
	case durationType:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = append(e.buf, typeDuration)
			e.buf = binary.LittleEndian.AppendUint64(e.buf, uint64(v.Int()))
			return nil
		}
	}
	switch t.Kind() {
	case reflect.Bool:
		return func(e *encodeState, v reflect.Value) error {
			if v.Bool() {
				e.buf = append(e.buf, typeBool, 1)
			} else {
				e.buf = append(e.buf, typeBool, 0)
			}
			return nil
		}
	case reflect.Uint8:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = append(e.buf, typeUint8, byte(v.Uint()))
			return nil
		}
	case reflect.Uint16:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint16(append(e.buf, typeUint16), uint16(v.Uint()))
			return nil
		}
	case reflect.Uint32:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint32(append(e.buf, typeUint32), uint32(v.Uint()))
			return nil
		}
	case reflect.Uint64, reflect.Uint:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint64(append(e.buf, typeUint64), v.Uint())
			return nil
		}
	case reflect.Int8:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = append(e.buf, typeInt8, byte(v.Int()))
			return nil
		}
	case reflect.Int16:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint16(append(e.buf, typeInt16), uint16(v.Int()))
			return nil
		}
	case reflect.Int32:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint32(append(e.buf, typeInt32), uint32(v.Int()))
			return nil
		}
	case reflect.Int64, reflect.Int:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint64(append(e.buf, typeInt64), uint64(v.Int()))
			return nil
		}
	case reflect.Float32:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint32(append(e.buf, typeFloat32), canonicalFloat32(float32(v.Float())))
			return nil
		}
	case reflect.Float64:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint64(append(e.buf, typeFloat64), canonicalFloat64(v.Float()))
			return nil
		}
	case reflect.String:
		return func(e *encodeState, v reflect.Value) error {
			s := v.String()
			if !utf8.ValidString(s) {
				return encodeErrorf("sef: string is not well-formed UTF-8")
			}
			e.buf = appendVLQ(append(e.buf, typeString), uint64(len(s)))
			e.buf = append(e.buf, s...)
			return nil
		}
	default:
		return nil
	}
}

// uuidEncoder builds the payload encoder for a [16]byte UUID type. Both the
// standard library uuid.UUID and github.com/google/uuid's UUID share the same
// layout and encode identically.
func uuidEncoder[U ~[16]byte]() encodeFunc {
	return func(e *encodeState, v reflect.Value) error {
		var u U
		if v.CanAddr() {
			u = *(*U)(v.Addr().UnsafePointer())
		} else {
			u = v.Interface().(U) //nolint:errcheck // The plan is built only for the exact U type.
		}
		e.buf = append(e.buf, u[:]...)
		return nil
	}
}

func buildEncodePayload(t reflect.Type) (encodeFunc, error) {
	switch t {
	case timeType:
		return func(e *encodeState, v reflect.Value) error {
			var timestamp time.Time
			if v.CanAddr() {
				timestamp = *(*time.Time)(v.Addr().UnsafePointer())
			} else {
				timestamp = v.Interface().(time.Time) //nolint:errcheck // The plan is built only for the exact time.Time type.
			}
			e.buf = binary.LittleEndian.AppendUint64(e.buf, uint64(timestamp.Unix()))
			e.buf = binary.LittleEndian.AppendUint32(e.buf, uint32(timestamp.Nanosecond()))
			return nil
		}, nil
	case durationType:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, uint64(v.Int()))
			return nil
		}, nil
	case uuidType:
		return uuidEncoder[uuid.UUID](), nil
	case googleUUIDType:
		return uuidEncoder[googleuuid.UUID](), nil
	}
	switch t.Kind() {
	case reflect.Bool:
		return func(e *encodeState, v reflect.Value) error {
			if v.Bool() {
				e.buf = append(e.buf, 1)
			} else {
				e.buf = append(e.buf, 0)
			}
			return nil
		}, nil
	case reflect.Uint8:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = append(e.buf, byte(v.Uint()))
			return nil
		}, nil
	case reflect.Uint16:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint16(e.buf, uint16(v.Uint()))
			return nil
		}, nil
	case reflect.Uint32:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint32(e.buf, uint32(v.Uint()))
			return nil
		}, nil
	case reflect.Uint64, reflect.Uint:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, v.Uint())
			return nil
		}, nil
	case reflect.Int8:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = append(e.buf, byte(v.Int()))
			return nil
		}, nil
	case reflect.Int16:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint16(e.buf, uint16(v.Int()))
			return nil
		}, nil
	case reflect.Int32:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint32(e.buf, uint32(v.Int()))
			return nil
		}, nil
	case reflect.Int64, reflect.Int:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, uint64(v.Int()))
			return nil
		}, nil
	case reflect.Float32:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint32(e.buf, canonicalFloat32(float32(v.Float())))
			return nil
		}, nil
	case reflect.Float64:
		return func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, canonicalFloat64(v.Float()))
			return nil
		}, nil
	case reflect.String:
		return func(e *encodeState, v reflect.Value) error {
			s := v.String()
			if !utf8.ValidString(s) {
				return encodeErrorf("sef: string is not well-formed UTF-8")
			}
			e.buf = appendVLQ(e.buf, uint64(len(s)))
			e.buf = append(e.buf, s...)
			return nil
		}, nil
	case reflect.Pointer:
		inner := encodePlanLocked(t.Elem())
		return func(e *encodeState, v reflect.Value) error {
			if err := e.enter(); err != nil {
				return err
			}
			if v.IsNil() {
				e.buf = append(e.buf, 0)
				e.depth--
				return nil
			}
			e.buf = append(e.buf, 1)
			if err := e.beginVisit(v); err != nil {
				return err
			}
			if err := inner.payload(e, v.Elem()); err != nil {
				return err
			}
			e.endVisit(v)
			e.depth--
			return nil
		}, nil
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return func(e *encodeState, v reflect.Value) error {
				b := v.Bytes()
				e.buf = appendVLQ(e.buf, uint64(len(b)))
				e.buf = append(e.buf, b...)
				return nil
			}, nil
		}
		return buildSlicePayload(t), nil
	case reflect.Array:
		return buildFixedArrayPayload(t), nil
	case reflect.Map:
		return buildMapPayload(t)
	case reflect.Struct:
		return buildStructPayload(t)
	default:
		return nil, encodeErrorf("sef: unsupported type %s", t)
	}
}

// bulkCopyable reports whether a slice of this element type can be copied to
// the wire byte-for-byte: fixed-width integers (including time.Duration,
// whose payload is its int64 memory representation) on a little-endian host.
// Floats are excluded because encoding must canonicalize −0 and NaN, bool
// because its in-memory representation is not specified.
func bulkCopyable(elem reflect.Type) bool {
	if !nativeLittleEndian {
		return false
	}
	switch elem.Kind() {
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return true
	case reflect.Int, reflect.Uint:
		return elem.Size() == 8
	default:
		return false
	}
}

func buildSlicePayload(t reflect.Type) encodeFunc {
	elementType := t.Elem()
	if bulkCopyable(elementType) {
		size := int(elementType.Size())
		return func(e *encodeState, v reflect.Value) error {
			if err := e.enter(); err != nil {
				return err
			}
			n := v.Len()
			e.buf = appendVLQ(e.buf, uint64(n))
			if n > 0 {
				e.buf = append(e.buf, unsafe.Slice((*byte)(v.UnsafePointer()), n*size)...)
			}
			e.depth--
			return nil
		}
	}
	// Scalar kinds that bulk copy cannot serve (floats canonicalize, strings
	// carry a length prefix) still walk the slice memory directly instead of
	// paying a reflect.Value and closure call per element.
	switch elementType.Kind() {
	case reflect.Float32:
		return func(e *encodeState, v reflect.Value) error {
			if err := e.enter(); err != nil {
				return err
			}
			n := v.Len()
			e.buf = appendVLQ(e.buf, uint64(n))
			for _, f := range unsafe.Slice((*float32)(v.UnsafePointer()), n) {
				e.buf = binary.LittleEndian.AppendUint32(e.buf, canonicalFloat32(f))
			}
			e.depth--
			return nil
		}
	case reflect.Float64:
		return func(e *encodeState, v reflect.Value) error {
			if err := e.enter(); err != nil {
				return err
			}
			n := v.Len()
			e.buf = appendVLQ(e.buf, uint64(n))
			for _, f := range unsafe.Slice((*float64)(v.UnsafePointer()), n) {
				e.buf = binary.LittleEndian.AppendUint64(e.buf, canonicalFloat64(f))
			}
			e.depth--
			return nil
		}
	case reflect.String:
		return func(e *encodeState, v reflect.Value) error {
			if err := e.enter(); err != nil {
				return err
			}
			n := v.Len()
			e.buf = appendVLQ(e.buf, uint64(n))
			for _, s := range unsafe.Slice((*string)(v.UnsafePointer()), n) {
				if !utf8.ValidString(s) {
					return encodeErrorf("sef: string is not well-formed UTF-8")
				}
				e.buf = appendVLQ(e.buf, uint64(len(s)))
				e.buf = append(e.buf, s...)
			}
			e.depth--
			return nil
		}
	default:
		// Fall through to the generic element encoder.
	}
	elem := encodePlanLocked(elementType)
	return func(e *encodeState, v reflect.Value) error {
		if err := e.enter(); err != nil {
			return err
		}
		n := v.Len()
		e.buf = appendVLQ(e.buf, uint64(n))
		if err := e.beginVisit(v); err != nil {
			return err
		}
		for i := range n {
			if err := elem.payload(e, v.Index(i)); err != nil {
				return err
			}
		}
		e.endVisit(v)
		e.depth--
		return nil
	}
}

func buildFixedArrayPayload(t reflect.Type) encodeFunc {
	n := t.Len()
	if t.Elem().Kind() == reflect.Uint8 {
		return func(e *encodeState, v reflect.Value) error {
			e.buf = appendVLQ(e.buf, uint64(n))
			for i := range n {
				e.buf = append(e.buf, byte(v.Index(i).Uint()))
			}
			return nil
		}
	}
	elem := encodePlanLocked(t.Elem())
	return func(e *encodeState, v reflect.Value) error {
		if err := e.enter(); err != nil {
			return err
		}
		e.buf = appendVLQ(e.buf, uint64(n))
		for i := range n {
			if err := elem.payload(e, v.Index(i)); err != nil {
				return err
			}
		}
		e.depth--
		return nil
	}
}

// A mapPair locates one encoded key-value pair in a scratch buffer.
// sortPrefix holds the first 8 encoded key bytes, big-endian, so most
// ordering comparisons are one integer compare. Zero padding cannot
// misorder: VLQ prefix-freeness means two distinct keys always differ
// within their common length.
type mapPair struct {
	sortPrefix                 uint64
	keyStart, keyEnd, valueEnd int
}

func comparePairs(scratch []byte, a, b mapPair) int {
	if a.sortPrefix != b.sortPrefix {
		return cmp.Compare(a.sortPrefix, b.sortPrefix)
	}
	return bytes.Compare(scratch[a.keyStart:a.keyEnd], scratch[b.keyStart:b.keyEnd])
}

func sortPairs(scratch []byte, pairs []mapPair) {
	if len(pairs) <= 12 {
		// Insertion sort beats the generic sort's setup cost for the small
		// maps that dominate struct fields.
		for i := 1; i < len(pairs); i++ {
			for j := i; j > 0 && comparePairs(scratch, pairs[j-1], pairs[j]) > 0; j-- {
				pairs[j-1], pairs[j] = pairs[j], pairs[j-1]
			}
		}
		return
	}
	slices.SortFunc(pairs, func(a, b mapPair) int { return comparePairs(scratch, a, b) })
}

func pairSortPrefix(encoded []byte) uint64 {
	if len(encoded) >= 8 {
		return binary.BigEndian.Uint64(encoded)
	}
	var prefix uint64
	for i, b := range encoded {
		prefix |= uint64(b) << (56 - 8*i)
	}
	return prefix
}

func buildMapPayload(t reflect.Type) (encodeFunc, error) {
	keyType := t.Key()
	if err := validMapKeyType(keyType); err != nil {
		return nil, err
	}
	keyPlan := encodePlanLocked(keyType)
	valuePlan := encodePlanLocked(t.Elem())
	elementType := t.Elem()
	stringKeys := keyType.Kind() == reflect.String
	return func(e *encodeState, v reflect.Value) error {
		if err := e.enter(); err != nil {
			return err
		}
		n := v.Len()
		e.buf = appendVLQ(e.buf, uint64(n))
		if n == 0 {
			e.depth--
			return nil
		}
		// Encode pairs into a scratch state, then emit them sorted by their
		// complete encoded key bytes (RFC §4.9.2). SetIterKey/SetIterValue
		// reuse one pair of temporaries across all entries.
		if err := e.beginVisit(v); err != nil {
			return err
		}
		scratch := getEncodeState()
		defer putEncodeState(scratch)
		scratch.depth = e.depth
		scratch.maxDepth = e.maxDepth
		scratch.visiting = e.visiting
		key := reflect.New(keyType).Elem()
		value := reflect.New(elementType).Elem()
		pairs := scratch.pairs[:0]
		iterator := v.MapRange()
		for iterator.Next() {
			key.SetIterKey(iterator)
			value.SetIterValue(iterator)
			keyStart := len(scratch.buf)
			if stringKeys {
				s := key.String()
				if !utf8.ValidString(s) {
					return encodeErrorf("sef: string is not well-formed UTF-8")
				}
				scratch.buf = append(scratch.buf, typeString)
				scratch.buf = appendVLQ(scratch.buf, uint64(len(s)))
				scratch.buf = append(scratch.buf, s...)
			} else {
				if err := keyPlan.full(scratch, key); err != nil {
					return err
				}
				if !scalarKeyType(scratch.buf[keyStart]) {
					return encodeErrorf("sef: %s is not a valid map key type", key.Elem().Type())
				}
			}
			keyEnd := len(scratch.buf)
			if err := valuePlan.full(scratch, value); err != nil {
				return err
			}
			pairs = append(pairs, mapPair{pairSortPrefix(scratch.buf[keyStart:keyEnd]), keyStart, keyEnd, len(scratch.buf)})
		}
		scratch.pairs = pairs
		sortPairs(scratch.buf, pairs)
		for i := 1; i < len(pairs); i++ {
			if bytes.Equal(scratch.buf[pairs[i-1].keyStart:pairs[i-1].keyEnd], scratch.buf[pairs[i].keyStart:pairs[i].keyEnd]) {
				return encodeErrorf("sef: duplicate map key after canonical encoding")
			}
		}
		for _, pair := range pairs {
			e.buf = append(e.buf, scratch.buf[pair.keyStart:pair.valueEnd]...)
		}
		e.endVisit(v)
		e.depth--
		return nil
	}, nil
}

type encodeField struct {
	// prefix is the field's complete encoded key, with the field type's head
	// (type byte + descriptor) fused in when it is static; fn is then the
	// payload encoder. Headless field types (any, Raw) keep the bare key and
	// a full-value fn.
	prefix []byte
	fn     encodeFunc
	steps  []structFieldStep
}

// endVisits pairs the visits recorded for the embedded pointers on the
// field's path within the embedder struct type.
func (f *encodeField) endVisits(e *encodeState, v reflect.Value, embedder reflect.Type) {
	for _, step := range f.steps {
		v = v.Field(step.index)
		if step.pointer {
			delete(e.visiting, visitKey{pointer: v.UnsafePointer(), typ: step.typ, embedder: embedder})
			v = v.Elem()
		}
	}
}

func buildStructPayload(t reflect.Type) (encodeFunc, error) {
	fields, err := structFields(t)
	if err != nil {
		return nil, err
	}
	encodeFields := make([]encodeField, len(fields))
	// descriptorDepth is the deepest fused field head. Every field is always
	// written, so one check per struct matches the decoder's per-field check.
	descriptorDepth := 0
	for i, field := range fields {
		fieldType := field.steps[len(field.steps)-1].typ
		fieldPlan := encodePlanLocked(fieldType)
		if fieldPlan.err != nil {
			return nil, fieldPlan.err
		}
		head, fn := fieldPlan.head, fieldPlan.payload
		switch {
		case fieldPlan.payload == nil:
			// In-progress plan: this field type recursively contains t. Its
			// kind guarantees a static head (interface and Raw plans never
			// recurse), so fuse the descriptor and defer the function read
			// to encode time, when the build has completed.
			if head, err = descriptorFor(fieldType); err != nil {
				return nil, err
			}
			fn = func(e *encodeState, v reflect.Value) error { return fieldPlan.payload(e, v) }
		case head == nil:
			encodeFields[i] = encodeField{prefix: field.key, fn: fieldPlan.full, steps: field.steps}
			continue
		}
		descriptorDepth = max(descriptorDepth, len(head)-1)
		encodeFields[i] = encodeField{prefix: append(append([]byte(nil), field.key...), head...), fn: fn, steps: field.steps}
	}
	countVLQ := appendVLQ(nil, uint64(len(encodeFields)))
	return func(e *encodeState, v reflect.Value) error {
		if err := e.checkDescriptorDepth(descriptorDepth, t); err != nil {
			return err
		}
		if err := e.enter(); err != nil {
			return err
		}
		e.buf = append(e.buf, countVLQ...)
		for i := range encodeFields {
			field := &encodeFields[i]
			value := v
			for _, step := range field.steps {
				value = value.Field(step.index)
				if step.pointer {
					if value.IsNil() {
						return encodeErrorf("sef: cannot encode nil embedded pointer %s", step.typ)
					}
					// Embedded pointers bypass the option plan's cycle
					// tracking, so they join it here, keyed by t: the same
					// referent flattened into another struct may encode a
					// different, finite set of its fields.
					if e.depth > defaultMaxDepth {
						if err := e.recordVisit(visitKey{pointer: value.UnsafePointer(), typ: step.typ, embedder: t}); err != nil {
							return err
						}
					}
					value = value.Elem()
				}
			}
			e.buf = append(e.buf, field.prefix...)
			if err := field.fn(e, value); err != nil {
				return err
			}
			if e.depth > defaultMaxDepth {
				field.endVisits(e, v, t)
			}
		}
		e.depth--
		return nil
	}, nil
}

type structFieldStep struct {
	typ     reflect.Type
	offset  uintptr
	index   int
	pointer bool
}

type structField struct {
	display string
	key     []byte
	steps   []structFieldStep
	path    string
	tagged  bool
}

type structFieldLevel struct {
	typ        reflect.Type
	steps      []structFieldStep
	path       []string
	visited    []reflect.Type
	unexported bool
}

func hasCustomSEFMethods(t reflect.Type) bool {
	if t.Implements(marshalerType) || t.Implements(unmarshalerType) {
		return true
	}
	return t.Kind() != reflect.Pointer &&
		(reflect.PointerTo(t).Implements(marshalerType) || reflect.PointerTo(t).Implements(unmarshalerType))
}

// structFields lists a struct's selected fields in canonical key order.
func structFields(t reflect.Type) ([]structField, error) {
	rootName := t.Name()
	if rootName == "" {
		rootName = t.String()
	}
	levels := []structFieldLevel{{typ: t, path: []string{rootName}, visited: []reflect.Type{t}}}
	var candidates []structField
	for levelIndex := 0; levelIndex < len(levels); levelIndex++ {
		level := levels[levelIndex]
		for i := range level.typ.NumField() {
			field := level.typ.Field(i)
			if field.PkgPath != "" {
				if _, tagged := field.Tag.Lookup("sef"); tagged || !field.Anonymous {
					continue
				}
				if field.Type.Kind() == reflect.Pointer {
					embeddedType := field.Type.Elem()
					if embeddedType.Kind() == reflect.Struct && !hasCustomSEFMethods(field.Type) && !slices.Contains(level.visited, embeddedType) {
						return nil, encodeErrorf("sef: cannot promote fields through unexported anonymous pointer %s.%s", strings.Join(level.path, "."), field.Name)
					}
				}
			}

			name := field.Name
			keyKind := ""
			tag, tagged := field.Tag.Lookup("sef")
			if tagged {
				parts := strings.Split(tag, ",")
				if parts[0] == "-" && len(parts) == 1 {
					continue
				}
				if parts[0] != "" {
					name = parts[0]
				}
				for _, option := range parts[1:] {
					kind, found := strings.CutPrefix(option, "key=")
					if !found || kind == "" {
						return nil, encodeErrorf("sef: struct field %s has unknown tag option %q", field.Name, option)
					}
					if keyKind != "" {
						return nil, encodeErrorf("sef: struct field %s has duplicate tag option %q", field.Name, "key")
					}
					keyKind = kind
				}
			}
			fieldPath := append(slices.Clone(level.path), field.Name)
			fieldType := field.Type
			embeddedType := fieldType
			if embeddedType.Kind() == reflect.Pointer {
				embeddedType = embeddedType.Elem()
			}
			flatten := field.Anonymous && !tagged && embeddedType.Kind() == reflect.Struct
			if flatten && hasCustomSEFMethods(fieldType) {
				return nil, encodeErrorf("sef: embedded field %s must not implement custom SEF methods", field.Name)
			}
			step := structFieldStep{typ: fieldType, offset: field.Offset, index: i}
			if flatten {
				if slices.Contains(level.visited, embeddedType) {
					continue
				}
				step.pointer = fieldType.Kind() == reflect.Pointer
				levels = append(levels, structFieldLevel{
					typ:        embeddedType,
					steps:      append(slices.Clone(level.steps), step),
					path:       fieldPath,
					visited:    append(slices.Clone(level.visited), embeddedType),
					unexported: level.unexported || field.PkgPath != "",
				})
				continue
			}
			if field.PkgPath != "" {
				continue
			}
			if level.unexported {
				return nil, encodeErrorf("sef: cannot promote Go field %s through an unexported anonymous struct", strings.Join(fieldPath, "."))
			}
			steps := append(slices.Clone(level.steps), step)
			display := strconv.Quote(name)
			var key []byte
			if keyKind == "" {
				if !utf8.ValidString(name) {
					return nil, encodeErrorf("sef: struct field name %q is not well-formed UTF-8", name)
				}
				key = append(appendVLQ([]byte{typeString}, uint64(len(name))), name...)
			} else {
				var err error
				key, err = integerStructKey(name, keyKind)
				if err != nil {
					return nil, encodeErrorf("sef: struct field %s: %v", field.Name, err)
				}
				display = keyKind + "(" + name + ")"
			}
			candidates = append(candidates, structField{
				display: display,
				key:     key,
				steps:   steps,
				path:    strings.Join(fieldPath, "."),
				tagged:  tagged,
			})
		}
	}

	slices.SortStableFunc(candidates, func(a, b structField) int { return bytes.Compare(a.key, b.key) })
	return selectStructFields(t, candidates)
}

func selectStructFields(t reflect.Type, candidates []structField) ([]structField, error) {
	fields := make([]structField, 0, len(candidates))
	for start := 0; start < len(candidates); {
		end := start + 1
		for end < len(candidates) && bytes.Equal(candidates[start].key, candidates[end].key) {
			end++
		}
		minimumDepth := len(candidates[start].steps) - 1
		for i := start + 1; i < end; i++ {
			minimumDepth = min(minimumDepth, len(candidates[i].steps)-1)
		}
		var shallowest []structField
		for _, candidate := range candidates[start:end] {
			if len(candidate.steps)-1 == minimumDepth {
				shallowest = append(shallowest, candidate)
			}
		}
		if len(shallowest) == 1 {
			fields = append(fields, shallowest[0])
			start = end
			continue
		}
		if minimumDepth == 0 {
			return nil, encodeErrorf("sef: struct %s has duplicate key %s", t, shallowest[1].display)
		}
		var tagged *structField
		for i := range shallowest {
			if !shallowest[i].tagged {
				continue
			}
			if tagged != nil {
				return nil, encodeErrorf("sef: struct %s has duplicate key %s for Go fields %s and %s", t, shallowest[1].display, shallowest[0].path, shallowest[1].path)
			}
			tagged = &shallowest[i]
		}
		if tagged == nil {
			return nil, encodeErrorf("sef: struct %s has duplicate key %s for Go fields %s and %s", t, shallowest[1].display, shallowest[0].path, shallowest[1].path)
		}
		fields = append(fields, *tagged)
		start = end
	}
	return fields, nil
}

func integerStructKey(name, kind string) ([]byte, error) {
	if name == "" {
		return nil, errors.New("key= requires a non-empty decimal integer name")
	}
	var typeByte byte
	var bits int
	signed := false
	switch kind {
	case "uint8":
		typeByte, bits = typeUint8, 8
	case "uint16":
		typeByte, bits = typeUint16, 16
	case "uint32":
		typeByte, bits = typeUint32, 32
	case "uint64":
		typeByte, bits = typeUint64, 64
	case "int8":
		typeByte, bits, signed = typeInt8, 8, true
	case "int16":
		typeByte, bits, signed = typeInt16, 16, true
	case "int32":
		typeByte, bits, signed = typeInt32, 32, true
	case "int64":
		typeByte, bits, signed = typeInt64, 64, true
	default:
		return nil, fmt.Errorf("unknown integer key kind %q", kind)
	}
	var value uint64
	var err error
	if signed {
		var parsed int64
		parsed, err = strconv.ParseInt(name, 10, bits)
		value = uint64(parsed)
	} else {
		value, err = strconv.ParseUint(name, 10, bits)
	}
	if err != nil {
		return nil, fmt.Errorf("invalid %s key %q: %w", kind, name, err)
	}
	key := []byte{typeByte}
	switch bits {
	case 8:
		key = append(key, byte(value))
	case 16:
		key = binary.LittleEndian.AppendUint16(key, uint16(value))
	case 32:
		key = binary.LittleEndian.AppendUint32(key, uint32(value))
	case 64:
		key = binary.LittleEndian.AppendUint64(key, value)
	}
	return key, nil
}
