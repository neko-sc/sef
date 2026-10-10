package sef

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type customValue uint8 //nolint:recvcheck // Encoding uses a value method while decoding necessarily mutates through a pointer.

func (v customValue) MarshalSEF() ([]byte, error) { return Marshal(uint8(v)) }
func (v *customValue) UnmarshalSEF(data []byte) error {
	var decoded uint8
	if err := Unmarshal(data, &decoded); err != nil {
		return err
	}
	*v = customValue(decoded)
	return nil
}

type customPointer uint8

func (v *customPointer) MarshalSEF() ([]byte, error) { return Marshal(uint8(*v)) }
func (v *customPointer) UnmarshalSEF(data []byte) error {
	var decoded uint8
	if err := Unmarshal(data, &decoded); err != nil {
		return err
	}
	*v = customPointer(decoded)
	return nil
}

type customFailure struct {
	data []byte
	err  error
}

func (v customFailure) MarshalSEF() ([]byte, error) { return v.data, v.err }

type customCapture struct{ data []byte }

func (v *customCapture) UnmarshalSEF(data []byte) error {
	v.data = data
	return nil
}

func TestMarshaler_Placements(t *testing.T) {
	type record struct {
		Value customValue `sef:"value"`
	}
	value := customValue(7)
	tests := []struct {
		name  string
		value any
		out   any
	}{
		{name: "top level", value: value, out: new(customValue)},
		{name: "pointer receiver", value: new(customPointer(8)), out: new(customPointer)},
		{name: "struct field", value: record{Value: value}, out: new(record)},
		{name: "map value", value: map[string]customValue{"x": value}, out: new(map[string]customValue)},
		{name: "any", value: any(value), out: new(customValue)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := Marshal(tt.value)
			require.NoError(t, err)
			require.NoError(t, Unmarshal(data, tt.out))
		})
	}
}

func TestMarshaler_TypeDescriptorAndMapKeyRejection(t *testing.T) {
	value := customValue(1)
	tests := []struct {
		name  string
		input any
	}{
		{name: "array", input: []customValue{value}},
		{name: "pointer array", input: []*customValue{&value}},
		{name: "map key", input: map[customValue]bool{value: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Marshal(tt.input)
			require.Error(t, err)
			var encodeError *EncodeError
			require.ErrorAs(t, err, &encodeError)
		})
	}
}

func TestMarshaler_NilPointerToValueReceiver(t *testing.T) {
	type record struct {
		Value *customValue `sef:"value"`
	}
	tests := []struct {
		name  string
		input any
	}{
		{name: "top level", input: (*customValue)(nil)},
		{name: "struct field", input: record{}},
		{name: "map value", input: map[string]*customValue{"x": nil}},
		{name: "any", input: []any{(*customValue)(nil)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Marshal(tt.input)
			var encodeError *EncodeError
			require.ErrorAs(t, err, &encodeError)
		})
	}
}

type promotedValueReceiver struct {
	*customValue
}

type nestedPromotedValueReceiver struct {
	*promotedValueReceiver
}

type promotedInterfaceMarshaler struct {
	Marshaler
}

type declaredOverPromotedMarshaler struct {
	*customValue
}

func (declaredOverPromotedMarshaler) MarshalSEF() ([]byte, error) { return Marshal(uint8(1)) }

func TestMarshaler_PromotedThroughNilEmbedded(t *testing.T) {
	tests := []struct {
		name  string
		input any
	}{
		{name: "value outer", input: promotedValueReceiver{}},
		{name: "pointer outer", input: &promotedValueReceiver{}},
		{name: "nil outer of pointer receiver", input: (*embeddedPointerCustomOuter)(nil)},
		{name: "nested outer pointer", input: nestedPromotedValueReceiver{}},
		{name: "nested inner pointer", input: &nestedPromotedValueReceiver{&promotedValueReceiver{}}},
		{name: "interface", input: promotedInterfaceMarshaler{}},
		{name: "struct field", input: struct{ F promotedValueReceiver }{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			require.NotPanics(t, func() { _, err = Marshal(tt.input) })
			var encodeError *EncodeError
			require.ErrorAs(t, err, &encodeError)
		})
	}
}

func TestMarshaler_PromotedThroughNonNilEmbedded(t *testing.T) {
	value := customValue(7)
	tests := []struct {
		name     string
		input    any
		expected []byte
	}{
		{name: "value outer", input: promotedValueReceiver{&value}, expected: []byte{typeUint8, 7}},
		{name: "pointer outer", input: &promotedValueReceiver{&value}, expected: []byte{typeUint8, 7}},
		{name: "pointer receiver", input: &embeddedPointerCustomOuter{customPointer: 7}, expected: []byte{typeUint8, 7}},
		{name: "nested", input: nestedPromotedValueReceiver{&promotedValueReceiver{&value}}, expected: []byte{typeUint8, 7}},
		{name: "interface", input: promotedInterfaceMarshaler{value}, expected: []byte{typeUint8, 7}},
		{name: "unexported interface", input: promotedHiddenInterface{value}, expected: []byte{typeUint8, 7}},
		{name: "unexported combined interface", input: promotedCodecInterface{&value}, expected: []byte{typeUint8, 7}},
		{name: "declared over nil embedded", input: declaredOverPromotedMarshaler{}, expected: []byte{typeUint8, 1}},
		{name: "declared over nil embedded pointer", input: &declaredOverPromotedMarshaler{}, expected: []byte{typeUint8, 1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := Marshal(tt.input)
			require.NoError(t, err)
			assert.Equal(t, tt.expected, data)
		})
	}
}

type customCodec interface {
	Marshaler
	Unmarshaler
}

type promotedCodecInterface struct {
	customCodec
}

type hiddenMarshaler = Marshaler

type promotedHiddenInterface struct {
	hiddenMarshaler
}

type outerOfPromotedInterface struct {
	*promotedInterfaceMarshaler
}

type nilSafePointerMarshaler struct{}

func (v *nilSafePointerMarshaler) MarshalSEF() ([]byte, error) {
	if v == nil {
		return Marshal(uint8(0))
	}
	return Marshal(uint8(1))
}

func TestMarshaler_PromotedThroughInterfaceHoldingNilPointer(t *testing.T) {
	nilValue := promotedInterfaceMarshaler{(*customValue)(nil)}
	tests := []struct {
		name  string
		input any
	}{
		{name: "value outer", input: nilValue},
		{name: "pointer outer", input: &nilValue},
		{name: "other interface", input: promotedCodecInterface{(*customValue)(nil)}},
		{name: "unexported interface", input: promotedHiddenInterface{(*customValue)(nil)}},
		{name: "unexported interface promoting through nil", input: promotedHiddenInterface{promotedValueReceiver{}}},
		{name: "embedded pointer outer", input: outerOfPromotedInterface{&nilValue}},
		{name: "dynamic value promoting through nil", input: promotedInterfaceMarshaler{promotedValueReceiver{}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			require.NotPanics(t, func() { _, err = Marshal(tt.input) })
			var encodeError *EncodeError
			require.ErrorAs(t, err, &encodeError)
		})
	}

	t.Run("nil-safe pointer receiver", func(t *testing.T) {
		data, err := Marshal(promotedInterfaceMarshaler{(*nilSafePointerMarshaler)(nil)})
		require.NoError(t, err)
		assert.Equal(t, []byte{typeUint8, 0}, data)
	})

	t.Run("nil-safe pointer receiver in unexported interface", func(t *testing.T) {
		data, err := Marshal(promotedHiddenInterface{(*nilSafePointerMarshaler)(nil)})
		require.NoError(t, err)
		assert.Equal(t, []byte{typeUint8, 0}, data)
	})
}

func TestMarshaler_InvalidOutputAndRollback(t *testing.T) {
	tests := []struct {
		name string
		data []byte
	}{
		{name: "empty"},
		{name: "reserved type", data: []byte{0}},
		{name: "trailing bytes", data: []byte{typeBool, 1, 0}},
		{name: "noncanonical bool", data: []byte{typeBool, 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Marshal(customFailure{data: tt.data})
			require.Error(t, err)
			var encodeError *EncodeError
			var decodeError *DecodeError
			require.ErrorAs(t, err, &encodeError)
			assert.ErrorAs(t, err, &decodeError)
		})
	}

	dst := []byte("keep")
	out, err := MarshalAppend(dst, customFailure{err: errors.New("hook failed")})
	require.EqualError(t, err, "hook failed")
	assert.Equal(t, dst, out)
}

func TestUnmarshaler_ExactSubslice(t *testing.T) {
	type record struct {
		Before uint8         `sef:"a"`
		Value  customCapture `sef:"b"`
		After  uint8         `sef:"c"`
	}
	data, err := Marshal(struct {
		Before uint8  `sef:"a"`
		Value  string `sef:"b"`
		After  uint8  `sef:"c"`
	}{Before: 1, Value: "captured", After: 2})
	require.NoError(t, err)
	var out record
	require.NoError(t, Unmarshal(data, &out))
	expected, err := Marshal("captured")
	require.NoError(t, err)
	assert.Equal(t, expected, out.Value.data)
}

func TestUnmarshaler_RoundTrip(t *testing.T) {
	value := customValue(42)
	data, err := Marshal(value)
	require.NoError(t, err)
	var out customValue
	require.NoError(t, Unmarshal(data, &out))
	reencoded, err := Marshal(out)
	require.NoError(t, err)
	assert.Equal(t, data, reencoded)
}
