package sef

import (
	"reflect"
	"sync"
	"time"
	"uuid"

	googleuuid "github.com/google/uuid"
)

// Type byte registry (RFC §3.5).
const (
	typeBool   byte = 0x01
	typeAny    byte = 0x02
	typeOption byte = 0x03

	typeUint8  byte = 0x10
	typeUint16 byte = 0x11
	typeUint32 byte = 0x12
	typeUint64 byte = 0x13

	typeInt8  byte = 0x18
	typeInt16 byte = 0x19
	typeInt32 byte = 0x1A
	typeInt64 byte = 0x1B

	typeFloat32 byte = 0x20
	typeFloat64 byte = 0x21

	typeBytes  byte = 0x30
	typeString byte = 0x31

	typeArray byte = 0x40
	typeMap   byte = 0x41
	typeUnion byte = 0x42

	typeTimestamp byte = 0xC0
	typeDuration  byte = 0xC1
	typeUUID      byte = 0xC2
)

// Float canonicalization bit patterns (RFC §4.5.1): negative zero must be
// encoded as positive zero, and every NaN as the single canonical quiet NaN.
const (
	negZeroBits32  = 0x80000000
	exponentMask32 = 0x7F800000
	mantissaMask32 = 0x007FFFFF
	canonicalNaN32 = 0x7FC00000

	negZeroBits64  = 0x8000000000000000
	exponentMask64 = 0x7FF0000000000000
	mantissaMask64 = 0x000FFFFFFFFFFFFF
	canonicalNaN64 = 0x7FF8000000000000
)

var (
	timeType        = reflect.TypeFor[time.Time]()
	durationType    = reflect.TypeFor[time.Duration]()
	uuidType        = reflect.TypeFor[uuid.UUID]()
	googleUUIDType  = reflect.TypeFor[googleuuid.UUID]()
	rawType         = reflect.TypeFor[Raw]()
	unionGoType     = reflect.TypeFor[Union]()
	bytesKeyType    = reflect.TypeFor[BytesKey]()
	anyType         = reflect.TypeFor[any]()
	byteType        = reflect.TypeFor[byte]()
	marshalerType   = reflect.TypeFor[Marshaler]()
	unmarshalerType = reflect.TypeFor[Unmarshaler]()
)

// scalarKeyType reports whether a type byte is permitted as a map key (RFC §4.9.1).
func scalarKeyType(b byte) bool {
	return b == typeBool || (b >= typeUint8 && b <= typeUint64) || (b >= typeInt8 && b <= typeInt64) ||
		b == typeBytes || b == typeString
}

// validMapKeyType checks that a Go map key type maps to a scalar SEF key
// type (RFC §4.9.1). Tags are not permitted as keys.
func validMapKeyType(t reflect.Type) error {
	if t.Implements(marshalerType) || reflect.PointerTo(t).Implements(marshalerType) ||
		t.Implements(unmarshalerType) || reflect.PointerTo(t).Implements(unmarshalerType) {
		return encodeErrorf("sef: custom SEF type %s is not a valid map key type", t)
	}
	switch t {
	case timeType, durationType, uuidType, googleUUIDType:
		return encodeErrorf("sef: %s is not a valid map key type (tags are not permitted as keys)", t)
	case bytesKeyType:
		return nil
	}
	switch t.Kind() {
	case reflect.String, reflect.Bool,
		reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int,
		reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uint:
		return nil
	case reflect.Interface:
		if t.NumMethod() != 0 {
			return encodeErrorf("sef: %s is not a valid map key type", t)
		}
		return nil
	case reflect.Array:
		if t.Elem().Kind() != reflect.Uint8 {
			return encodeErrorf("sef: %s is not a valid map key type", t)
		}
		return nil
	default:
		return encodeErrorf("sef: %s is not a valid map key type", t)
	}
}

// descriptorFor builds the type descriptor for a Go type (RFC §5). The
// descriptor is static per type. Go allows types like `type S []S` whose
// descriptor would be infinite; path holds the pointer, slice, and array types
// being expanded, so a repeat is rejected. Finite descriptors are checked
// against the configured depth limit where value heads are read or written.
func descriptorFor(t reflect.Type) ([]byte, error) {
	return descriptorForWith(t, true, map[reflect.Type]struct{}{})
}

func descriptorForOrdinary(t reflect.Type) ([]byte, error) {
	return descriptorForWith(t, false, map[reflect.Type]struct{}{})
}

// descriptors holds every descriptor that passed the custom check, so the
// plans for a nested type and for each of its element types share one
// expansion instead of each repeating it. Failures are not held: an infinite
// descriptor is reported at the first type its expansion repeats, which
// depends on where the expansion started. Like reflect's own type cache, which
// already retains every type built from a wire descriptor, it is unbounded.
var descriptors sync.Map // reflect.Type -> []byte

func descriptorForWith(t reflect.Type, custom bool, path map[reflect.Type]struct{}) ([]byte, error) {
	if descriptor, ok := descriptors.Load(t); ok {
		return descriptor.([]byte), nil //nolint:errcheck // Only []byte values are stored.
	}
	descriptor, err := expandDescriptor(t, custom, path)
	if err == nil && custom {
		descriptors.Store(t, descriptor)
	}
	return descriptor, err
}

func expandDescriptor(t reflect.Type, custom bool, path map[reflect.Type]struct{}) ([]byte, error) {
	if custom && (t.Implements(marshalerType) || t.Implements(unmarshalerType) ||
		(t.Kind() != reflect.Pointer && (reflect.PointerTo(t).Implements(marshalerType) || reflect.PointerTo(t).Implements(unmarshalerType)))) {
		return nil, encodeErrorf("sef: custom SEF type %s has no static type; use it where a self-describing value is expected (struct field, map value, any)", t)
	}
	if _, repeated := path[t]; repeated {
		return nil, encodeErrorf("sef: type %s has an infinitely nested descriptor", t)
	}
	path[t] = struct{}{}
	switch t {
	case rawType:
		return nil, encodeErrorf("sef: %s has no static SEF type; use it where a self-describing value is expected (struct field, map value, any)", t)
	case unionGoType:
		return []byte{typeUnion}, nil
	case timeType:
		return []byte{typeTimestamp}, nil
	case durationType:
		return []byte{typeDuration}, nil
	case uuidType, googleUUIDType:
		return []byte{typeUUID}, nil
	case bytesKeyType:
		return []byte{typeBytes}, nil
	}
	switch t.Kind() {
	case reflect.Bool:
		return []byte{typeBool}, nil
	case reflect.Uint8:
		return []byte{typeUint8}, nil
	case reflect.Uint16:
		return []byte{typeUint16}, nil
	case reflect.Uint32:
		return []byte{typeUint32}, nil
	case reflect.Uint64, reflect.Uint:
		return []byte{typeUint64}, nil
	case reflect.Int8:
		return []byte{typeInt8}, nil
	case reflect.Int16:
		return []byte{typeInt16}, nil
	case reflect.Int32:
		return []byte{typeInt32}, nil
	case reflect.Int64, reflect.Int:
		return []byte{typeInt64}, nil
	case reflect.Float32:
		return []byte{typeFloat32}, nil
	case reflect.Float64:
		return []byte{typeFloat64}, nil
	case reflect.String:
		return []byte{typeString}, nil
	case reflect.Pointer:
		inner, err := descriptorForWith(t.Elem(), true, path)
		if err != nil {
			return nil, err
		}
		if inner[0] == typeAny {
			return nil, encodeErrorf("sef: %s maps to option(any), which is invalid (RFC 5.3)", t)
		}
		return append([]byte{typeOption}, inner...), nil
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 && !t.Elem().Implements(marshalerType) && !t.Elem().Implements(unmarshalerType) &&
			!reflect.PointerTo(t.Elem()).Implements(marshalerType) && !reflect.PointerTo(t.Elem()).Implements(unmarshalerType) {
			return []byte{typeBytes}, nil
		}
		elem, err := descriptorForWith(t.Elem(), true, path)
		if err != nil {
			return nil, err
		}
		return append([]byte{typeArray}, elem...), nil
	case reflect.Map, reflect.Struct:
		return []byte{typeMap}, nil
	case reflect.Interface:
		return descriptorForInterface(t)
	default:
		return nil, encodeErrorf("sef: unsupported type %s", t)
	}
}

func descriptorForInterface(t reflect.Type) ([]byte, error) {
	if t.NumMethod() == 0 {
		return []byte{typeAny}, nil
	}
	if unionSpecFor(t) == nil {
		return nil, encodeErrorf("sef: cannot encode unregistered non-empty interface type %s; call RegisterUnion", t)
	}
	return []byte{typeUnion}, nil
}

// typeFromDescriptor maps a validated descriptor back to the Go type produced
// when decoding into any. It consumes exactly one descriptor and returns the
// number of bytes used.
func typeFromDescriptor(descriptor []byte) (reflect.Type, int, error) {
	switch b := descriptor[0]; b {
	case typeBool:
		return reflect.TypeFor[bool](), 1, nil
	case typeUint8:
		return reflect.TypeFor[uint8](), 1, nil
	case typeUint16:
		return reflect.TypeFor[uint16](), 1, nil
	case typeUint32:
		return reflect.TypeFor[uint32](), 1, nil
	case typeUint64:
		return reflect.TypeFor[uint64](), 1, nil
	case typeInt8:
		return reflect.TypeFor[int8](), 1, nil
	case typeInt16:
		return reflect.TypeFor[int16](), 1, nil
	case typeInt32:
		return reflect.TypeFor[int32](), 1, nil
	case typeInt64:
		return reflect.TypeFor[int64](), 1, nil
	case typeFloat32:
		return reflect.TypeFor[float32](), 1, nil
	case typeFloat64:
		return reflect.TypeFor[float64](), 1, nil
	case typeBytes:
		return reflect.TypeFor[[]byte](), 1, nil
	case typeString:
		return reflect.TypeFor[string](), 1, nil
	case typeAny:
		return anyType, 1, nil
	case typeOption:
		inner, n, err := typeFromDescriptor(descriptor[1:])
		if err != nil {
			return nil, 0, err
		}
		return reflect.PointerTo(inner), n + 1, nil
	case typeArray:
		elem, n, err := typeFromDescriptor(descriptor[1:])
		if err != nil {
			return nil, 0, err
		}
		return reflect.SliceOf(elem), n + 1, nil
	case typeMap:
		return reflect.TypeFor[map[any]any](), 1, nil
	case typeUnion:
		return unionGoType, 1, nil
	case typeTimestamp:
		return timeType, 1, nil
	case typeDuration:
		return durationType, 1, nil
	case typeUUID:
		return googleUUIDType, 1, nil
	default:
		return nil, 0, encodeErrorf("sef: no Go mapping for descriptor byte 0x%02X", b)
	}
}
