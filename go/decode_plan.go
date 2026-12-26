package sef

import (
	"bytes"
	"encoding/binary"
	"math"
	"reflect"
	"unsafe"
)

const (
	maxArrayBytesKeyLength     = 32
	maxDynamicDecodePlans      = 64
	maxSlicePreallocationBytes = 1 << 20
	maxSharedStringBytes       = 1 << 20
	maxSharedBytes             = 1 << 20
)

type decodeFunc func(d *decodeState, v reflect.Value) error

// decodePlan uses the smallest possible payload size to bound preallocation (RFC §11.1).
type decodePlan struct {
	head          []byte
	payload, full struct {
		value decodeFunc
		at    decodePointerFunc
	}

	minPayload int
	err        error
}

func (p *decodePlan) fail(err error) {
	p.err = err
	p.minPayload = 1
	fn := func(*decodeState, reflect.Value) error { return err }
	p.payload.value, p.full.value = fn, fn
}

type decodePlanForFunc func(reflect.Type) *decodePlan

func (planner *Planner) decodePlanFor(t reflect.Type) *decodePlan {
	return planner.decodePlans.For(t, planner.buildDecodePlan, func(p *decodePlan) bool { return p.err != nil })
}

func (planner *Planner) decodePlanLocked(t reflect.Type) *decodePlan {
	return planner.decodePlans.locked(t, planner.buildDecodePlan)
}

func (planner *Planner) dynamicDecodePlanFor(t reflect.Type) *decodePlan {
	return planner.dynamicDecodePlans.For(t, planner.buildDynamicDecodePlan)
}

func (planner *Planner) dynamicDecodePlanLocked(t reflect.Type) *decodePlan {
	return planner.dynamicDecodePlans.locked(t, planner.buildDynamicDecodePlan)
}

func decodeAnyInto(d *decodeState, v reflect.Value) error {
	a, err := d.decodeAny(false)
	if err != nil {
		return err
	}

	v.Set(reflect.ValueOf(a))
	return nil
}

// decodeAny uses comparable [N]byte or BytesKey values for bytes keys in map[any]any.
func (d *decodeState) decodeAny(mapKey bool) (any, error) {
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
		b, err := d.readBytes()
		if err != nil {
			return nil, err
		}
		if len(b) <= maxArrayBytesKeyLength {
			array := reflect.New(reflect.ArrayOf(len(b), byteType)).Elem()
			reflect.Copy(array, reflect.ValueOf(b))
			return array.Interface(), nil
		}
		return BytesKey{data: string(b)}, nil
	}

	plan := d.options.Planner.dynamicDecodePlanFor(t)
	if plan.err != nil {
		return nil, plan.err
	}

	v := reflect.New(t).Elem()
	if err := plan.payload.value(d, v); err != nil {
		return nil, err
	}
	return v.Interface(), nil
}

func buildDynamicUnionDecodePlan(p *decodePlan) {
	p.head = []byte{typeUnion}
	p.minPayload = 4
	p.payload.value = func(d *decodeState, v reflect.Value) error {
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

		value, err := d.decodeAny(false)
		if err != nil {
			return err
		}
		d.depth--

		v.Field(0).SetString(string(name))
		v.Field(1).Set(reflect.ValueOf(value))
		return nil
	}

	p.full.value = func(d *decodeState, v reflect.Value) error {
		if d.offset >= len(d.data) || d.data[d.offset] != typeUnion {
			return d.errorf("wire type does not match target %s (expected type bytes % X)", unionGoType, p.head)
		}
		d.offset++
		return p.payload.value(d, v)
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
	p.payload.value = func(d *decodeState, v reflect.Value) error {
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
		if err := entry.plan.full.value(d, value); err != nil {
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

	p.full.value = func(d *decodeState, v reflect.Value) error {
		if d.offset >= len(d.data) || d.data[d.offset] != typeUnion {
			return d.errorf("wire type does not match target %s (expected type bytes % X)", t, p.head)
		}
		d.offset++
		return p.payload.value(d, v)
	}
}

func (planner *Planner) buildDecodePlan(p *decodePlan, t reflect.Type) {
	planner.buildDecodePlanWith(p, t, planner.decodePlanLocked)
}

func (planner *Planner) buildDynamicDecodePlan(p *decodePlan, t reflect.Type) {
	planner.buildDecodePlanWith(p, t, planner.dynamicDecodePlanLocked)
}

func (planner *Planner) buildDecodePlanWith(p *decodePlan, t reflect.Type, planFor decodePlanForFunc) {
	defer func() {
		if p.head != nil && p.err == nil && p.payload.at == nil {
			p.payload.at = func(d *decodeState, ptr unsafe.Pointer) error {
				return p.payload.value(d, reflect.NewAt(t, ptr).Elem())
			}
		}
		if p.full.at == nil {
			p.full.at = func(d *decodeState, ptr unsafe.Pointer) error { return p.full.value(d, reflect.NewAt(t, ptr).Elem()) }
		}
	}()

	if t.Kind() == reflect.Interface && t.NumMethod() != 0 {
		buildRegisteredUnionDecodePlan(p, t, planFor)
		return
	}
	if t.Implements(unmarshalerType) || (t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(unmarshalerType)) {
		p.full.value = func(d *decodeState, v reflect.Value) error {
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
			if err := unmarshalerValue.Interface().(Unmarshaler).UnmarshalSEF(d.data[start:d.offset:d.offset]); err != nil { //nolint:errcheck // Method-set check above proves this assertion.
				return &DecodeError{Offset: start, Message: err.Error()}
			}
			return nil
		}
		p.payload.value = func(*decodeState, reflect.Value) error {
			return encodeErrorf("sef: custom SEF type %s cannot appear under a type descriptor", t)
		}
		p.minPayload = 2
		return
	}
	if t == rawType {
		p.full.at, p.minPayload = buildDecodePayloadAt(t, planFor)
		p.full.value = func(d *decodeState, v reflect.Value) error { return p.full.at(d, v.Addr().UnsafePointer()) }
		p.payload.value = func(*decodeState, reflect.Value) error {
			return encodeErrorf("sef: Raw cannot appear under a type descriptor")
		}
		return
	}
	if t == unionGoType {
		buildDynamicUnionDecodePlan(p)
		return
	}
	if t.Kind() == reflect.Interface {
		// Behind the `any` descriptor an element is a full value.
		p.payload.value, p.full.value = decodeAnyInto, decodeAnyInto
		p.minPayload = 2
		return
	}

	head, err := planner.descriptorFor(t)
	if err != nil {
		p.fail(err)
		return
	}

	p.head = head
	p.payload.at, p.minPayload = buildDecodePayloadAt(t, planFor)
	if p.payload.at == nil {
		p.minPayload = 1
		if t.Kind() == reflect.Struct {
			p.payload.at, err = buildDecodeStructPayload(t, planFor)
		} else {
			p.payload.value, err = buildDecodePayload(t, planFor)
		}
		if err != nil {
			p.fail(err)
			return
		}
	}
	if p.payload.at != nil {
		p.payload.value = func(d *decodeState, v reflect.Value) error { return p.payload.at(d, v.Addr().UnsafePointer()) }
	}

	descriptorDepth := len(head) - 1
	p.full.value = func(d *decodeState, v reflect.Value) error { return p.full.at(d, v.Addr().UnsafePointer()) }
	p.full.at = func(d *decodeState, ptr unsafe.Pointer) error {
		if err := d.takeHead(head, descriptorDepth, t); err != nil {
			return err
		}
		return p.payload.at(d, ptr)
	}
}

func (d *decodeState) takeHead(head []byte, depth int, t reflect.Type) error {
	if depth > d.options.MaxDepth {
		return d.errorf("descriptor nesting exceeds depth limit %d", d.options.MaxDepth)
	}
	if !bytes.HasPrefix(d.data[d.offset:], head) {
		return d.errorf("wire type does not match target %s (expected type bytes % X)", t, head)
	}
	d.offset += len(head)
	return nil
}

type decodePointerFunc func(d *decodeState, p unsafe.Pointer) error

func decodeScalarAt[T any](read func(*decodeState) (T, error)) decodePointerFunc {
	return func(d *decodeState, ptr unsafe.Pointer) error {
		value, err := read(d)
		if err != nil {
			return err
		}
		*(*T)(ptr) = value
		return nil
	}
}

// buildDecodePayloadAt must store through typed pointers so the compiler emits GC write barriers.
func buildDecodePayloadAt(t reflect.Type, planFor decodePlanForFunc) (decodePointerFunc, int) {
	switch t {
	case rawType:
		return func(d *decodeState, p unsafe.Pointer) error {
			start := d.offset
			if err := d.skipValue(); err != nil {
				return err
			}
			*(*Raw)(p) = d.materializeBytes(d.data[start:d.offset:d.offset])
			return nil
		}, 2
	case bytesKeyType:
		return func(d *decodeState, p unsafe.Pointer) error {
			b, err := d.readBytes()
			if err != nil {
				return err
			}
			*(*BytesKey)(p) = BytesKey{data: string(b)}
			return nil
		}, 1
	case timeType:
		return decodeScalarAt((*decodeState).decodeTimestamp), 12
	case durationType:
		return decodeScalarAt((*decodeState).decodeDuration), 8
	case uuidType:
		return decodeScalarAt((*decodeState).decodeUUID), 16
	}

	switch t.Kind() {
	case reflect.Bool:
		return decodeScalarAt((*decodeState).decodeBool), 1
	case reflect.Uint8:
		return decodeScalarAt((*decodeState).readByte), 1
	case reflect.Uint16:
		return decodeScalarAt((*decodeState).decodeUint16), 2
	case reflect.Uint32:
		return decodeScalarAt((*decodeState).decodeUint32), 4
	case reflect.Uint64:
		return decodeScalarAt((*decodeState).decodeUint64), 8
	case reflect.Uint:
		return decodeScalarAt((*decodeState).decodeUint), 8
	case reflect.Int8:
		return decodeScalarAt((*decodeState).decodeInt8), 1
	case reflect.Int16:
		return decodeScalarAt((*decodeState).decodeInt16), 2
	case reflect.Int32:
		return decodeScalarAt((*decodeState).decodeInt32), 4
	case reflect.Int64:
		return decodeScalarAt((*decodeState).decodeInt64), 8
	case reflect.Int:
		return decodeScalarAt((*decodeState).decodeInt), 8
	case reflect.Float32:
		return decodeScalarAt((*decodeState).decodeFloat32), 4
	case reflect.Float64:
		return decodeScalarAt((*decodeState).decodeFloat64), 8
	case reflect.String:
		return decodeScalarAt((*decodeState).decodeString), 1
	case reflect.Slice:
		switch t.Elem().Kind() {
		case reflect.Uint8:
			return decodeScalarAt((*decodeState).decodeBytes), 1
		case reflect.String:
			return decodeStrings, 1
		case reflect.Slice:
			if t.Elem().Elem().Kind() == reflect.Uint8 {
				return decodeByteSlices, 1
			}
		default:
		}
		return nil, 0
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
				if err := inner.payload.value(d, value.Elem()); err != nil {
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

func buildDecodePayload(t reflect.Type, planFor decodePlanForFunc) (decodeFunc, error) {
	switch t.Kind() {
	case reflect.Slice:
		return buildDecodeSlicePayload(t, planFor), nil
	case reflect.Array:
		return buildDecodeFixedArrayPayload(t, planFor), nil
	case reflect.Map:
		return buildDecodeMapPayload(t, planFor)
	default:
		return nil, encodeErrorf("sef: unsupported type %s", t)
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
	default:
	}

	// Nested slices still need the preallocation bound below.
	if at, minPayload := buildDecodePayloadAt(elementType, planFor); at != nil && elementType.Kind() != reflect.Slice {
		size := elementType.Size()
		return func(d *decodeState, v reflect.Value) error {
			count, err := d.readLength(d.options.MaxElements, "element count")
			if err != nil {
				return err
			}
			if err := d.chargeElements(count); err != nil {
				return err
			}
			if count > (len(d.data)-d.offset)/max(minPayload, 1) {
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
		// Check the minimum wire size before letting an untrusted count drive allocation (RFC §11.1).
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
				if err := elem.payload.value(d, s.Index(i)); err != nil {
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
			if err := elem.payload.value(d, s.Index(s.Len()-1)); err != nil {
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

			copy(v.Bytes(), d.data[d.offset:d.offset+n])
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
			if err := elem.payload.value(d, v.Index(i)); err != nil {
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

	// Stable temporary addresses let static heads bypass reflection on each entry.
	keyAt, valueAt := keyPlan.payload.at, valuePlan.payload.at
	keyHead, valueHead := keyPlan.head, valuePlan.head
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
		// SetMapIndex copies each entry, so the same temporaries can serve the whole map.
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
				decoded, err := d.decodeAny(true)
				if err != nil {
					return err
				}
				key.Set(reflect.ValueOf(decoded))
			} else if keyAt != nil {
				if err := d.takeHead(keyHead, keyDescriptorDepth, keyType); err != nil {
					return err
				}
				if err := keyAt(d, keyPointer); err != nil {
					return err
				}
			} else if err := keyPlan.full.value(d, key); err != nil {
				return err
			}
			keyBytes := d.data[keyStart:d.offset]
			if err := d.checkKeyOrder(previous, keyBytes); err != nil {
				return err
			}
			previous = keyBytes

			// SetMapIndex does not copy pointees, so reusing an embedded pointer or hook receiver would mutate the previous entry.
			value.SetZero()
			if valueAt != nil {
				if err := d.takeHead(valueHead, valueDescriptorDepth, elementType); err != nil {
					return err
				}
				if err := valueAt(d, valuePointer); err != nil {
					return err
				}
			} else if err := valuePlan.full.value(d, value); err != nil {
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
	// prefix combines the key and static head, or stays empty for headless fields.
	prefix          []byte
	descriptorDepth int

	offset uintptr
	steps  []structFieldStep // Only needed for paths through embedded pointers.

	// full checks the head as well as decoding the payload.
	at   decodePointerFunc
	full decodePointerFunc
}

func (f *decodeField) pointer(base unsafe.Pointer) unsafe.Pointer {
	if f.steps == nil {
		return unsafe.Add(base, f.offset)
	}
	return f.embeddedPointer(base)
}

func (f *decodeField) embeddedPointer(base unsafe.Pointer) unsafe.Pointer {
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

func buildDecodeStructPayload(t reflect.Type, planFor decodePlanForFunc) (decodePointerFunc, error) {
	fields, err := structFields(t)
	if err != nil {
		return nil, err
	}

	decodeFields := make([]decodeField, len(fields))
	canFast := true
	for i, field := range fields {
		fieldType := field.steps[len(field.steps)-1].typ
		plan := planFor(fieldType)
		if plan.err != nil {
			return nil, plan.err
		}

		full := plan.full.at
		if full == nil {
			// Recursive plans may still be under construction.
			full = func(d *decodeState, ptr unsafe.Pointer) error { return plan.full.at(d, ptr) }
		}
		decodeFields[i] = decodeField{
			display:         field.display,
			key:             field.key,
			descriptorDepth: len(plan.head) - 1,
			at:              plan.payload.at,
			full:            full,
		}

		for _, step := range field.steps {
			if step.pointer {
				decodeFields[i].steps = field.steps
				break
			}
			decodeFields[i].offset += step.offset
		}

		if plan.head == nil || plan.payload.at == nil {
			canFast = false
			continue
		}
		decodeFields[i].prefix = append(append([]byte(nil), field.key...), plan.head...)
	}

	// Canonical wire and schema key order lets one forward scan detect missing and unknown fields (RFC §9.1).
	return func(d *decodeState, base unsafe.Pointer) error {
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

		// Matching every key and head in order proves key validity and uniqueness; a mismatch requires replay from the start.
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
			if fieldIndex < len(decodeFields) && bytes.Compare(decodeFields[fieldIndex].key, key) < 0 {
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

func (d *decodeState) materializeBytes(b []byte) []byte {
	if len(b) == 0 {
		return []byte{}
	}
	if d.options.AliasBytes {
		return b
	}

	out := make([]byte, len(b))
	copy(out, b)
	return out
}

func (d *decodeState) readBytes() ([]byte, error) {
	n, err := d.readLength(d.options.MaxByteLength, "byte length")
	if err != nil {
		return nil, err
	}
	if err := d.need(n); err != nil {
		return nil, err
	}
	return d.takeBytes(n), nil
}

// takeBytes consumes a previously validated length without exposing later bytes.
func (d *decodeState) takeBytes(n int) []byte {
	start := d.offset
	d.offset += n
	return d.data[start:d.offset:d.offset]
}

func (d *decodeState) beginVariableSlice() (int, error) {
	count, err := d.readLength(d.options.MaxElements, "element count")
	if err != nil {
		return 0, err
	}
	if err := d.chargeElements(count); err != nil {
		return 0, err
	}
	if count > len(d.data)-d.offset {
		return 0, d.errorf("truncated: %d elements cannot fit in %d remaining bytes", count, len(d.data)-d.offset)
	}
	if err := d.enter(); err != nil {
		return 0, err
	}
	return count, nil
}

func decodeStrings(d *decodeState, ptr unsafe.Pointer) error {
	count, err := d.beginVariableSlice()
	if err != nil {
		return err
	}

	// Validate lengths and UTF-8 before allocating because the second pass replays only lengths.
	start, total := d.offset, 0
	for range count {
		b, err := d.readString()
		if err != nil {
			return err
		}
		total += len(b)
	}

	d.offset = start
	var backing []byte
	// Large totals copy separately so one retained string does not pin the rest.
	if total <= maxSharedStringBytes {
		backing = make([]byte, total)
	}

	out := make([]string, count)
	for i := range out {
		length, ok := d.readVLQByte()
		if !ok {
			length, err = d.readVLQMulti()
			if err != nil {
				return err
			}
		}
		b := d.takeBytes(int(length))
		n := len(b)
		if backing == nil {
			out[i] = string(b)
		} else if n > 0 {
			copy(backing, b)
			out[i] = unsafe.String(&backing[0], n)
			backing = backing[n:]
		}
	}

	d.depth--
	*(*[]string)(ptr) = out
	return nil
}

func decodeByteSlices(d *decodeState, ptr unsafe.Pointer) error {
	count, err := d.beginVariableSlice()
	if err != nil {
		return err
	}

	// Validate every length before allocating the slice headers in either mode.
	start, total := d.offset, 0
	for range count {
		b, err := d.readBytes()
		if err != nil {
			return err
		}
		total += len(b)
	}

	d.offset = start
	var backing []byte
	if !d.options.AliasBytes && total <= maxSharedBytes {
		backing = make([]byte, total)
	}

	out := make([][]byte, count)
	for i := range out {
		length, ok := d.readVLQByte()
		if !ok {
			length, err = d.readVLQMulti()
			if err != nil {
				return err
			}
		}
		b := d.takeBytes(int(length))
		n := len(b)
		switch {
		case n == 0:
			out[i] = []byte{}
		case d.options.AliasBytes:
			out[i] = b
		case backing != nil:
			out[i] = backing[:n:n]
			copy(out[i], b)
			backing = backing[n:]
		default:
			out[i] = d.materializeBytes(b)
		}
	}

	d.depth--
	*(*[][]byte)(ptr) = out
	return nil
}
