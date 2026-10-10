package sef

import (
	"math"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStructIntegerKeys_RoundTrip(t *testing.T) {
	type keys struct {
		U8  uint8 `sef:"255,key=uint8"`
		U16 uint8 `sef:"65535,key=uint16"`
		U32 uint8 `sef:"4294967295,key=uint32"`
		U64 uint8 `sef:"18446744073709551615,key=uint64"`
		I8  uint8 `sef:"-128,key=int8"`
		I16 uint8 `sef:"-32768,key=int16"`
		I32 uint8 `sef:"-2147483648,key=int32"`
		I64 uint8 `sef:"-9223372036854775808,key=int64"`
	}
	in := keys{1, 2, 3, 4, 5, 6, 7, 8}
	data, err := Marshal(in)
	require.NoError(t, err)
	var out keys
	require.NoError(t, Unmarshal(data, &out))
	assert.Equal(t, in, out)
}

func TestStructIntegerKeys_CanonicalOrder(t *testing.T) {
	type mixed struct {
		String uint8 `sef:"a"`
		Int    uint8 `sef:"-1,key=int8"`
		Uint   uint8 `sef:"1,key=uint16"`
	}
	data, err := Marshal(mixed{String: 3, Int: 2, Uint: 1})
	require.NoError(t, err)
	assert.Equal(t, []byte{typeMap, 3,
		typeUint16, 1, 0, typeUint8, 1,
		typeInt8, math.MaxUint8, typeUint8, 2,
		typeString, 1, 'a', typeUint8, 3,
	}, data)
}

func TestStructIntegerKeys_Invalid(t *testing.T) {
	tests := []struct {
		name string
		tag  string
	}{
		{name: "empty name", tag: `sef:",key=uint8"`},
		{name: "non integer", tag: `sef:"x,key=uint8"`},
		{name: "overflow", tag: `sef:"256,key=uint8"`},
		{name: "unknown kind", tag: `sef:"1,key=uint128"`},
		{name: "unknown option", tag: `sef:"1,other"`},
		{name: "duplicate option", tag: `sef:"1,key=uint8,key=uint8"`},
		{name: "empty option", tag: `sef:"1,"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			typeOf := reflectStructWithTag(tt.tag)
			_, err := Marshal(typeOf)
			require.Error(t, err)
			var encodeError *EncodeError
			assert.ErrorAs(t, err, &encodeError)
		})
	}
}

func reflectStructWithTag(tag string) any {
	return reflect.New(reflect.StructOf([]reflect.StructField{{Name: "Value", Type: reflect.TypeFor[uint8](), Tag: reflect.StructTag(tag)}})).Elem().Interface()
}

func TestStructIntegerKeys_DuplicateCanonical(t *testing.T) {
	type duplicate struct {
		A uint8 `sef:"1,key=uint8"`
		B uint8 `sef:"01,key=uint8"`
	}
	_, err := Marshal(duplicate{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate key uint8(01)")

	type widths struct {
		A uint8 `sef:"1,key=uint8"`
		B uint8 `sef:"1,key=uint16"`
	}
	_, err = Marshal(widths{})
	assert.NoError(t, err)
}

func TestStructIntegerKeys_Evolution(t *testing.T) {
	type wide struct {
		Known   uint8 `sef:"1,key=uint8"`
		Unknown uint8 `sef:"2,key=uint16"`
	}
	type narrow struct {
		Known uint8 `sef:"1,key=uint8"`
	}
	data, err := Marshal(wide{Known: 1, Unknown: 2})
	require.NoError(t, err)
	var out narrow
	require.NoError(t, Unmarshal(data, &out))
	assert.Equal(t, uint8(1), out.Known)
	err = UnmarshalOptions{RejectUnknownKeys: true}.Unmarshal(data, &out)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown map key uint16(2)")
}
