package sef

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type EmbeddedCustomStructA struct {
	Value uint8
}

func (v *EmbeddedCustomStructA) MarshalSEF() ([]byte, error) {
	return Marshal(v.Value)
}

type EmbeddedCustomStructB struct {
	Value uint8
}

func (v *EmbeddedCustomStructB) MarshalSEF() ([]byte, error) {
	return Marshal(v.Value)
}

type embeddedCustomOuter struct {
	customValue
}

type embeddedPointerCustomOuter struct {
	customPointer
}

type embeddedCustomMiddle struct {
	customValue
}

type embeddedCustomTransitiveOuter struct {
	embeddedCustomMiddle
}

type directAndCustomValue struct {
	customValue
	Value uint8
}

func (v *directAndCustomValue) MarshalSEF() ([]byte, error) {
	return Marshal(v.Value)
}

func (v *directAndCustomValue) UnmarshalSEF(data []byte) error {
	return Unmarshal(data, &v.Value)
}

type embeddedCustomCollision struct {
	EmbeddedCustomStructA
	EmbeddedCustomStructB
}

type EmbeddedScalar uint8

type unexportedEmbedded struct {
	Visible uint8
}

func TestEmbeddedStruct_RoundTripIsFlat(t *testing.T) {
	type Inner struct {
		Alpha uint8
		Zulu  string
	}
	type embedded struct {
		Inner
		Middle uint16
	}
	type flattened struct {
		Alpha  uint8
		Middle uint16
		Zulu   string
	}

	input := embedded{Inner: Inner{Alpha: 1, Zulu: "z"}, Middle: 2}
	data, err := Marshal(input)
	require.NoError(t, err)
	flatData, err := Marshal(flattened{Alpha: 1, Middle: 2, Zulu: "z"})
	require.NoError(t, err)
	assert.Equal(t, flatData, data)

	var output embedded
	require.NoError(t, Unmarshal(data, &output))
	assert.Equal(t, input, output)
}

func TestEmbeddedStruct_CanonicalOrderingInterleavesPromotedKeys(t *testing.T) {
	type Inner struct {
		Alpha uint8 `sef:"a"`
		Zulu  uint8 `sef:"z"`
	}
	type embedded struct {
		Inner
		Middle uint8 `sef:"m"`
	}
	type flattened struct {
		Alpha  uint8 `sef:"a"`
		Middle uint8 `sef:"m"`
		Zulu   uint8 `sef:"z"`
	}

	data, err := Marshal(embedded{Inner: Inner{Alpha: 1, Zulu: 3}, Middle: 2})
	require.NoError(t, err)
	expected, err := Marshal(flattened{Alpha: 1, Middle: 2, Zulu: 3})
	require.NoError(t, err)
	assert.Equal(t, expected, data)
}

func TestEmbeddedStruct_MultiLevelPointerRoundTrip(t *testing.T) {
	type Leaf struct {
		Value uint8
	}
	type Middle struct {
		*Leaf
	}
	type outer struct {
		*Middle
		Name string
	}

	input := outer{Middle: &Middle{Leaf: &Leaf{Value: 7}}, Name: "test"}
	data, err := Marshal(input)
	require.NoError(t, err)
	var output outer
	require.NoError(t, Unmarshal(data, &output))
	require.NotNil(t, output.Middle)
	require.NotNil(t, output.Leaf)
	assert.Equal(t, input, output)
}

func TestEmbeddedStruct_RecursivePointerEmbeddingTerminates(t *testing.T) {
	type recursive struct {
		*recursive
		Value uint8
	}

	input := recursive{Value: 4}
	data, err := Marshal(input)
	require.NoError(t, err)
	var output recursive
	require.NoError(t, Unmarshal(data, &output))
	assert.Equal(t, input.Value, output.Value)
	assert.Nil(t, output.recursive)
}

func TestEmbeddedStruct_NilPointerEncodeError(t *testing.T) {
	type Inner struct {
		Value uint8
	}
	type outer struct {
		*Inner
	}

	_, err := Marshal(outer{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot encode nil embedded pointer")
	assert.Contains(t, err.Error(), "*sef.Inner")
}

func TestEmbeddedStruct_TaggedFieldsStayNested(t *testing.T) {
	type Inner struct {
		Value uint8
	}
	tests := []struct {
		name     string
		input    any
		expected any
	}{
		{
			name: "string key",
			input: struct {
				Inner `sef:"nested"`
			}{Inner: Inner{Value: 1}},
			expected: struct {
				Nested Inner `sef:"nested"`
			}{Nested: Inner{Value: 1}},
		},
		{
			name: "integer key",
			input: struct {
				Inner `sef:"1,key=uint8"`
			}{Inner: Inner{Value: 2}},
			expected: struct {
				Nested Inner `sef:"1,key=uint8"`
			}{Nested: Inner{Value: 2}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data, err := Marshal(tt.input)
			require.NoError(t, err)
			expected, err := Marshal(tt.expected)
			require.NoError(t, err)
			assert.Equal(t, expected, data)
		})
	}
}

func TestEmbeddedStruct_Shadowing(t *testing.T) {
	type Inner struct {
		Value uint8
	}
	type outer struct {
		Inner
		Value uint8
	}
	type flattened struct {
		Value uint8
	}

	data, err := Marshal(outer{Inner: Inner{Value: 1}, Value: 2})
	require.NoError(t, err)
	expected, err := Marshal(flattened{Value: 2})
	require.NoError(t, err)
	assert.Equal(t, expected, data)
}

func TestEmbeddedStruct_EqualDepthConflict(t *testing.T) {
	type First struct {
		Value uint8
	}
	type Second struct {
		Value uint8
	}
	type conflicted struct {
		First
		Second
	}

	_, err := Marshal(conflicted{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "conflicted.First.Value")
	assert.Contains(t, err.Error(), "conflicted.Second.Value")
}

func TestEmbeddedStruct_TagResolvesEqualDepthConflict(t *testing.T) {
	type Untagged struct {
		Value uint8
	}
	type Tagged struct {
		Value uint8 `sef:"Value"`
	}
	type outer struct {
		Untagged
		Tagged
	}
	type flattened struct {
		Value uint8
	}

	data, err := Marshal(outer{Untagged: Untagged{Value: 1}, Tagged: Tagged{Value: 2}})
	require.NoError(t, err)
	expected, err := Marshal(flattened{Value: 2})
	require.NoError(t, err)
	assert.Equal(t, expected, data)
}

func TestEmbeddedStruct_AnonymousNonStructStaysNested(t *testing.T) {
	type outer struct {
		EmbeddedScalar
	}
	type named struct {
		Value EmbeddedScalar `sef:"EmbeddedScalar"`
	}

	data, err := Marshal(outer{EmbeddedScalar: 3})
	require.NoError(t, err)
	expected, err := Marshal(named{Value: 3})
	require.NoError(t, err)
	assert.Equal(t, expected, data)
}

func TestEmbeddedStruct_PromotedCustomMethodsRoundTrip(t *testing.T) {
	input := embeddedCustomOuter{customValue: 7}
	valueData, err := Marshal(input)
	require.NoError(t, err)
	pointerData, err := Marshal(&input)
	require.NoError(t, err)
	assert.Equal(t, []byte{typeUint8, 7}, valueData)
	assert.Equal(t, valueData, pointerData)

	var output embeddedCustomOuter
	require.NoError(t, Unmarshal(valueData, &output))
	assert.Equal(t, input, output)
}

func TestEmbeddedStruct_PromotedPointerCustomMethodsRoundTrip(t *testing.T) {
	input := embeddedPointerCustomOuter{customPointer: 8}
	valueData, err := Marshal(input)
	require.NoError(t, err)
	pointerData, err := Marshal(&input)
	require.NoError(t, err)
	assert.Equal(t, []byte{typeUint8, 8}, valueData)
	assert.Equal(t, valueData, pointerData)

	var output embeddedPointerCustomOuter
	require.NoError(t, Unmarshal(valueData, &output))
	assert.Equal(t, input, output)
}

func TestEmbeddedStruct_TransitivePromotedCustomMethodsRoundTrip(t *testing.T) {
	input := embeddedCustomTransitiveOuter{embeddedCustomMiddle: embeddedCustomMiddle{customValue: 9}}
	data, err := Marshal(input)
	require.NoError(t, err)
	assert.Equal(t, []byte{typeUint8, 9}, data)

	var output embeddedCustomTransitiveOuter
	require.NoError(t, Unmarshal(data, &output))
	assert.Equal(t, input, output)
}

func TestEmbeddedStruct_DeclaredCustomMethodsOverridePromoted(t *testing.T) {
	input := directAndCustomValue{customValue: 1, Value: 10}
	valueData, err := Marshal(input)
	require.NoError(t, err)
	pointerData, err := Marshal(&input)
	require.NoError(t, err)
	assert.Equal(t, []byte{typeUint8, 10}, valueData)
	assert.Equal(t, valueData, pointerData)

	var output directAndCustomValue
	require.NoError(t, Unmarshal(valueData, &output))
	assert.Equal(t, input.Value, output.Value)
}

func TestEmbeddedStruct_CustomMethodPromotionCollision(t *testing.T) {
	_, err := Marshal(embeddedCustomCollision{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "embedded field EmbeddedCustomStructA must not implement custom SEF methods")
}

func TestEmbeddedStruct_DirectCustomMethodsRoundTrip(t *testing.T) {
	input := customValue(7)
	valueData, err := Marshal(input)
	require.NoError(t, err)
	pointerData, err := Marshal(&input)
	require.NoError(t, err)
	assert.Equal(t, []byte{typeUint8, 7}, valueData)
	assert.Equal(t, valueData, pointerData)

	var output customValue
	require.NoError(t, Unmarshal(valueData, &output))
	assert.Equal(t, input, output)
}

func TestEmbeddedStruct_UnexportedMalformedTagIsIgnored(t *testing.T) {
	type input struct {
		hidden  uint8 `sef:",bad"`
		Visible uint8
	}
	type expected struct {
		Visible uint8
	}

	data, err := Marshal(input{hidden: 1, Visible: 2})
	require.NoError(t, err)
	expectedData, err := Marshal(expected{Visible: 2})
	require.NoError(t, err)
	assert.Equal(t, expectedData, data)
}

func TestEmbeddedStruct_UnexportedEmbeddingReturnsPlanError(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{
			name: "value",
			value: struct {
				unexportedEmbedded
			}{},
		},
		{
			name: "pointer",
			value: struct {
				*unexportedEmbedded
			}{unexportedEmbedded: &unexportedEmbedded{}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Marshal(tt.value)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unexported anonymous")
		})
	}
}

func TestEmbeddedStruct_DecodeUnknownAndMissingFields(t *testing.T) {
	type Promoted struct {
		Known uint8
	}
	type target struct {
		Promoted
	}
	type withUnknown struct {
		Known   uint8
		Unknown uint8
	}
	type withoutPromoted struct {
		Other uint8
	}

	data, err := Marshal(withUnknown{Known: 1, Unknown: 2})
	require.NoError(t, err)
	var output target
	require.NoError(t, Unmarshal(data, &output))
	assert.Equal(t, uint8(1), output.Known)
	err = Options{RejectUnknownKeys: true}.Unmarshal(data, &output)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown map key")

	data, err = Marshal(withoutPromoted{Other: 3})
	require.NoError(t, err)
	err = Unmarshal(data, &output)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing field \"Known\"")
}
