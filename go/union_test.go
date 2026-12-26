package sef

import (
	"reflect"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type invalidUnion interface{ invalidUnion() }

type unionTestValue interface{ unionTestValue() }

type unionText string

func (unionText) unionTestValue() {}

type unionImage struct {
	URL string `sef:"url"`
}

func (*unionImage) unionTestValue() {}

type unionUnknown uint8

func (unionUnknown) unionTestValue() {}

type unionLate interface{ unionLate() }

type unionLateValue uint8

func (unionLateValue) unionLate() {}

type unionCustom uint8 //nolint:recvcheck // Encoding reads a value; decoding mutates a pointer.

func (unionCustom) unionTestValue() {}

func (v unionCustom) MarshalSEF() ([]byte, error) { return Marshal(uint8(v)) }

func (v *unionCustom) UnmarshalSEF(data []byte) error {
	var value uint8
	if err := Unmarshal(data, &value); err != nil {
		return err
	}
	*v = unionCustom(value)
	return nil
}

type unionNode interface{ unionNode() }

type unionTextNode struct {
	Text string `sef:"text"`
}

func (*unionTextNode) unionNode() {}

type unionImageNode struct {
	Source string `sef:"source"`
}

func (*unionImageNode) unionNode() {}

type documentNode interface{ documentNode() }

type documentText struct {
	Content string `sef:"content"`
}

func (*documentText) documentNode() {}

type documentGroup struct {
	Children []documentNode `sef:"children"`
}

func (*documentGroup) documentNode() {}

type linkNode interface{ linkNode() }

type linkCell struct {
	Next linkNode `sef:"next"`
}

func (*linkCell) linkNode() {}

func init() { //nolint:gochecknoinits // Fuzz targets require one process-wide, write-once registry setup.
	RegisterUnion[unionTestValue](
		Variant[unionText]("text"),
		Variant[*unionImage]("image"),
		Variant[unionCustom]("custom"),
	)
	RegisterUnion[unionNode](
		Variant[*unionTextNode]("text"),
		Variant[*unionImageNode]("image"),
	)
	RegisterUnion[documentNode](
		Variant[*documentText]("text"),
		Variant[*documentGroup]("group"),
	)
	RegisterUnion[linkNode](Variant[*linkCell]("cell"))
	RegisterUnion[invalidUnion](Variant[*badNode]("bad"))
}

func TestUnion_DocumentWireIdentity(t *testing.T) {
	value := documentNode(&documentGroup{Children: []documentNode{
		&documentText{Content: "hi"},
		&documentGroup{Children: []documentNode{&documentText{Content: "yo"}}},
	}})

	expected := spacedHexBytes(t,
		"42 05 67 72 6F 75 70 41 01 31 08 63 68 69 6C 64 72 65 6E 40 42 02 "+
			"04 74 65 78 74 41 01 31 07 63 6F 6E 74 65 6E 74 31 02 68 69 "+
			"05 67 72 6F 75 70 41 01 31 08 63 68 69 6C 64 72 65 6E 40 42 01 "+
			"04 74 65 78 74 41 01 31 07 63 6F 6E 74 65 6E 74 31 02 79 6F")

	encoded, err := MustCompileEncoder[documentNode](MarshalOptions{}).Marshal(&value)
	require.NoError(t, err)
	assert.Equal(t, expected, encoded)

	var decoded documentNode
	require.NoError(t, Unmarshal(expected, &decoded))
	assert.Equal(t, value, decoded)
}

func TestUnion_StructuralValid(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{name: "scalar child", data: []byte{typeUnion, 1, 'a', typeUint8, 7}},
		{name: "nested", data: []byte{typeUnion, 1, 'x', typeUnion, 1, 'y', typeBool, 1}},
		{name: "option some", data: []byte{typeOption, typeUnion, 1, 1, 'a', typeUint8, 7}},
		{name: "option none", data: []byte{typeOption, typeUnion, 0}},
		{name: "array", data: []byte{typeArray, typeUnion, 2, 1, 'a', typeUint8, 7, 1, 'b', typeString, 1, 'x'}},
		{name: "map child", data: []byte{typeUnion, 1, 'u', typeMap, 1, typeString, 1, 'x', typeUint8, 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, Validate(tt.data))
			var value any
			require.NoError(t, Unmarshal(tt.data, &value))

			reencoded, err := Marshal(value)
			require.NoError(t, err)
			assert.Equal(t, tt.data, reencoded)
		})
	}
}

func TestUnion_StructuralInvalid(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{name: "truncated name length", data: []byte{typeUnion, 0x80}},
		{name: "truncated name", data: []byte{typeUnion, 2, 'a'}},
		{name: "empty name", data: []byte{typeUnion, 0, typeUint8, 1}},
		{name: "invalid UTF-8 name", data: []byte{typeUnion, 1, 0xFF, typeUint8, 1}},
		{name: "noncanonical name length", data: []byte{typeUnion, 0x81, 0, 'a', typeUint8, 1}},
		{name: "truncated child", data: []byte{typeUnion, 1, 'a', typeUint16, 1}},
		{name: "union map key", data: []byte{typeMap, 1, typeUnion, 1, 'a', typeUint8, 1, typeBool, 1}},
		{name: "reserved child", data: []byte{typeUnion, 1, 'a', 0}},
		{name: "trailing bytes", data: []byte{typeUnion, 1, 'a', typeUint8, 1, 0}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Error(t, Validate(tt.data))
			var value any
			assert.Error(t, Unmarshal(tt.data, &value))
		})
	}
}

func TestUnion_Limits(t *testing.T) {
	data := []byte{typeUnion, 2, 'a', 'b', typeUint8, 1}
	for _, call := range []func(UnmarshalOptions) error{
		func(options UnmarshalOptions) error { return options.Validate(data) },
		func(options UnmarshalOptions) error { var value any; return options.Unmarshal(data, &value) },
		func(options UnmarshalOptions) error { var value Union; return options.Unmarshal(data, &value) },
	} {
		require.Error(t, call(UnmarshalOptions{MaxByteLength: 1}))
		require.Error(t, call(UnmarshalOptions{MaxTotalElements: 1}))
		require.NoError(t, call(UnmarshalOptions{MaxTotalElements: 2}))
	}

	nested := []byte{typeUnion, 1, 'a', typeUnion, 1, 'b', typeUint8, 1}
	for _, call := range []func(UnmarshalOptions) error{
		func(options UnmarshalOptions) error { return options.Validate(nested) },
		func(options UnmarshalOptions) error { var value any; return options.Unmarshal(nested, &value) },
	} {
		require.Error(t, call(UnmarshalOptions{MaxDepth: 1}))
		require.NoError(t, call(UnmarshalOptions{MaxDepth: 2}))
	}
}

func TestUnion_DynamicPlacements(t *testing.T) {
	value := Union{Variant: "outer", Value: Union{Variant: "inner", Value: uint8(7)}}
	tests := []struct {
		name  string
		value any
		out   any
	}{
		{name: "top level", value: value, out: new(Union)},
		{name: "option", value: new(value), out: new(*Union)},
		{name: "array", value: []Union{value}, out: new([]Union)},
		{name: "struct field", value: struct {
			Value Union `sef:"value"`
		}{value}, out: new(struct {
			Value Union `sef:"value"`
		})},
		{name: "map value", value: map[string]Union{"x": value}, out: new(map[string]Union)},
		{name: "any element", value: []any{value}, out: new([]any)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := Marshal(tt.value)
			require.NoError(t, err)
			require.NoError(t, Unmarshal(data, tt.out))

			reencoded, err := Marshal(tt.value)
			require.NoError(t, err)
			assert.Equal(t, data, reencoded)
		})
	}
}

func TestUnion_DynamicInvalid(t *testing.T) {
	tests := []Union{
		{Value: uint8(1)},
		{Variant: string([]byte{0xFF}), Value: uint8(1)},
		{Variant: "nil"},
	}

	for _, value := range tests {
		_, err := Marshal(value)
		require.Error(t, err)
		var encodeError *EncodeError
		assert.ErrorAs(t, err, &encodeError)
	}
}

func TestRegisterUnion_ValueAndPointerVariants(t *testing.T) {
	tests := []unionTestValue{unionText("hello"), &unionImage{URL: "image.png"}, unionCustom(9)}
	for _, input := range tests {
		wrapped := struct {
			Value unionTestValue `sef:"value"`
		}{Value: input}
		data, err := Marshal(wrapped)
		require.NoError(t, err)
		var output struct {
			Value unionTestValue `sef:"value"`
		}
		require.NoError(t, Unmarshal(data, &output))
		assert.Equal(t, input, output.Value)
	}
}

func TestRegisterUnion_SealedHierarchy(t *testing.T) {
	input := []unionNode{&unionTextNode{Text: "hello"}, &unionImageNode{Source: "image.png"}}
	data, err := Marshal(input)
	require.NoError(t, err)

	var output []unionNode
	require.NoError(t, Unmarshal(data, &output))
	assert.Equal(t, input, output)

	optional := new(unionNode)
	*optional = input[0]
	data, err = Marshal(optional)
	require.NoError(t, err)
	var decoded *unionNode
	require.NoError(t, Unmarshal(data, &decoded))
	assert.Equal(t, optional, decoded)
}

func TestRegisterUnion_DecodeErrors(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{name: "unknown name", data: []byte{typeUnion, 7, 'm', 'i', 's', 's', 'i', 'n', 'g', typeUint8, 1}},
		{name: "wrong child descriptor", data: []byte{typeUnion, 4, 't', 'e', 'x', 't', typeUint8, 1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var output unionTestValue
			assert.Error(t, Unmarshal(tt.data, &output))
		})
	}
}

func TestRegisterUnion_EncodeErrors(t *testing.T) {
	var nilValue unionTestValue
	_, err := Marshal(struct {
		Value unionTestValue `sef:"value"`
	}{Value: nilValue})
	require.Error(t, err)

	var image *unionImage
	_, err = Marshal(struct {
		Value unionTestValue `sef:"value"`
	}{Value: image})
	require.Error(t, err)

	_, err = Marshal(struct {
		Value unionTestValue `sef:"value"`
	}{Value: unionUnknown(1)})
	require.Error(t, err)
}

func TestRegisterUnion_ConcurrentMarshal(t *testing.T) {
	value := struct {
		Value unionTestValue `sef:"value"`
	}{Value: unionText("hello")}

	var wait sync.WaitGroup
	for range 32 {
		wait.Go(func() {
			for range 100 {
				_, err := Marshal(value)
				assert.NoError(t, err)
			}
		})
	}
	wait.Wait()
}

func TestRegisterUnion_UnregisteredMentionsRegisterUnion(t *testing.T) {
	type unregistered interface{ unregistered() }
	type holder struct {
		Value unregistered `sef:"value"`
	}

	_, err := Marshal(holder{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "RegisterUnion")
}

func TestRegisterUnion_Panics(t *testing.T) {
	t.Run("double registration", func(t *testing.T) {
		assert.Panics(t, func() { RegisterUnion[unionNode](Variant[*unionTextNode]("text")) })
	})

	t.Run("after first use", func(t *testing.T) {
		_, err := defaultPlanner.descriptorFor(reflect.TypeFor[unionLate]())
		require.Error(t, err)
		assert.PanicsWithValue(t, "sef: RegisterUnion for sef.unionLate after first use", func() {
			RegisterUnion[unionLate](Variant[unionLateValue]("late"))
		})
	})
}

func TestCompileInvalidUnionVariant(t *testing.T) {
	requireCompileError[invalidUnion](t, new(Planner))
}
