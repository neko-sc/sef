package sef

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type depthLeaf struct {
	Values []int32
	Name   *string
}

type depthNode struct {
	Children []*depthNode
	Leaf     *depthLeaf
	Extra    any
}

// DepthEmbedder reaches DepthHolder through an embedded pointer, which the
// encoder dereferences without an option.
type DepthEmbedder struct {
	*DepthHolder
	Tag int32
}

type DepthHolder struct {
	Value any
}

// DepthShadowOuter flattens DepthShadowInner but shadows its Value, so
// encoding it never reaches DepthShadowInner.Value.
type DepthShadowOuter struct {
	*DepthShadowInner
	Value uint8
}

// DepthShadowMiddle embeds DepthShadowInner without shadowing, so its own
// encoding does reach DepthShadowInner.Value.
type DepthShadowMiddle struct {
	*DepthShadowInner
}

// DepthShadowWrapper reaches DepthShadowInner through DepthShadowMiddle and
// shadows its Value.
type DepthShadowWrapper struct {
	*DepthShadowMiddle
	Value uint8
}

type DepthShadowInner struct {
	Value any
	Other uint8
}

// TestMarshal_DepthMatchesDecoder checks the encoder/decoder symmetry of RFC
// §10.2: for every limit, MarshalOptions.Marshal accepts a value exactly when
// UnmarshalOptions with the same MaxDepth accept its encoding.
func TestMarshal_DepthMatchesDecoder(t *testing.T) {
	name := "x"
	deepRaw, err := Marshal(map[string]any{"a": []any{Union{Variant: "v", Value: new(uint8(1))}}})
	require.NoError(t, err)
	values := []any{
		new(new(new(uint8(7)))),
		new((**uint8)(nil)),
		[][][]int64{{{1}}, {}},
		[][][]int64{},
		map[string][]*float64{"a": {nil, new(1.5)}},
		[]map[string]*[]uint16{{"a": nil}},
		Union{Variant: "a", Value: Union{Variant: "b", Value: []any{map[string]any{}}}},
		&depthNode{
			Children: []*depthNode{{Leaf: &depthLeaf{Values: []int32{1}, Name: &name}, Extra: uint8(1)}},
			Extra:    Raw(deepRaw),
		},
		&depthNode{Extra: []any{Raw(deepRaw)}},
		map[string]Raw{"a": deepRaw},
		struct{ F [][][]uint16 }{},
		struct{ F *[]*[]bool }{},
	}
	for _, value := range values {
		t.Run(reflect.TypeOf(value).String(), func(t *testing.T) {
			full, err := MarshalOptions{MaxDepth: 1000}.Marshal(value)
			require.NoError(t, err)
			for limit := 1; limit <= 12; limit++ {
				encoded, encodeErr := MarshalOptions{MaxDepth: limit}.Marshal(value)
				validateErr := UnmarshalOptions{MaxDepth: limit}.Validate(full)
				typed := reflect.New(reflect.TypeOf(value))
				unmarshalErr := UnmarshalOptions{MaxDepth: limit}.Unmarshal(full, typed.Interface())
				assert.Equal(t, validateErr == nil, encodeErr == nil, "limit %d: encode %v, validate %v", limit, encodeErr, validateErr)
				assert.Equal(t, validateErr == nil, unmarshalErr == nil, "limit %d: unmarshal %v, validate %v", limit, unmarshalErr, validateErr)
				if encodeErr == nil {
					assert.Equal(t, full, encoded, "limits never change the bytes")
				}
			}
		})
	}
}

func TestMarshal_OptionCountsOneLevel(t *testing.T) {
	// 31 maps around option(option(uint8)): None reaches depth 32, Some(None) 33.
	wrap := func(inner any) any {
		for range 31 {
			inner = map[string]any{"a": inner}
		}
		return inner
	}
	none, err := Marshal(wrap((**uint8)(nil)))
	require.NoError(t, err)
	require.NoError(t, Validate(none))

	_, err = Marshal(wrap(new((*uint8)(nil))))
	require.Error(t, err)
	_, err = MarshalOptions{MaxDepth: 33}.Marshal(wrap(new((*uint8)(nil))))
	require.NoError(t, err)
}

func TestMarshal_DescriptorDepthFollowsLimit(t *testing.T) {
	typ := reflect.TypeFor[bool]()
	for range 33 {
		typ = reflect.SliceOf(typ)
	}
	value := reflect.MakeSlice(typ, 0, 0).Interface()
	_, err := Marshal(value)
	require.Error(t, err, "33 array bytes in one head exceed the default limit")

	data, err := MarshalOptions{MaxDepth: 33}.Marshal(value)
	require.NoError(t, err)
	require.Error(t, Validate(data))
	target := reflect.New(typ)
	require.NoError(t, UnmarshalOptions{MaxDepth: 33}.Unmarshal(data, target.Interface()))
	var decoded any
	require.NoError(t, UnmarshalOptions{MaxDepth: 33}.Unmarshal(data, &decoded))
}

func TestMarshal_RawCountsAtEmbeddedDepth(t *testing.T) {
	inner, err := Marshal(map[string]any{"a": map[string]any{}})
	require.NoError(t, err)
	value := map[string]Raw{"a": inner}
	_, err = MarshalOptions{MaxDepth: 2}.Marshal(value)
	require.Error(t, err)
	_, err = MarshalOptions{MaxDepth: 3}.Marshal(value)
	require.NoError(t, err)
	_, err = MarshalOptions{MaxDepth: 2}.Marshal(Raw(inner))
	require.NoError(t, err)
}

func TestMarshal_EmbeddedOutputSkipsDecoderLimits(t *testing.T) {
	large, err := Marshal(make([]bool, 131073))
	require.NoError(t, err)
	require.Error(t, Validate(large), "131073 elements exceed the default MaxElements")
	for _, embedded := range []any{Raw(large), customFailure{data: large}} {
		value := map[string]any{"a": embedded}
		data, err := Marshal(value)
		require.NoError(t, err, "%T", embedded)
		assert.Equal(t, large, data[len(data)-len(large):])
		_, err = MarshalOptions{MaxDepth: 1}.Marshal(value)
		require.Error(t, err, "%T: the array nests at depth 2", embedded)
		_, err = MarshalOptions{MaxDepth: 2}.Marshal(value)
		require.NoError(t, err, "%T", embedded)
	}
}

func TestMarshal_InvalidOptions(t *testing.T) {
	_, err := MarshalOptions{MaxDepth: -1}.Marshal(uint8(1))
	require.Error(t, err)
	var encodeError *EncodeError
	assert.NotErrorAs(t, err, &encodeError)
	dst := []byte{1}
	out, err := MarshalOptions{MaxDepth: -1}.MarshalAppend(dst, uint8(1))
	require.Error(t, err)
	assert.Equal(t, dst, out)
}

func TestMarshal_CycleDetectionAtAnyLimit(t *testing.T) {
	type node struct {
		Next *node
	}
	pointer := new(node{})
	pointer.Next = pointer
	mapping := map[string]any{}
	mapping["a"] = mapping
	slice := []any{nil}
	slice[0] = slice
	link := new(linkCell{})
	link.Next = link
	holder := new(DepthHolder{})
	holder.Value = DepthEmbedder{DepthHolder: holder}
	for _, limit := range []int{0, 64, 1 << 20, math.MaxInt} {
		for _, value := range []any{pointer, mapping, slice, link, holder.Value} {
			_, err := MarshalOptions{MaxDepth: limit}.Marshal(value)
			require.Error(t, err, "limit %d, %T", limit, value)
			assert.Contains(t, err.Error(), "cyclic data")
		}
	}
}

func TestMarshal_ShadowedEmbeddedPointerIsNotACycle(t *testing.T) {
	wrap := func(value any) any {
		for range defaultMaxDepth {
			value = []any{value}
		}
		return value
	}
	t.Run("embedded by the shadowing struct", func(t *testing.T) {
		inner := new(DepthShadowInner{})
		inner.Value = DepthShadowOuter{DepthShadowInner: inner, Value: 3}
		_, err := MarshalOptions{MaxDepth: 100}.Marshal(wrap(inner))
		require.NoError(t, err)
	})
	t.Run("embedded through an intermediate struct", func(t *testing.T) {
		inner := new(DepthShadowInner{})
		inner.Value = DepthShadowWrapper{DepthShadowMiddle: &DepthShadowMiddle{inner}, Value: 3}
		_, err := MarshalOptions{MaxDepth: 100}.Marshal(wrap(DepthShadowMiddle{inner}))
		require.NoError(t, err)
	})
}

func TestMarshal_DeepAcyclicBeyondDefaultLimit(t *testing.T) {
	type node struct {
		Next *node
	}
	var list *node
	for range 100 {
		list = &node{Next: list}
	}
	// Each node is an option plus a struct; the final nil Next adds one option.
	_, err := MarshalOptions{MaxDepth: 200}.Marshal(list)
	require.Error(t, err)
	data, err := MarshalOptions{MaxDepth: 201}.Marshal(list)
	require.NoError(t, err)
	require.NoError(t, UnmarshalOptions{MaxDepth: 201}.Validate(data))
	require.Error(t, UnmarshalOptions{MaxDepth: 200}.Validate(data))
}

func TestMarshal_InfiniteDescriptorType(t *testing.T) {
	type recursive []recursive
	_, err := Marshal(recursive{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "infinitely nested descriptor")
}

func TestPlan_DeepTypeBuildsInLinearTime(t *testing.T) {
	typ := reflect.TypeFor[bool]()
	for range 4000 {
		typ = reflect.SliceOf(typ)
	}
	// A quadratic or cubic plan build takes seconds here; a linear one
	// takes milliseconds.
	start := time.Now()
	_, err := Marshal(reflect.Zero(typ).Interface())
	require.Error(t, err)
	require.Error(t, Unmarshal([]byte{typeArray, typeBool, 0}, reflect.New(typ).Interface()))
	assert.Less(t, time.Since(start), time.Second)
}

func TestUnmarshal_StructMergePathChecksDescriptorDepth(t *testing.T) {
	type target struct {
		F [][][]uint16
	}
	// An unknown key forces the general merge path; the field head 40 40 40 11
	// has descriptor nesting 3 while the value itself only reaches depth 2.
	data := spacedHexBytes(t, "41 02 31 01 46 40 40 40 11 00 31 01 5A 10 00")
	require.Error(t, UnmarshalOptions{MaxDepth: 2}.Validate(data))
	var out target
	require.Error(t, UnmarshalOptions{MaxDepth: 2}.Unmarshal(data, &out))
	require.NoError(t, UnmarshalOptions{MaxDepth: 3}.Unmarshal(data, &out))
}
