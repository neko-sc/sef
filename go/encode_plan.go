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
)

type encodePointerFunc func(e *encodeState, p unsafe.Pointer) error

type encodeFunc func(e *encodeState, v reflect.Value) error

// encodePlan omits the head for payloads whose type is already known from a shared descriptor.
type encodePlan struct {
	head          []byte
	payload, full struct {
		value encodeFunc
		at    encodePointerFunc
	}

	// receiverError guards Marshaler calls that would panic.
	receiverError func(v reflect.Value) error
	err           error
}

func (p *encodePlan) fail(err error) {
	p.err = err
	fn := func(*encodeState, reflect.Value) error { return err }
	p.payload.value, p.full.value = fn, fn
}

func (planner *Planner) encodePlanFor(t reflect.Type) *encodePlan {
	return planner.encodePlans.For(t, planner.buildEncodePlan, func(p *encodePlan) bool { return p.err != nil })
}

func (planner *Planner) encodePlanLocked(t reflect.Type) *encodePlan {
	return planner.encodePlans.locked(t, planner.buildEncodePlan)
}

func (planner *Planner) buildEncodePlan(p *encodePlan, t reflect.Type) {
	if t.Kind() == reflect.Interface && t.NumMethod() != 0 {
		planner.buildOrdinaryEncodePlan(p, t)
		return
	}
	if t.Implements(marshalerType) {
		planner.buildMarshalerEncodePlan(p, t, false)
		return
	}
	if t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(marshalerType) {
		planner.buildMarshalerEncodePlan(p, t, true)
		return
	}
	planner.buildOrdinaryEncodePlan(p, t)
}

func buildDynamicUnionEncodePlan(p *encodePlan) {
	p.head = []byte{typeUnion}
	p.payload.value = func(e *encodeState, v reflect.Value) error {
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

	p.full.value = func(e *encodeState, v reflect.Value) error {
		e.buf = append(e.buf, typeUnion)
		return p.payload.value(e, v)
	}
}

func (planner *Planner) buildRegisteredUnionEncodePlan(p *encodePlan, t reflect.Type) {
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
		plan, pointer := planner.unionVariantEncodePlan(variant)
		encoders[typ] = encoder{variant: variant, plan: plan, pointer: pointer}
	}

	p.head = []byte{typeUnion}
	p.payload.value = func(e *encodeState, v reflect.Value) error {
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
			if err := entry.plan.full.value(e, value); err != nil {
				return err
			}
			e.depth--
			return nil
		}

		if value.IsNil() {
			return encodeErrorf("sef: cannot encode nil pointer variant %s for union %s", value.Type(), t)
		}

		// Pointer variants bypass the option plan's cycle tracking.
		if err := e.beginVisit(value); err != nil {
			return err
		}
		if err := entry.plan.full.value(e, value.Elem()); err != nil {
			return err
		}
		e.endVisit(value)
		e.depth--
		return nil
	}

	p.full.value = func(e *encodeState, v reflect.Value) error {
		e.buf = append(e.buf, typeUnion)
		return p.payload.value(e, v)
	}
}

func (planner *Planner) buildMarshalerEncodePlan(p *encodePlan, t reflect.Type, address bool) {
	// Go cannot call a value receiver through nil, and SEF has no untyped null.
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
				// Only the dynamic value's plan knows whether the promoted receiver is callable.
				return planner.encodePlanFor(embedded.Elem().Type()).receiverError(embedded.Elem())
			}
			embedded = reflect.Indirect(embedded)
		}
		return nil
	}

	p.full.value = func(e *encodeState, v reflect.Value) error {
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

	p.payload.value = func(*encodeState, reflect.Value) error {
		return encodeErrorf("sef: custom SEF type %s cannot appear under a type descriptor", t)
	}
}

// promotionStep marks the embedded pointers and interfaces a generated MarshalSEF wrapper must dereference.
type promotionStep struct {
	typ          reflect.Type
	index        int
	dereferenced bool
}

// marshalerPromotion returns the unique shallowest provider's path, or nil for a directly declared MarshalSEF.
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

				// Only a pointer receiver can accept a nil embedded pointer.
				path[len(path)-1].dereferenced = embedded.Kind() == reflect.Interface || pointer && embedded.Implements(marshalerType)
				return path
			}
		}
		level = next
	}
	return nil
}

// declaresMarshaler distinguishes promoted methods by their compiler-generated <autogenerated> location.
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

func (planner *Planner) buildOrdinaryEncodePlan(p *encodePlan, t reflect.Type) {
	if t == rawType {
		p.full.value = func(e *encodeState, v reflect.Value) error { return encodeRawValue(e, v.Bytes()) }
		p.full.at = func(e *encodeState, ptr unsafe.Pointer) error { return encodeRawValue(e, *(*Raw)(ptr)) }
		p.payload.value = func(*encodeState, reflect.Value) error {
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
			planner.buildRegisteredUnionEncodePlan(p, t)
			return
		}
		// An any descriptor requires a complete value for each element.
		p.payload.value, p.full.value = encodeAnyValue, encodeAnyValue
		return
	}

	head, err := planner.descriptorForOrdinary(t)
	if err != nil {
		p.fail(err)
		return
	}

	p.buildScalarPayload(t)
	if p.payload.value == nil {
		p.payload.value, p.payload.at, err = planner.buildContainerPayload(t)
		if err != nil {
			p.fail(err)
			return
		}
	}

	p.head = head
	if t.Kind() == reflect.String {
		p.full.value = encodeStringValue
	} else {
		p.full.value = withEncodeHead(t, head, p.payload.value)
	}
	if p.payload.at != nil {
		p.full.at = withEncodeHead(t, head, p.payload.at)
	}
}

func withEncodeHead[T any](t reflect.Type, head []byte, payload func(*encodeState, T) error) func(*encodeState, T) error {
	if len(head) == 1 {
		tag := head[0]
		return func(e *encodeState, v T) error {
			e.buf = append(e.buf, tag)
			return payload(e, v)
		}
	}
	return func(e *encodeState, v T) error {
		if err := e.checkDescriptorDepth(len(head)-1, t); err != nil {
			return err
		}
		e.buf = append(e.buf, head...)
		return payload(e, v)
	}
}

func scalarValue[T any](v reflect.Value) T {
	if v.CanAddr() {
		return *(*T)(v.Addr().UnsafePointer())
	}
	return v.Interface().(T) //nolint:errcheck // Only used for exact time.Time and uuid.UUID plans.
}

func (p *encodePlan) buildScalarPayload(t reflect.Type) {
	switch t {
	case bytesKeyType:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			e.buf = appendBytes(e.buf, v.Field(0).String())
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = appendBytes(e.buf, (*BytesKey)(ptr).data)
			return nil
		}
		return
	case timeType:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			e.buf = appendTimestamp(e.buf, scalarValue[time.Time](v))
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = appendTimestamp(e.buf, *(*time.Time)(ptr))
			return nil
		}
		return
	case uuidType:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			u := scalarValue[uuid.UUID](v)
			e.buf = append(e.buf, u[:]...)
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = append(e.buf, (*uuid.UUID)(ptr)[:]...)
			return nil
		}
		return
	}

	switch t.Kind() {
	case reflect.Bool:
		p.payload.value = func(e *encodeState, v reflect.Value) error { e.buf = appendBool(e.buf, v.Bool()); return nil }
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error { e.buf = appendBool(e.buf, *(*bool)(ptr)); return nil }
	case reflect.Uint8:
		p.payload.value = func(e *encodeState, v reflect.Value) error { e.buf = append(e.buf, byte(v.Uint())); return nil }
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error { e.buf = append(e.buf, *(*byte)(ptr)); return nil }
	case reflect.Uint16:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint16(e.buf, uint16(v.Uint()))
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = binary.LittleEndian.AppendUint16(e.buf, *(*uint16)(ptr))
			return nil
		}
	case reflect.Uint32:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint32(e.buf, uint32(v.Uint()))
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = binary.LittleEndian.AppendUint32(e.buf, *(*uint32)(ptr))
			return nil
		}
	case reflect.Uint64:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, v.Uint())
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, *(*uint64)(ptr))
			return nil
		}
	case reflect.Uint:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, v.Uint())
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, uint64(*(*uint)(ptr)))
			return nil
		}
	case reflect.Int8:
		p.payload.value = func(e *encodeState, v reflect.Value) error { e.buf = append(e.buf, byte(v.Int())); return nil }
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error { e.buf = append(e.buf, *(*byte)(ptr)); return nil }
	case reflect.Int16:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint16(e.buf, uint16(v.Int()))
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = binary.LittleEndian.AppendUint16(e.buf, *(*uint16)(ptr))
			return nil
		}
	case reflect.Int32:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint32(e.buf, uint32(v.Int()))
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = binary.LittleEndian.AppendUint32(e.buf, *(*uint32)(ptr))
			return nil
		}
	case reflect.Int64:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, uint64(v.Int()))
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, *(*uint64)(ptr))
			return nil
		}
	case reflect.Int:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, uint64(v.Int()))
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, uint64(*(*int)(ptr)))
			return nil
		}
	case reflect.Float32:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint32(e.buf, canonicalFloat32(float32(v.Float())))
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = binary.LittleEndian.AppendUint32(e.buf, canonicalFloat32(*(*float32)(ptr)))
			return nil
		}
	case reflect.Float64:
		p.payload.value = func(e *encodeState, v reflect.Value) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, canonicalFloat64(v.Float()))
			return nil
		}
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = binary.LittleEndian.AppendUint64(e.buf, canonicalFloat64(*(*float64)(ptr)))
			return nil
		}
	case reflect.Slice:
		if t.Elem().Kind() != reflect.Uint8 {
			return
		}
		p.payload.value = func(e *encodeState, v reflect.Value) error { e.buf = appendBytes(e.buf, v.Bytes()); return nil }
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error {
			e.buf = appendBytes(e.buf, *(*[]byte)(ptr))
			return nil
		}
	case reflect.String:
		p.payload.value = func(e *encodeState, v reflect.Value) error { return e.encodeString(v.String()) }
		p.payload.at = func(e *encodeState, ptr unsafe.Pointer) error { return e.encodeString(*(*string)(ptr)) }
	default:
		return
	}
}

func encodeStringValue(e *encodeState, v reflect.Value) error {
	value := v.String()
	if !utf8.ValidString(value) {
		return encodeErrorf("sef: string is not well-formed UTF-8")
	}
	e.buf = appendBytes(append(e.buf, typeString), value)
	return nil
}

func (e *encodeState) encodeString(value string) error {
	if !utf8.ValidString(value) {
		return encodeErrorf("sef: string is not well-formed UTF-8")
	}
	e.buf = appendBytes(e.buf, value)
	return nil
}

func (planner *Planner) buildContainerPayload(t reflect.Type) (encodeFunc, encodePointerFunc, error) {
	switch t.Kind() {
	case reflect.Struct:
		return planner.buildStructPayload(t)
	case reflect.Pointer:
		encode := planner.buildOptionPayload(t)
		return func(e *encodeState, v reflect.Value) error {
				return encode(e, v.UnsafePointer())
			}, func(e *encodeState, ptr unsafe.Pointer) error {
				return encode(e, *(*unsafe.Pointer)(ptr))
			}, nil
	case reflect.Slice:
		if t.Elem().Kind() == reflect.String {
			return leafSlicePayload(encodeStrings)
		}
		if t.Elem().Kind() == reflect.Slice && t.Elem().Elem().Kind() == reflect.Uint8 {
			return leafSlicePayload(encodeByteSlices)
		}
		return planner.buildSlicePayload(t), buildSlicePayloadAt(t), nil
	case reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			n := t.Len()
			return planner.buildFixedArrayPayload(t), func(e *encodeState, ptr unsafe.Pointer) error {
				e.buf = appendBytes(e.buf, unsafe.Slice((*byte)(ptr), n))
				return nil
			}, nil
		}
		return planner.buildFixedArrayPayload(t), nil, nil
	case reflect.Map:
		payload, err := planner.buildMapPayload(t)
		return payload, nil, err
	default:
		return nil, nil, encodeErrorf("sef: unsupported type %s", t)
	}
}

// bulkCopyable permits little-endian fixed-width integers, including durations, but not noncanonical floats or implementation-defined bools.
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

// Strings and byte slices need depth checks but cannot form cycles.
func encodeStrings(e *encodeState, values []string) error {
	if err := e.enter(); err != nil {
		return err
	}

	e.buf = appendVLQ(e.buf, uint64(len(values)))
	for _, value := range values {
		if err := e.encodeString(value); err != nil {
			return err
		}
	}

	e.depth--
	return nil
}

func encodeByteSlices(e *encodeState, values [][]byte) error {
	if err := e.enter(); err != nil {
		return err
	}

	e.buf = appendVLQ(e.buf, uint64(len(values)))
	for _, value := range values {
		e.buf = appendBytes(e.buf, value)
	}

	e.depth--
	return nil
}

func leafSlicePayload[T any](encode func(*encodeState, []T) error) (encodeFunc, encodePointerFunc, error) {
	return func(e *encodeState, v reflect.Value) error {
			return encode(e, unsafe.Slice((*T)(v.UnsafePointer()), v.Len()))
		}, func(e *encodeState, ptr unsafe.Pointer) error {
			return encode(e, *(*[]T)(ptr))
		}, nil
}

func buildSlicePayloadAt(t reflect.Type) encodePointerFunc {
	if !bulkCopyable(t.Elem()) {
		return nil
	}

	size := int(t.Elem().Size())
	return func(e *encodeState, p unsafe.Pointer) error {
		if err := e.enter(); err != nil {
			return err
		}

		// Read the slice header only; its length counts elements, not bytes.
		header := *(*[]byte)(p)
		e.buf = appendVLQ(e.buf, uint64(len(header)))
		e.buf = append(e.buf, unsafe.Slice(unsafe.SliceData(header), len(header)*size)...)
		e.depth--
		return nil
	}
}

func (planner *Planner) buildOptionPayload(t reflect.Type) encodePointerFunc {
	elem := t.Elem()
	inner := planner.encodePlanLocked(elem)

	return func(e *encodeState, ptr unsafe.Pointer) error {
		if err := e.enter(); err != nil {
			return err
		}
		if ptr == nil {
			e.buf = append(e.buf, 0)
			e.depth--
			return nil
		}

		e.buf = append(e.buf, 1)
		key := visitKey{pointer: ptr, typ: t}
		if err := e.beginVisitKey(key); err != nil {
			return err
		}

		if inner.payload.at != nil {
			if err := inner.payload.at(e, ptr); err != nil {
				return err
			}
		} else if err := inner.payload.value(e, reflect.NewAt(elem, ptr).Elem()); err != nil {
			return err
		}

		e.endVisitKey(key)
		e.depth--
		return nil
	}
}

func (planner *Planner) buildSlicePayload(t reflect.Type) encodeFunc {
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
	default:
	}

	elem := planner.encodePlanLocked(elementType)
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
			if err := elem.payload.value(e, v.Index(i)); err != nil {
				return err
			}
		}

		e.endVisit(v)
		e.depth--
		return nil
	}
}

func (planner *Planner) buildFixedArrayPayload(t reflect.Type) encodeFunc {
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

	elem := planner.encodePlanLocked(t.Elem())
	return func(e *encodeState, v reflect.Value) error {
		if err := e.enter(); err != nil {
			return err
		}

		e.buf = appendVLQ(e.buf, uint64(n))
		for i := range n {
			if err := elem.payload.value(e, v.Index(i)); err != nil {
				return err
			}
		}

		e.depth--
		return nil
	}
}

// mapPair uses a zero-padded big-endian sort prefix because distinct VLQ-prefixed keys differ within their common length.
type mapPair struct {
	sortPrefix uint64
	key        struct{ start, end int }
	value      struct{ end int }
}

func comparePairs(scratch []byte, a, b mapPair) int {
	if a.sortPrefix != b.sortPrefix {
		return cmp.Compare(a.sortPrefix, b.sortPrefix)
	}
	return bytes.Compare(scratch[a.key.start:a.key.end], scratch[b.key.start:b.key.end])
}

func sortPairs(scratch []byte, pairs []mapPair) {
	if len(pairs) <= 12 {
		// Insertion sort avoids generic sort overhead on small maps.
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

func (planner *Planner) buildMapPayload(t reflect.Type) (encodeFunc, error) {
	keyType := t.Key()
	if err := validMapKeyType(keyType); err != nil {
		return nil, err
	}

	keyPlan := planner.encodePlanLocked(keyType)
	valuePlan := planner.encodePlanLocked(t.Elem())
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

		// RFC §4.9.2 orders entries by complete encoded key bytes.
		if err := e.beginVisit(v); err != nil {
			return err
		}

		scratch := getEncodeState()
		defer putEncodeState(scratch)
		scratch.planner = e.planner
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
				if err := encodeStringValue(scratch, key); err != nil {
					return err
				}
			} else {
				if err := keyPlan.full.value(scratch, key); err != nil {
					return err
				}
				if !scalarKeyType(scratch.buf[keyStart]) {
					return encodeErrorf("sef: %s is not a valid map key type", key.Elem().Type())
				}
			}

			keyEnd := len(scratch.buf)
			if err := valuePlan.full.value(scratch, value); err != nil {
				return err
			}
			pairs = append(pairs, mapPair{
				sortPrefix: pairSortPrefix(scratch.buf[keyStart:keyEnd]),
				key:        struct{ start, end int }{start: keyStart, end: keyEnd},
				value:      struct{ end int }{end: len(scratch.buf)},
			})
		}

		scratch.pairs = pairs
		sortPairs(scratch.buf, pairs)
		for i := 1; i < len(pairs); i++ {
			if bytes.Equal(scratch.buf[pairs[i-1].key.start:pairs[i-1].key.end], scratch.buf[pairs[i].key.start:pairs[i].key.end]) {
				return encodeErrorf("sef: duplicate map key after canonical encoding")
			}
		}

		for _, pair := range pairs {
			e.buf = append(e.buf, scratch.buf[pair.key.start:pair.value.end]...)
		}

		e.endVisit(v)
		e.depth--
		return nil
	}, nil
}

type encodeField struct {
	// prefix includes the static head when present, so fn writes only the payload in that case.
	prefix []byte
	fn     encodeFunc
	at     encodePointerFunc

	offset uintptr
	steps  []structFieldStep
}

func (f *encodeField) endVisits(e *encodeState, v reflect.Value, embedder reflect.Type) {
	for _, step := range f.steps {
		v = v.Field(step.index)
		if step.pointer {
			delete(e.visiting, visitKey{pointer: v.UnsafePointer(), typ: step.typ, embedder: embedder})
			v = v.Elem()
		}
	}
}

func (planner *Planner) buildStructPayload(t reflect.Type) (encodeFunc, encodePointerFunc, error) {
	fields, err := structFields(t)
	if err != nil {
		return nil, nil, err
	}

	encodeFields := make([]encodeField, len(fields))
	// Every field is written, so checking the deepest fused head once covers the whole struct.
	descriptorDepth := 0
	for i, field := range fields {
		fieldType := field.steps[len(field.steps)-1].typ
		fieldPlan := planner.encodePlanLocked(fieldType)
		if fieldPlan.err != nil {
			return nil, nil, fieldPlan.err
		}

		at := fieldPlan.payload.at
		head, fn := fieldPlan.head, fieldPlan.payload.value
		switch {
		case fieldPlan.payload.value == nil:
			// Recursive plans have static heads but their functions are not ready until encoding.
			if head, err = planner.descriptorForOrdinary(fieldType); err != nil {
				return nil, nil, err
			}
			fn = func(e *encodeState, v reflect.Value) error { return fieldPlan.payload.value(e, v) }
		case head == nil:
			fn, at = fieldPlan.full.value, fieldPlan.full.at
		}

		prefix := field.key
		if head != nil {
			descriptorDepth = max(descriptorDepth, len(head)-1)
			prefix = append(slices.Clone(field.key), head...)
		}
		if at == nil {
			at = func(e *encodeState, ptr unsafe.Pointer) error { return fn(e, reflect.NewAt(fieldType, ptr).Elem()) }
		}

		offset := uintptr(0)
		for _, step := range field.steps {
			if step.pointer {
				at = nil
				break
			}
			offset += step.offset
		}
		encodeFields[i] = encodeField{
			at:     at,
			offset: offset,
			prefix: prefix,
			fn:     fn,
			steps:  field.steps,
		}
	}

	countVLQ := appendVLQ(nil, uint64(len(encodeFields)))
	run := func(e *encodeState, v reflect.Value, base unsafe.Pointer) error {
		if err := e.checkDescriptorDepth(descriptorDepth, t); err != nil {
			return err
		}
		if err := e.enter(); err != nil {
			return err
		}

		e.buf = append(e.buf, countVLQ...)
		for i := range encodeFields {
			field := &encodeFields[i]
			if base != nil && field.at != nil {
				e.buf = append(e.buf, field.prefix...)
				if err := field.at(e, unsafe.Add(base, field.offset)); err != nil {
					return err
				}
				continue
			}

			if !v.IsValid() {
				v = reflect.NewAt(t, base).Elem()
			}
			value := v
			for _, step := range field.steps {
				value = value.Field(step.index)
				if step.pointer {
					if value.IsNil() {
						return encodeErrorf("sef: cannot encode nil embedded pointer %s", step.typ)
					}
					// Embedded pointers bypass the option plan and need separate cycle tracking.
					if err := e.beginVisitKey(visitKey{pointer: value.UnsafePointer(), typ: step.typ, embedder: t}); err != nil {
						return err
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
	}

	return func(e *encodeState, v reflect.Value) error {
		if v.CanAddr() {
			return run(e, v, v.Addr().UnsafePointer())
		}
		return run(e, v, nil)
	}, func(e *encodeState, base unsafe.Pointer) error { return run(e, reflect.Value{}, base) }, nil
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
