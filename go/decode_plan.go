package sef

import (
	"bytes"
	"encoding/binary"
	"math"
	"reflect"
	"time"
	"unsafe"
)

const (
	maxArrayBytesKeyLength     = 32
	maxDynamicDecodePlans      = 64
	maxSlicePreallocationBytes = 1 << 20
	maxSharedStringBytes       = 1 << 20
)

type decodeFunc func(d *decodeState, v reflect.Value) error

// A decodePlan is the compiled decoder for one Go type. head is the expected
// type byte plus descriptor; payload decodes the payload only; full checks
// the head and decodes a complete value. minPayload is the smallest possible
// encoded payload size, used to bound preallocation (RFC §11.1).
type decodePlan struct {
	head       []byte
	payload    decodeFunc
	full       decodeFunc
	minPayload int
	err        error
}

func (p *decodePlan) fail(err error) {
	p.err = err
	p.minPayload = 1
	fn := func(*decodeState, reflect.Value) error { return err }
	p.payload, p.full = fn, fn
}

var (
	decodePlans        planCache[decodePlan]
	dynamicDecodePlans = boundedPlanCache[decodePlan]{capacity: maxDynamicDecodePlans}
)

type decodePlanForFunc func(reflect.Type) *decodePlan

func decodePlanFor(t reflect.Type) *decodePlan    { return decodePlans.For(t, buildDecodePlan) }
func decodePlanLocked(t reflect.Type) *decodePlan { return decodePlans.locked(t, buildDecodePlan) }

func dynamicDecodePlanFor(t reflect.Type) *decodePlan {
	return dynamicDecodePlans.For(t, buildDynamicDecodePlan)
}

func dynamicDecodePlanLocked(t reflect.Type) *decodePlan {
	return dynamicDecodePlans.locked(t, buildDynamicDecodePlan)
}

// decodeInto decodes one complete value into a settable target.
func decodeInto(d *decodeState, v reflect.Value) error {
	return decodePlanFor(v.Type()).full(d, v)
}

func decodeRawInto(d *decodeState, v reflect.Value) error {
	start := d.offset
	if err := d.skipValue(); err != nil {
		return err
	}
	v.SetBytes(append([]byte(nil), d.data[start:d.offset]...))
	return nil
}

func decodeAnyInto(d *decodeState, v reflect.Value) error {
	a, err := d.decodeAny()
	if err != nil {
		return err
	}
	v.Set(reflect.ValueOf(a))
	return nil
}

// decodeAny decodes one complete value into the natural Go representation:
// scalars as their SEF-typed Go counterparts, options as typed pointers,
// typed arrays as typed slices, maps as map[any]any (bytes keys become
// [N]byte, the hashable form), tags as time.Time (UTC), time.Duration, and
// github.com/google/uuid's uuid.UUID.
func (d *decodeState) decodeAny() (any, error) {
	return d.decodeAnyValue(false)
}

func (d *decodeState) decodeAnyMapKey() (any, error) {
	return d.decodeAnyValue(true)
}

func (d *decodeState) decodeAnyValue(mapKey bool) (any, error) {
	descriptor, err := d.readDescriptor()
	if err != nil {
		return nil, err
	}
	if descriptor[0] == typeAny {
		return nil, d.errorf("0x02 (any) is not a value type byte")
	}
	t, _, err := typeFromDescriptor(descriptor)
	if err != nil {
		return nil, err
	}
	if mapKey && descriptor[0] == typeBytes {
		length, err := d.readLength(d.options.MaxByteLength, "byte length")
		if err != nil {
			return nil, err
		}
		if err := d.need(length); err != nil {
			return nil, err
		}
		if length <= maxArrayBytesKeyLength {
			array := reflect.New(reflect.ArrayOf(length, byteType)).Elem()
			reflect.Copy(array, reflect.ValueOf(d.data[d.offset:d.offset+length]))
			d.offset += length
			return array.Interface(), nil
		}
		key := BytesKey{data: string(d.data[d.offset : d.offset+length])}
		d.offset += length
		return key, nil
	}
	plan := dynamicDecodePlanFor(t)
	if plan.err != nil {
		return nil, plan.err
	}
	v := reflect.New(t).Elem()
	if err := plan.payload(d, v); err != nil {
		return nil, err
	}
	return v.Interface(), nil
}

func buildDynamicUnionDecodePlan(p *decodePlan) {
	p.head = []byte{typeUnion}
	p.minPayload = 4
	p.payload = func(d *decodeState, v reflect.Value) error {
		name, err := d.readUnionName()
		if err != nil {
			return err
		}
		if err := d.chargeElements(1); err != nil {
			return err
		}
		if err := d.enter(); err != nil {
			return err
		}
		value, err := d.decodeAny()
		if err != nil {
			return err
		}
		d.depth--
		v.Field(0).SetString(string(name))
		v.Field(1).Set(reflect.ValueOf(value))
		return nil
	}
	p.full = func(d *decodeState, v reflect.Value) error {
		if d.offset >= len(d.data) || d.data[d.offset] != typeUnion {
			return d.errorf("wire type does not match target %s (expected type bytes % X)", unionGoType, p.head)
		}
		d.offset++
		return p.payload(d, v)
	}
}

func buildRegisteredUnionDecodePlan(p *decodePlan, t reflect.Type, planFor decodePlanForFunc) {
	spec := unionSpecFor(t)
	if spec == nil {
		p.fail(encodeErrorf("sef: cannot decode into unregistered non-empty interface type %s; call RegisterUnion", t))
		return
	}
	type decoder struct {
		variant unionVariantSpec
		plan    *decodePlan
		pointer bool
	}
	decoders := make(map[string]decoder, len(spec.byName))
	for name, variant := range spec.byName {
		plan, pointer := unionVariantDecodePlan(variant, planFor)
		decoders[name] = decoder{variant: variant, plan: plan, pointer: pointer}
	}
	p.head = []byte{typeUnion}
	p.minPayload = 4
	p.payload = func(d *decodeState, v reflect.Value) error {
		name, err := d.readUnionName()
		if err != nil {
			return err
		}
		entry, ok := decoders[string(name)]
		if !ok {
			return d.errorf("unknown union variant %q for %s", name, t)
		}
		if err := d.chargeElements(1); err != nil {
			return err
		}
		if err := d.enter(); err != nil {
			return err
		}
		valueType := entry.variant.typ
		if entry.pointer {
			valueType = valueType.Elem()
		}
		value := reflect.New(valueType).Elem()
		if err := entry.plan.full(d, value); err != nil {
			return err
		}
		d.depth--
		if entry.pointer {
			pointer := reflect.New(valueType)
			pointer.Elem().Set(value)
			v.Set(pointer)
		} else {
			v.Set(value)
		}
		return nil
	}
	p.full = func(d *decodeState, v reflect.Value) error {
		if d.offset >= len(d.data) || d.data[d.offset] != typeUnion {
			return d.errorf("wire type does not match target %s (expected type bytes % X)", t, p.head)
		}
		d.offset++
		return p.payload(d, v)
	}
}

func buildDecodePlan(p *decodePlan, t reflect.Type) {
	buildDecodePlanWith(p, t, decodePlanLocked)
}

func buildDynamicDecodePlan(p *decodePlan, t reflect.Type) {
	buildDecodePlanWith(p, t, dynamicDecodePlanLocked)
}

func buildDecodePlanWith(p *decodePlan, t reflect.Type, planFor decodePlanForFunc) {
	if t.Kind() == reflect.Interface && t.NumMethod() != 0 {
		buildRegisteredUnionDecodePlan(p, t, planFor)
		return
	}
	if t.Implements(unmarshalerType) || (t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(unmarshalerType)) {
		p.full = func(d *decodeState, v reflect.Value) error {
			start := d.offset
			if err := d.skipValue(); err != nil {
				return err
			}
			if t.Kind() == reflect.Pointer && v.IsNil() {
				v.Set(reflect.New(t.Elem()))
			}
			unmarshalerValue := v
			if !t.Implements(unmarshalerType) {
				unmarshalerValue = v.Addr()
			}
			if err := unmarshalerValue.Interface().(Unmarshaler).UnmarshalSEF(d.data[start:d.offset]); err != nil { //nolint:errcheck // Method-set check above proves this assertion.
				return &DecodeError{Offset: start, Message: err.Error()}
			}
			return nil
		}
		p.payload = func(*decodeState, reflect.Value) error {
			return encodeErrorf("sef: custom SEF type %s cannot appear under a type descriptor", t)
		}
		p.minPayload = 2
		return
	}
	if t == rawType {
		p.full = decodeRawInto
		p.payload = func(*decodeState, reflect.Value) error {
			return encodeErrorf("sef: Raw cannot appear under a type descriptor")
		}
		p.minPayload = 2
		return
	}
	if t == unionGoType {
		buildDynamicUnionDecodePlan(p)
		return
	}
	if t.Kind() == reflect.Interface {
		// Behind the `any` descriptor an element is a full value.
		p.payload, p.full = decodeAnyInto, decodeAnyInto
		p.minPayload = 2
		return
	}
	head, err := descriptorFor(t)
	if err != nil {
		p.fail(err)
		return
	}
	payload, minPayload, err := buildDecodePayload(t, planFor)
	if err != nil {
		p.fail(err)
		return
	}
	p.head = head
	p.payload = payload
	p.minPayload = minPayload
	descriptorDepth := len(head) - 1
	p.full = func(d *decodeState, v reflect.Value) error {
		if descriptorDepth > d.options.MaxDepth {
			return d.errorf("descriptor nesting exceeds depth limit %d", d.options.MaxDepth)
		}
		if !bytes.HasPrefix(d.data[d.offset:], head) {
			return d.errorf("wire type does not match target %s (expected type bytes % X)", t, head)
		}
		d.offset += len(head)
		return payload(d, v)
	}
}

type decodePointerFunc func(d *decodeState, p unsafe.Pointer) error

// buildDecodePayloadAt compiles a payload decoder that writes through a raw
// pointer to the target value, skipping reflect.Value entirely. It covers the
// fixed-layout leaf types; container kinds return nil and keep the reflect
// path. Every store goes through a typed pointer so the compiler emits the
// write barriers GC safety requires.
func buildDecodePayloadAt(t reflect.Type, planFor decodePlanForFunc) (decodePointerFunc, int) {
	switch t {
	case timeType:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(12); err != nil {
				return err
			}
			sec := int64(binary.LittleEndian.Uint64(d.data[d.offset:]))
			ns := binary.LittleEndian.Uint32(d.data[d.offset+8:])
			if err := d.checkNanoseconds(ns); err != nil {
				return err
			}
			d.offset += 12
			*(*time.Time)(p) = time.Unix(sec, int64(ns)).UTC()
			return nil
		}, 12
	case durationType:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(8); err != nil {
				return err
			}
			*(*time.Duration)(p) = time.Duration(binary.LittleEndian.Uint64(d.data[d.offset:]))
			d.offset += 8
			return nil
		}, 8
	case uuidType, googleUUIDType:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(16); err != nil {
				return err
			}
			copy((*(*[16]byte)(p))[:], d.data[d.offset:])
			d.offset += 16
			return nil
		}, 16
	}
	switch t.Kind() {
	case reflect.Bool:
		return func(d *decodeState, p unsafe.Pointer) error {
			b, err := d.readByte()
			if err != nil {
				return err
			}
			if b > 1 {
				return d.errorf("invalid bool payload 0x%02X", b)
			}
			*(*bool)(p) = b == 1
			return nil
		}, 1
	case reflect.Uint8:
		return func(d *decodeState, p unsafe.Pointer) error {
			b, err := d.readByte()
			if err != nil {
				return err
			}
			*(*uint8)(p) = b
			return nil
		}, 1
	case reflect.Uint16:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(2); err != nil {
				return err
			}
			*(*uint16)(p) = binary.LittleEndian.Uint16(d.data[d.offset:])
			d.offset += 2
			return nil
		}, 2
	case reflect.Uint32:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(4); err != nil {
				return err
			}
			*(*uint32)(p) = binary.LittleEndian.Uint32(d.data[d.offset:])
			d.offset += 4
			return nil
		}, 4
	case reflect.Uint64:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(8); err != nil {
				return err
			}
			*(*uint64)(p) = binary.LittleEndian.Uint64(d.data[d.offset:])
			d.offset += 8
			return nil
		}, 8
	case reflect.Uint:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(8); err != nil {
				return err
			}
			value := binary.LittleEndian.Uint64(d.data[d.offset:])
			if uint64(uint(value)) != value {
				return d.errorf("uint64 value %d overflows uint", value)
			}
			*(*uint)(p) = uint(value)
			d.offset += 8
			return nil
		}, 8
	case reflect.Int8:
		return func(d *decodeState, p unsafe.Pointer) error {
			b, err := d.readByte()
			if err != nil {
				return err
			}
			*(*int8)(p) = int8(b)
			return nil
		}, 1
	case reflect.Int16:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(2); err != nil {
				return err
			}
			*(*int16)(p) = int16(binary.LittleEndian.Uint16(d.data[d.offset:]))
			d.offset += 2
			return nil
		}, 2
	case reflect.Int32:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(4); err != nil {
				return err
			}
			*(*int32)(p) = int32(binary.LittleEndian.Uint32(d.data[d.offset:]))
			d.offset += 4
			return nil
		}, 4
	case reflect.Int64:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(8); err != nil {
				return err
			}
			*(*int64)(p) = int64(binary.LittleEndian.Uint64(d.data[d.offset:]))
			d.offset += 8
			return nil
		}, 8
	case reflect.Int:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(8); err != nil {
				return err
			}
			value := int64(binary.LittleEndian.Uint64(d.data[d.offset:]))
			if int64(int(value)) != value {
				return d.errorf("int64 value %d overflows int", value)
			}
			*(*int)(p) = int(value)
			d.offset += 8
			return nil
		}, 8
	case reflect.Float32:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(4); err != nil {
				return err
			}
			bits := binary.LittleEndian.Uint32(d.data[d.offset:])
			if err := d.checkFloat32(bits); err != nil {
				return err
			}
			d.offset += 4
			*(*float32)(p) = math.Float32frombits(bits)
			return nil
		}, 4
	case reflect.Float64:
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.need(8); err != nil {
				return err
			}
			bits := binary.LittleEndian.Uint64(d.data[d.offset:])
			if err := d.checkFloat64(bits); err != nil {
				return err
			}
			d.offset += 8
			*(*float64)(p) = math.Float64frombits(bits)
			return nil
		}, 8
	case reflect.String:
		return func(d *decodeState, p unsafe.Pointer) error {
			s, err := d.readString()
			if err != nil {
				return err
			}
			*(*string)(p) = string(s)
			return nil
		}, 1
	case reflect.Pointer:
		elementType := t.Elem()
		inner := planFor(elementType)
		return func(d *decodeState, p unsafe.Pointer) error {
			if err := d.enter(); err != nil {
				return err
			}
			b, err := d.readByte()
			if err != nil {
				return err
			}
			switch b {
			case 0:
				*(*unsafe.Pointer)(p) = nil
				d.depth--
				return nil
			case 1:
				value := reflect.New(elementType)
				*(*unsafe.Pointer)(p) = value.UnsafePointer()
				if err := inner.payload(d, value.Elem()); err != nil {
					return err
				}
				d.depth--
				return nil
			default:
				return d.errorf("invalid option presence byte 0x%02X", b)
			}
		}, 1
	default:
		return nil, 0
	}
}

func buildDecodePayload(t reflect.Type, planFor decodePlanForFunc) (decodeFunc, int, error) {
	// Leaf types decode through the pointer path; every internal decode
	// target (New.Elem, MakeSlice elements, struct fields) is addressable.
	if at, minPayload := buildDecodePayloadAt(t, planFor); at != nil {
		return func(d *decodeState, v reflect.Value) error {
			return at(d, v.Addr().UnsafePointer())
		}, minPayload, nil
	}
	switch t.Kind() {
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return func(d *decodeState, v reflect.Value) error {
				n, err := d.readLength(d.options.MaxByteLength, "byte length")
				if err != nil {
					return err
				}
				if err := d.need(n); err != nil {
					return err
				}
				b := make([]byte, n)
				copy(b, d.data[d.offset:])
				v.SetBytes(b)
				d.offset += n
				return nil
			}, 1, nil
		}
		return buildDecodeSlicePayload(t, planFor), 1, nil
	case reflect.Array:
		return buildDecodeFixedArrayPayload(t, planFor), 1, nil
	case reflect.Map:
		fn, err := buildDecodeMapPayload(t, planFor)
		return fn, 1, err
	case reflect.Struct:
		fn, err := buildDecodeStructPayload(t, planFor)
		return fn, 1, err
	default:
		return nil, 0, encodeErrorf("sef: unsupported type %s", t)
	}
}

func buildDecodeSlicePayload(t reflect.Type, planFor decodePlanForFunc) decodeFunc {
	elementType := t.Elem()
	if bulkCopyable(elementType) {
		size := int(elementType.Size())
		return func(d *decodeState, v reflect.Value) error {
			count, err := d.readLength(d.options.MaxElements, "element count")
			if err != nil {
				return err
			}
			if err := d.chargeElements(count); err != nil {
				return err
			}
			if count > (len(d.data)-d.offset)/size {
				return d.errorf("truncated: %d elements cannot fit in %d remaining bytes", count, len(d.data)-d.offset)
			}
			if err := d.enter(); err != nil {
				return err
			}
			total := count * size
			s := reflect.MakeSlice(t, count, count)
			if count > 0 {
				copy(unsafe.Slice((*byte)(s.UnsafePointer()), total), d.data[d.offset:])
			}
			d.offset += total
			d.depth--
			v.Set(s)
			return nil
		}
	}
	switch elementType.Kind() {
	case reflect.Float32:
		return func(d *decodeState, v reflect.Value) error {
			count, err := d.readLength(d.options.MaxElements, "element count")
			if err != nil {
				return err
			}
			if err := d.chargeElements(count); err != nil {
				return err
			}
			if count > (len(d.data)-d.offset)/4 {
				return d.errorf("truncated: %d elements cannot fit in %d remaining bytes", count, len(d.data)-d.offset)
			}
			if err := d.enter(); err != nil {
				return err
			}
			s := reflect.MakeSlice(t, count, count)
			out := unsafe.Slice((*float32)(s.UnsafePointer()), count)
			for i := range out {
				bits := binary.LittleEndian.Uint32(d.data[d.offset:])
				if err := d.checkFloat32(bits); err != nil {
					return err
				}
				d.offset += 4
				out[i] = math.Float32frombits(bits)
			}
			d.depth--
			v.Set(s)
			return nil
		}
	case reflect.Float64:
		return func(d *decodeState, v reflect.Value) error {
			count, err := d.readLength(d.options.MaxElements, "element count")
			if err != nil {
				return err
			}
			if err := d.chargeElements(count); err != nil {
				return err
			}
			if count > (len(d.data)-d.offset)/8 {
				return d.errorf("truncated: %d elements cannot fit in %d remaining bytes", count, len(d.data)-d.offset)
			}
			if err := d.enter(); err != nil {
				return err
			}
			s := reflect.MakeSlice(t, count, count)
			out := unsafe.Slice((*float64)(s.UnsafePointer()), count)
			for i := range out {
				bits := binary.LittleEndian.Uint64(d.data[d.offset:])
				if err := d.checkFloat64(bits); err != nil {
					return err
				}
				d.offset += 8
				out[i] = math.Float64frombits(bits)
			}
			d.depth--
			v.Set(s)
			return nil
		}
	case reflect.String:
		return func(d *decodeState, v reflect.Value) error {
			count, err := d.readLength(d.options.MaxElements, "element count")
			if err != nil {
				return err
			}
			if err := d.chargeElements(count); err != nil {
				return err
			}
			if count > len(d.data)-d.offset {
				return d.errorf("truncated: %d elements cannot fit in %d remaining bytes", count, len(d.data)-d.offset)
			}
			if err := d.enter(); err != nil {
				return err
			}
			// First pass validates every string and totals their bytes. Small
			// arrays use one shared backing allocation; large totals copy each
			// string separately so retaining one does not pin all string data.
			start := d.offset
			total := 0
			for range count {
				s, err := d.readString()
				if err != nil {
					return err
				}
				total += len(s)
			}
			s := reflect.MakeSlice(t, count, count)
			out := unsafe.Slice((*string)(s.UnsafePointer()), count)
			d.offset = start
			if total <= maxSharedStringBytes {
				backing := make([]byte, 0, total)
				for i := range out {
					n, err := d.readLength(d.options.MaxByteLength, "byte length")
					if err != nil {
						return err
					}
					if n > 0 {
						pos := len(backing)
						backing = append(backing, d.data[d.offset:d.offset+n]...)
						d.offset += n
						out[i] = unsafe.String(&backing[pos], n)
					}
				}
			} else {
				for i := range out {
					n, err := d.readLength(d.options.MaxByteLength, "byte length")
					if err != nil {
						return err
					}
					out[i] = string(d.data[d.offset : d.offset+n])
					d.offset += n
				}
			}
			d.depth--
			v.Set(s)
			return nil
		}
	default:
		// Fall through to the generic element decoder.
	}
	// Leaf element types decode through the pointer path, stepping by element
	// size instead of materializing a reflect.Value per element.
	if at, minPayload := buildDecodePayloadAt(elementType, planFor); at != nil {
		size := elementType.Size()
		return func(d *decodeState, v reflect.Value) error {
			count, err := d.readLength(d.options.MaxElements, "element count")
			if err != nil {
				return err
			}
			if err := d.chargeElements(count); err != nil {
				return err
			}
			if count*max(minPayload, 1) > len(d.data)-d.offset {
				return d.errorf("truncated: %d elements cannot fit in %d remaining bytes", count, len(d.data)-d.offset)
			}
			if err := d.enter(); err != nil {
				return err
			}
			s := reflect.MakeSlice(t, count, count)
			p := s.UnsafePointer()
			for i := range count {
				if err := at(d, unsafe.Add(p, uintptr(i)*size)); err != nil {
					return err
				}
			}
			d.depth--
			v.Set(s)
			return nil
		}
	}
	elem := planFor(elementType)
	return func(d *decodeState, v reflect.Value) error {
		count, err := d.readLength(d.options.MaxElements, "element count")
		if err != nil {
			return err
		}
		if err := d.chargeElements(count); err != nil {
			return err
		}
		// Every element occupies at least minPayload bytes, so a count the
		// remaining input cannot hold is truncation — checked before the
		// allocation so it is never driven by the count alone (RFC §11.1).
		if count > (len(d.data)-d.offset)/max(elem.minPayload, 1) {
			return d.errorf("truncated: %d elements cannot fit in %d remaining bytes", count, len(d.data)-d.offset)
		}
		if err := d.enter(); err != nil {
			return err
		}
		elementSize := elementType.Size()
		if elementSize == 0 || uint64(count) <= uint64(maxSlicePreallocationBytes)/uint64(elementSize) {
			s := reflect.MakeSlice(t, count, count)
			for i := range count {
				if err := elem.payload(d, s.Index(i)); err != nil {
					return err
				}
			}
			d.depth--
			v.Set(s)
			return nil
		}
		s := reflect.MakeSlice(t, 0, 0)
		for range count {
			s = reflect.Append(s, reflect.Zero(elementType))
			if err := elem.payload(d, s.Index(s.Len()-1)); err != nil {
				return err
			}
		}
		d.depth--
		v.Set(s)
		return nil
	}
}

func buildDecodeFixedArrayPayload(t reflect.Type, planFor decodePlanForFunc) decodeFunc {
	n := t.Len()
	if t.Elem().Kind() == reflect.Uint8 {
		return func(d *decodeState, v reflect.Value) error {
			length, err := d.readLength(d.options.MaxByteLength, "byte length")
			if err != nil {
				return err
			}
			if length != n {
				return d.errorf("bytes value of length %d does not fit %s", length, t)
			}
			if err := d.need(n); err != nil {
				return err
			}
			reflect.Copy(v, reflect.ValueOf(d.data[d.offset:d.offset+n]))
			d.offset += n
			return nil
		}
	}
	elem := planFor(t.Elem())
	return func(d *decodeState, v reflect.Value) error {
		count, err := d.readLength(d.options.MaxElements, "element count")
		if err != nil {
			return err
		}
		if err := d.chargeElements(count); err != nil {
			return err
		}
		if count != n {
			return d.errorf("array of %d elements does not fit %s", count, t)
		}
		if err := d.enter(); err != nil {
			return err
		}
		for i := range n {
			if err := elem.payload(d, v.Index(i)); err != nil {
				return err
			}
		}
		d.depth--
		return nil
	}
}

func buildDecodeMapPayload(t reflect.Type, planFor decodePlanForFunc) (decodeFunc, error) {
	keyType := t.Key()
	if err := validMapKeyType(keyType); err != nil {
		return nil, err
	}
	keyPlan := planFor(keyType)
	valuePlan := planFor(t.Elem())
	elementType := t.Elem()
	anyKeys := keyType.Kind() == reflect.Interface
	// Leaf key and value types decode straight into the reused temporaries
	// through their stable addresses, skipping the full-plan reflect wrapper
	// on every entry.
	keyAt, _ := buildDecodePayloadAt(keyType, planFor)
	valueAt, _ := buildDecodePayloadAt(elementType, planFor)
	var keyHead, valueHead []byte
	if keyAt != nil {
		if h, err := descriptorFor(keyType); err == nil {
			keyHead = h
		} else {
			keyAt = nil
		}
	}
	if valueAt != nil {
		if h, err := descriptorFor(elementType); err == nil {
			valueHead = h
		} else {
			valueAt = nil
		}
	}
	keyDescriptorDepth := len(keyHead) - 1
	valueDescriptorDepth := len(valueHead) - 1
	return func(d *decodeState, v reflect.Value) error {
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
		m := reflect.MakeMapWithSize(t, min(count, (len(d.data)-d.offset)/2+1))
		// SetMapIndex copies key and value into the map, so one pair of
		// temporaries serves every entry.
		key := reflect.New(keyType).Elem()
		value := reflect.New(elementType).Elem()
		keyPointer, valuePointer := key.Addr().UnsafePointer(), value.Addr().UnsafePointer()
		var previous []byte
		for range count {
			if d.offset >= len(d.data) {
				return d.errorf("truncated")
			}
			if b := d.data[d.offset]; !scalarKeyType(b) {
				return d.errorf("type 0x%02X is not a valid map key type", b)
			}
			keyStart := d.offset
			if anyKeys {
				decoded, err := d.decodeAnyMapKey()
				if err != nil {
					return err
				}
				key.Set(reflect.ValueOf(decoded))
			} else if keyAt != nil {
				if keyDescriptorDepth > d.options.MaxDepth {
					return d.errorf("descriptor nesting exceeds depth limit %d", d.options.MaxDepth)
				}
				if !bytes.HasPrefix(d.data[d.offset:], keyHead) {
					return d.errorf("wire type does not match target %s (expected type bytes % X)", keyType, keyHead)
				}
				d.offset += len(keyHead)
				if err := keyAt(d, keyPointer); err != nil {
					return err
				}
			} else if err := keyPlan.full(d, key); err != nil {
				return err
			}
			keyBytes := d.data[keyStart:d.offset]
			if err := d.checkKeyOrder(previous, keyBytes); err != nil {
				return err
			}
			previous = keyBytes
			if valueAt != nil {
				if valueDescriptorDepth > d.options.MaxDepth {
					return d.errorf("descriptor nesting exceeds depth limit %d", d.options.MaxDepth)
				}
				if !bytes.HasPrefix(d.data[d.offset:], valueHead) {
					return d.errorf("wire type does not match target %s (expected type bytes % X)", elementType, valueHead)
				}
				d.offset += len(valueHead)
				if err := valueAt(d, valuePointer); err != nil {
					return err
				}
			} else if err := valuePlan.full(d, value); err != nil {
				return err
			}
			m.SetMapIndex(key, value)
		}
		d.depth--
		v.Set(m)
		return nil
	}, nil
}

type decodeField struct {
	display string
	key     []byte
	// prefix is the field's key plus its type head — the exact bytes a
	// message with this schema and no unknown keys carries. Empty when the
	// field type has no static head (any, Raw).
	prefix          []byte
	descriptorDepth int
	offset          uintptr
	steps           []structFieldStep
	hasPointer      bool
	// at decodes the field payload at its address; full additionally checks
	// the type head (or reads the descriptor itself for headless types).
	at   decodePointerFunc
	full decodePointerFunc
}

func (f *decodeField) pointer(base unsafe.Pointer) unsafe.Pointer {
	if !f.hasPointer {
		return unsafe.Add(base, f.offset)
	}
	for _, step := range f.steps {
		base = unsafe.Add(base, step.offset)
		if !step.pointer {
			continue
		}
		if *(*unsafe.Pointer)(base) == nil {
			*(*unsafe.Pointer)(base) = reflect.New(step.typ.Elem()).UnsafePointer()
		}
		base = *(*unsafe.Pointer)(base)
	}
	return base
}

func buildDecodeStructPayload(t reflect.Type, planFor decodePlanForFunc) (decodeFunc, error) {
	fields, err := structFields(t)
	if err != nil {
		return nil, err
	}
	decodeFields := make([]decodeField, len(fields))
	canFast := true
	for i, field := range fields {
		fieldType := field.steps[len(field.steps)-1].typ
		plan := planFor(fieldType)
		at, _ := buildDecodePayloadAt(fieldType, planFor)
		if at == nil {
			at = func(d *decodeState, p unsafe.Pointer) error {
				return plan.payload(d, reflect.NewAt(fieldType, p).Elem())
			}
		}
		decodeFields[i] = decodeField{
			display:         field.display,
			key:             field.key,
			descriptorDepth: len(plan.head) - 1,
			steps:           field.steps,
			at:              at,
		}
		for _, step := range field.steps {
			decodeFields[i].offset += step.offset
			decodeFields[i].hasPointer = decodeFields[i].hasPointer || step.pointer
		}
		if plan.head == nil {
			canFast = false
			decodeFields[i].full = func(d *decodeState, p unsafe.Pointer) error {
				return plan.full(d, reflect.NewAt(fieldType, p).Elem())
			}
			continue
		}
		head, err := descriptorFor(fieldType)
		if err != nil {
			return nil, err
		}
		decodeFields[i].prefix = append(append([]byte(nil), field.key...), head...)
		decodeFields[i].full = func(d *decodeState, p unsafe.Pointer) error {
			if decodeFields[i].descriptorDepth > d.options.MaxDepth {
				return d.errorf("descriptor nesting exceeds depth limit %d", d.options.MaxDepth)
			}
			if !bytes.HasPrefix(d.data[d.offset:], head) {
				return d.errorf("wire type does not match target %s (expected type bytes % X)", fieldType, head)
			}
			d.offset += len(head)
			return at(d, p)
		}
	}
	// Linear merge (RFC §9.1): wire keys and schema keys are both in canonical
	// order, so one forward scan classifies every key as matched, unknown
	// (skip or reject), or evidence of a missing schema field.
	return func(d *decodeState, v reflect.Value) error {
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
		base := v.Addr().UnsafePointer()
		// Fast path: a message with exactly the schema's fields matches each
		// precomputed key+head prefix in order, which also proves key
		// validity, ordering, and uniqueness. Any mismatch rewinds to the
		// general merge, which re-decodes already-written fields identically.
		if canFast && count == len(decodeFields) {
			start := d.offset
			totalElements := d.totalElements
			matched := true
			for i := range decodeFields {
				field := &decodeFields[i]
				if field.descriptorDepth > d.options.MaxDepth {
					return d.errorf("descriptor nesting exceeds depth limit %d", d.options.MaxDepth)
				}
				if !bytes.HasPrefix(d.data[d.offset:], field.prefix) {
					matched = false
					d.offset = start
					d.totalElements = totalElements
					break
				}
				d.offset += len(field.prefix)
				if err := field.at(d, field.pointer(base)); err != nil {
					return err
				}
			}
			if matched {
				d.depth--
				return nil
			}
		}
		fieldIndex := 0
		var previous []byte
		for range count {
			key, err := d.readMapKey(previous)
			if err != nil {
				return err
			}
			previous = key
			for fieldIndex < len(decodeFields) && bytes.Compare(decodeFields[fieldIndex].key, key) < 0 {
				return d.errorf("missing field %s", decodeFields[fieldIndex].display)
			}
			if fieldIndex < len(decodeFields) && bytes.Equal(decodeFields[fieldIndex].key, key) {
				field := &decodeFields[fieldIndex]
				fieldIndex++
				if err := field.full(d, field.pointer(base)); err != nil {
					return err
				}
			} else {
				if d.options.RejectUnknownKeys {
					if display := displayMapKey(key); display != "" {
						return d.errorf("unknown map key %s for %s", display, t)
					}
					return d.errorf("unknown map key for %s", t)
				}
				if err := d.skipValue(); err != nil {
					return err
				}
			}
		}
		if fieldIndex < len(decodeFields) {
			return d.errorf("missing field %s", decodeFields[fieldIndex].display)
		}
		d.depth--
		return nil
	}, nil
}
