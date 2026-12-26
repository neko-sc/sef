package sef

import (
	"bytes"
	"math"
	"reflect"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlannerOptions(t *testing.T) {
	_, err := NewPlanner(PlannerOptions{MaxDynamicDecodePlans: -1})
	require.Error(t, err)
	assert.NotErrorAs(t, err, new(*EncodeError))

	planner, err := NewPlanner(PlannerOptions{})
	require.NoError(t, err)
	for _, p := range []*Planner{planner, {}} {
		var out any
		require.NoError(t, (UnmarshalOptions{Planner: p}).Unmarshal([]byte{typeBool, 1}, &out))
		assert.Equal(t, true, out)
		assert.Equal(t, 64, p.dynamicDecodePlans.capacity)
	}

	p, err := NewPlanner(PlannerOptions{MaxDynamicDecodePlans: 2})
	require.NoError(t, err)
	for _, data := range [][]byte{{typeBool, 1}, {typeInt8, 2}, {typeBool, 0}, {typeUint8, 3}} {
		var out any
		require.NoError(t, (UnmarshalOptions{Planner: p}).Unmarshal(data, &out))
	}

	assert.Contains(t, p.dynamicDecodePlans.cache, reflect.TypeFor[int8]())
	assert.Contains(t, p.dynamicDecodePlans.cache, byteType)
	assert.NotContains(t, p.dynamicDecodePlans.cache, reflect.TypeFor[bool]())

	var out any
	require.NoError(t, (UnmarshalOptions{Planner: p}).Unmarshal([]byte{typeBool, 0}, &out))
	assert.NotContains(t, p.dynamicDecodePlans.cache, reflect.TypeFor[int8]())
	assert.Contains(t, p.dynamicDecodePlans.cache, byteType)
	assert.Len(t, planner.dynamicDecodePlans.cache, 1)
}

type plannerNode struct {
	Value any
	Next  *plannerNode
}

func TestPlannerConcurrent(t *testing.T) {
	var planner Planner
	encode := MarshalOptions{Planner: &planner}
	decode := UnmarshalOptions{Planner: &planner}
	value := plannerNode{
		Value: Union{Variant: "n", Value: []int16{4}},
		Next:  &plannerNode{Value: map[any]any{"x": uint32(4)}},
	}
	enc := MustCompileEncoder[plannerNode](encode)
	dec := MustCompileDecoder[plannerNode](decode)

	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			for range 20 {
				data, err := enc.Marshal(&value)
				if err != nil {
					t.Error(err)
					return
				}
				var out plannerNode
				if err := dec.Unmarshal(data, &out); err != nil {
					t.Error(err)
					return
				}
				assert.Equal(t, value, out)

				again, err := encode.Marshal(value)
				if err != nil {
					t.Error(err)
					return
				}
				assert.Equal(t, data, again)
				if err := decode.Unmarshal(data, &out); err != nil {
					t.Error(err)
					return
				}
				assert.Equal(t, value, out)
			}
		})
	}
	group.Wait()

	_, ok := planner.encodePlans.cache.Load(reflect.TypeFor[uint32]())
	assert.True(t, ok)
	_, ok = planner.descriptors.Load(reflect.TypeFor[[]int16]())
	assert.True(t, ok)
	assert.Contains(t, planner.dynamicDecodePlans.cache, reflect.TypeFor[uint32]())
}

func checkCompiled[T any](t *testing.T, value T) {
	t.Helper()

	expected, err := Marshal(value)
	require.NoError(t, err)
	enc := MustCompileEncoder[T](MarshalOptions{})
	dec := MustCompileDecoder[T](UnmarshalOptions{})

	data, err := enc.Marshal(&value)
	require.NoError(t, err)
	require.Equal(t, expected, data)

	appended, err := enc.MarshalAppend([]byte{99}, &value)
	require.NoError(t, err)
	assert.Equal(t, append([]byte{99}, expected...), appended)

	var got, want T
	require.NoError(t, Unmarshal(expected, &want))
	require.NoError(t, dec.Unmarshal(data, &got))
	assert.Equal(t, want, got)
	assert.Equal(t, value, got)

	var unchanged T
	require.Error(t, dec.Unmarshal(append(data, 0), &unchanged))
	var zero T
	assert.Equal(t, zero, unchanged)
}

func TestCompiledScalars(t *testing.T) {
	checkCompiled(t, true)
	checkCompiled(t, false)
	checkCompiled(t, -1)
	checkCompiled(t, int8(-2))
	checkCompiled(t, int16(-3))
	checkCompiled(t, int32(-4))
	checkCompiled(t, int64(-5))
	checkCompiled(t, uint(1))
	checkCompiled(t, uint8(2))
	checkCompiled(t, uint16(3))
	checkCompiled(t, uint32(4))
	checkCompiled(t, uint64(5))
	checkCompiled(t, float32(1.25))
	checkCompiled(t, 3.5)
	checkCompiled(t, "猫")
	checkCompiled(t, time.Unix(-10, 234).UTC())
	checkCompiled(t, -time.Second)
	checkCompiled(t, uuid.UUID{1, 2, 3})
	checkCompiled(t, []byte{1, 2})
	checkCompiled(t, [3]byte{1, 2, 3})
	checkCompiled(t, [0]byte{})

	type count int32
	checkCompiled(t, count(-1))

	key := BytesKey{data: "\xff"}
	data, err := MustCompileEncoder[BytesKey](MarshalOptions{}).Marshal(&key)
	require.NoError(t, err)
	assert.Equal(t, []byte{typeBytes, 1, 255}, data)
}

func TestCompiledComposite(t *testing.T) {
	type Embedded struct{ ID uint32 }
	type record struct {
		Embedded
		Name    string
		Raw     Raw
		Numbers []uint64
		Token   [2]byte
		Field   customPointer
		Data    []byte
	}

	checkCompiled(t, record{
		Embedded: Embedded{42},
		Name:     "hello",
		Raw:      Raw{typeBool, 1},
		Numbers:  []uint64{2, 3},
		Token:    [2]byte{1, 2},
		Field:    5,
		Data:     []byte{3},
	})
	checkCompiled(t, struct{ *Embedded }{&Embedded{9}})
	checkCompiled(t, new(123))
	checkCompiled(t, (*int)(nil))
	checkCompiled(t, new([]int16{2, -3}))
	checkCompiled(t, []float64{1, 2})
	checkCompiled(t, [2]int16{3, 4})
	checkCompiled(t, [][]byte{{}, {1}})
	checkCompiled(t, []any{true, uint64(5)})
	checkCompiled(t, map[string]any{"k": int64(4)})
	checkCompiled(t, plannerNode{Value: true, Next: &plannerNode{Value: "end"}})
	checkCompiled(t, Raw{typeString, 1, 'a'})
	checkCompiled(t, customValue(7))
	checkCompiled(t, customPointer(8))
	checkCompiled(t, Union{Variant: "v", Value: "x"})
	checkCompiled[any](t, []byte{3})
	checkCompiled(t, struct{ U unionTestValue }{unionText("hi")})

	var u unionTestValue = &unionImage{URL: "abc"}
	data, err := MustCompileEncoder[unionTestValue](MarshalOptions{}).Marshal(&u)
	require.NoError(t, err)
	expected, err := Marshal(Union{Variant: "image", Value: *u.(*unionImage)})
	require.NoError(t, err)
	assert.Equal(t, expected, data)

	var out unionTestValue
	require.NoError(t, MustCompileDecoder[unionTestValue](UnmarshalOptions{}).Unmarshal(data, &out))
	assert.Equal(t, u, out)
}

func TestCompiledErrors(t *testing.T) {
	type bad struct{ Chan chan int }
	_, err := CompileEncoder[bad](MarshalOptions{})
	require.Error(t, err)
	_, err = CompileDecoder[bad](UnmarshalOptions{})
	require.Error(t, err)
	_, err = CompileEncoder[[]*bad](MarshalOptions{})
	require.Error(t, err)
	_, err = CompileDecoder[[]*bad](UnmarshalOptions{})
	require.Error(t, err)
	_, err = CompileEncoder[int](MarshalOptions{MaxDepth: -1})
	require.Error(t, err)
	_, err = CompileDecoder[int](UnmarshalOptions{MaxElements: -1})
	require.Error(t, err)
	assert.Panics(t, func() { MustCompileEncoder[[]Raw](MarshalOptions{}) })
	assert.Panics(t, func() { MustCompileDecoder[[]Raw](UnmarshalOptions{}) })

	enc := MustCompileEncoder[int](MarshalOptions{})
	_, err = enc.Marshal(nil)
	require.ErrorAs(t, err, new(*EncodeError))
	dst, err := enc.MarshalAppend([]byte{7}, nil)
	require.ErrorAs(t, err, new(*EncodeError))
	assert.Equal(t, []byte{7}, dst)

	dec := MustCompileDecoder[int](UnmarshalOptions{})
	assert.Equal(t, Unmarshal(nil, (*int)(nil)), dec.Unmarshal(nil, nil))

	var v *customValue
	_, err = MustCompileEncoder[*customValue](MarshalOptions{}).Marshal(&v)
	require.ErrorContains(t, err, "value receiver")

	node := plannerNode{Value: true}
	node.Next = &node
	_, err = MustCompileEncoder[plannerNode](MarshalOptions{MaxDepth: 100}).Marshal(&node)
	require.ErrorContains(t, err, "cyclic data")

	type deep struct{ Value **int }
	_, err = MustCompileEncoder[deep](MarshalOptions{MaxDepth: 1}).Marshal(&deep{})
	require.ErrorContains(t, err, "descriptor")

	value := struct{ Name string }{"old"}
	data, err := Marshal(struct {
		Name  string
		Other bool
	}{"new", true})
	require.NoError(t, err)

	strict := MustCompileDecoder[struct{ Name string }](UnmarshalOptions{RejectUnknownKeys: true})
	require.ErrorContains(t, strict.Unmarshal(data, &value), "unknown map key")
	assert.Equal(t, "old", value.Name)
}

func TestScalarFastPaths(t *testing.T) {
	var planner Planner
	for _, v := range []any{math.Copysign(0, -1), math.Float64frombits(0x7ff0000000000001), math.Float32frombits(negZeroBits32), math.Float32frombits(0xffc00123)} {
		data, err := (MarshalOptions{Planner: &planner}).Marshal(v)
		require.NoError(t, err)
		require.NoError(t, Validate(data))
		target := reflect.New(reflect.TypeOf(v))
		require.NoError(t, (UnmarshalOptions{Planner: &planner}).Unmarshal(data, target.Interface()))
		assert.False(t, math.Signbit(target.Elem().Float()))

		_, ok := planner.encodePlans.cache.Load(target.Elem().Type())
		assert.False(t, ok)
		_, ok = planner.decodePlans.cache.Load(target.Elem().Type())
		assert.False(t, ok)
	}

	dst, err := MarshalAppend([]byte{1}, "\xff")
	require.Error(t, err)
	assert.Equal(t, []byte{1}, dst)
	_, err = (MarshalOptions{MaxDepth: -1}).Marshal(true)
	require.Error(t, err)

	out := "old"
	for _, data := range [][]byte{nil, {typeBool, 1}, {typeString, 1, 255}, {typeString, 1, 'a', 0}, {typeString, 2, 'a'}} {
		err := Unmarshal(data, &out)
		require.Error(t, err)
		assert.Equal(t, "old", out)
		assert.Equal(t, MustCompileDecoder[string](UnmarshalOptions{}).Unmarshal(data, &out), err)
	}

	valid := []byte{typeString, 2, 'a', 'b'}
	require.Error(t, (UnmarshalOptions{MaxByteLength: 1}).Unmarshal(valid, &out))
	require.Error(t, (UnmarshalOptions{MaxDepth: -1}).Unmarshal(valid, &out))
	assert.Equal(t, "old", out)
}

func TestAliasBytes(t *testing.T) {
	type record struct {
		Data    []byte
		Raw     Raw
		Text    string
		Strings []string
		Dynamic any
	}

	source := record{
		Data:    []byte("bytes"),
		Raw:     Raw{typeBool, 1},
		Text:    "text",
		Strings: []string{"word"},
		Dynamic: []byte("dynamic"),
	}

	for _, alias := range []bool{false, true} {
		options := UnmarshalOptions{AliasBytes: alias}
		data, err := Marshal(source)
		require.NoError(t, err)
		var out record
		require.NoError(t, MustCompileDecoder[record](options).Unmarshal(data, &out))
		require.Equal(t, source, out)
		for _, b := range [][]byte{out.Data, out.Raw, out.Dynamic.([]byte)} {
			assert.Equal(t, len(b), cap(b))
		}
		clear(data)
		assert.Equal(t, "text", out.Text)
		assert.Equal(t, []string{"word"}, out.Strings)
		if alias {
			assert.Zero(t, out.Data[0])
			assert.Zero(t, out.Raw[0])
			assert.Zero(t, out.Dynamic.([]byte)[0])
		} else {
			assert.Equal(t, source, out)
		}

		raw := []byte{typeBytes, 1, 9}
		var b []byte
		var r Raw
		require.NoError(t, options.Unmarshal(raw, &b))
		require.NoError(t, options.Unmarshal(raw, &r))
		assert.Equal(t, alias, &b[0] == &raw[2])
		assert.Equal(t, alias, &r[0] == &raw[0])
		assert.Equal(t, 1, cap(b))
		assert.Equal(t, 3, cap(r))
		require.NoError(t, options.Unmarshal([]byte{typeBytes, 0}, &b))
		assert.NotNil(t, b)
		assert.Empty(t, b)
	}
}

func TestByteSliceSlab(t *testing.T) {
	for _, size := range []int{2, maxSharedBytes} {
		for _, alias := range []bool{false, true} {
			value := [][]byte{bytes.Repeat([]byte{1}, size), {3}, {}}
			data, err := Marshal(value)
			require.NoError(t, err)
			options := UnmarshalOptions{AliasBytes: alias}
			var out [][]byte
			require.NoError(t, options.Unmarshal(data, &out))
			require.Equal(t, value, out)
			for _, b := range out {
				assert.Equal(t, len(b), cap(b))
				assert.NotNil(t, b)
			}
			out[0] = append(out[0], 5)
			assert.Equal(t, byte(3), out[1][0])
			clear(data)
			assert.Equal(t, alias, out[1][0] == 0)
		}
	}

	for _, alias := range []bool{false, true} {
		out := [][]byte{{4}}
		options := UnmarshalOptions{AliasBytes: alias, MaxByteLength: 1}
		for _, data := range [][]byte{{typeArray, typeBytes, 1, 2, 1, 2}, {typeArray, typeBytes, 1, 1}, {typeArray, typeBytes, 2, 0}} {
			require.Error(t, options.Unmarshal(data, &out))
			assert.Equal(t, [][]byte{{4}}, out)
		}
	}
}

type hookBytes []byte

func (v *hookBytes) MarshalSEF() ([]byte, error) { return Marshal(string(*v)) }

func (v *hookBytes) UnmarshalSEF(data []byte) error {
	var s string
	if err := Unmarshal(data, &s); err != nil {
		return err
	}
	*v = hookBytes(s)
	return nil
}

func TestScalarFastPathsRespectHooks(t *testing.T) {
	value := hookBytes("hello")
	data, err := Marshal(value)
	require.NoError(t, err)
	assert.Equal(t, typeString, data[0])

	var out hookBytes
	require.NoError(t, (UnmarshalOptions{AliasBytes: true}).Unmarshal(data, &out))
	clear(data)
	assert.Equal(t, value, out)
	checkCompiled(t, value)
	_, err = CompileDecoder[[]hookBytes](UnmarshalOptions{})
	require.Error(t, err)
}

func TestMapEntryPointers(t *testing.T) {
	type Inner struct{ Value int }
	type entry struct{ *Inner }
	checkCompiled(t, map[string]entry{"one": {&Inner{1}}, "two": {&Inner{2}}})
	checkCompiled(t, map[string]*customValue{"one": new(customValue(1)), "two": new(customValue(2))})
	checkCompiled(t, map[int]entry{1: {&Inner{1}}, 2: {&Inner{2}}})
}

func TestDecodeBytesKey(t *testing.T) {
	key := BytesKey{data: "\xff\x00"}
	for _, alias := range []bool{false, true} {
		data := []byte{typeBytes, 2, 255, 0}
		var got BytesKey
		require.NoError(t, (UnmarshalOptions{AliasBytes: alias}).Unmarshal(data, &got))
		clear(data)
		assert.Equal(t, key, got)
	}

	checkCompiled(t, map[BytesKey]int{key: 1, {}: 2})
	require.Error(t, Unmarshal([]byte{typeBytes, 1, 1, 0, 1, 0}, &key))
	assert.Equal(t, []byte{255, 0}, key.Bytes())
}

type badNode struct {
	Tree  badTree
	Wrong chan int
}

func (*badNode) invalidUnion() {}

type badTree struct{ Root *badNode }

func requireCompileError[T any](t *testing.T, p *Planner) {
	t.Helper()

	_, err := CompileEncoder[T](MarshalOptions{Planner: p})
	require.Error(t, err)
	_, err = CompileDecoder[T](UnmarshalOptions{Planner: p})
	require.Error(t, err)
}

func TestCompileRecursiveOrder(t *testing.T) {
	var nodeFirst, treeFirst Planner
	requireCompileError[badNode](t, &nodeFirst)
	requireCompileError[badTree](t, &nodeFirst)

	requireCompileError[badTree](t, &treeFirst)
	requireCompileError[badNode](t, &treeFirst)
}

func TestCompileMapKey(t *testing.T) {
	requireCompileError[map[[2]customValue]bool](t, new(Planner))
}

func checkLazyContainer[T any](t *testing.T, value T) {
	t.Helper()
	requireCompileError[T](t, &defaultPlanner)
	data, err := Marshal(value)
	require.NoError(t, err)

	var out T
	require.NoError(t, Unmarshal(data, &out))
	assert.Equal(t, value, out)
}

func TestCompileRejectsUnusedElement(t *testing.T) {
	type badStruct struct{ C chan int }
	checkLazyContainer(t, (*badStruct)(nil))
	checkLazyContainer(t, []badStruct{})
	checkLazyContainer(t, map[string]badStruct{})
}

func TestCompiledCanonicalScalars(t *testing.T) {
	type record struct {
		Small float32
		Large float64
		Text  string
	}

	enc := MustCompileEncoder[record](MarshalOptions{})
	for _, value := range []record{
		{Small: math.Float32frombits(negZeroBits32), Large: math.Float64frombits(negZeroBits64)},
		{Small: math.Float32frombits(0xffc00123), Large: math.Float64frombits(0x7ff0000000000001)},
	} {
		small, err := MustCompileEncoder[float32](MarshalOptions{}).Marshal(&value.Small)
		require.NoError(t, err)
		large, err := MustCompileEncoder[float64](MarshalOptions{}).Marshal(&value.Large)
		require.NoError(t, err)
		data, err := enc.Marshal(&value)
		require.NoError(t, err)
		for _, wire := range [][]byte{small, large, data} {
			require.NoError(t, Validate(wire))
		}

		wantSmall, err := Marshal(value.Small)
		require.NoError(t, err)
		wantLarge, err := Marshal(value.Large)
		require.NoError(t, err)
		assert.Equal(t, wantSmall, small)
		assert.Equal(t, wantLarge, large)
		assert.True(t, bytes.Contains(data, wantSmall))
		assert.True(t, bytes.Contains(data, wantLarge))
	}

	invalid := record{Text: "\xff"}
	_, err := enc.Marshal(&invalid)
	require.ErrorContains(t, err, "UTF-8")
	_, err = MustCompileEncoder[string](MarshalOptions{}).Marshal(&invalid.Text)
	require.ErrorContains(t, err, "UTF-8")
}

func TestCompiledSharedPointerBeyondVisitThreshold(t *testing.T) {
	type node struct {
		Left, Right *node
	}

	shared := &node{}
	root := node{Left: shared, Right: shared}
	for range defaultMaxDepth / 2 {
		root = node{Left: new(root)}
	}

	data, err := MustCompileEncoder[node](MarshalOptions{MaxDepth: 64}).Marshal(&root)
	require.NoError(t, err)

	var out node
	require.NoError(t, (UnmarshalOptions{MaxDepth: 64}).Unmarshal(data, &out))
	assert.Equal(t, root, out)
}

func compileAndRoundTrip[T any](t *testing.T, p *Planner, value T) {
	t.Helper()

	enc, err := CompileEncoder[T](MarshalOptions{Planner: p})
	if err != nil {
		t.Error(err)
		return
	}

	dec, err := CompileDecoder[T](UnmarshalOptions{Planner: p})
	if err != nil {
		t.Error(err)
		return
	}

	data, err := enc.Marshal(&value)
	if err != nil {
		t.Error(err)
		return
	}

	var out T
	if err := dec.Unmarshal(data, &out); err != nil {
		t.Error(err)
		return
	}
	assert.Equal(t, value, out)
}

func TestPlannerConcurrentRecursivePublication(t *testing.T) {
	var planner Planner
	value := plannerNode{Value: true, Next: &plannerNode{Value: false}}
	start := make(chan struct{})
	var group sync.WaitGroup

	for range 8 {
		group.Go(func() {
			<-start
			compileAndRoundTrip(t, &planner, value)
		})
		group.Go(func() {
			<-start
			compileAndRoundTrip(t, &planner, &value)
		})
	}
	close(start)
	group.Wait()
}

func TestUnionStructDecodeFastPath(t *testing.T) {
	type record struct {
		Dynamic    Union
		Registered unionTestValue
	}

	var planner Planner
	for _, typ := range []reflect.Type{unionGoType, reflect.TypeFor[unionTestValue]()} {
		plan := planner.decodePlanFor(typ)
		require.Equal(t, []byte{typeUnion}, plan.head)
		require.NotNil(t, plan.payload.at)
	}

	checkCompiled(t, record{Union{Variant: "flag", Value: true}, unionText("hello")})
}

type appendingHook bool

func (v *appendingHook) UnmarshalSEF(data []byte) error {
	data = append(data, 0)
	*v = data[1] != 0
	return nil
}

func TestUnmarshalHookCannotAppendOverNextField(t *testing.T) {
	data, err := Marshal(struct{ A, B bool }{true, true})
	require.NoError(t, err)

	var out struct {
		A appendingHook
		B bool
	}
	require.NoError(t, Unmarshal(data, &out))
	assert.True(t, bool(out.A))
	assert.True(t, out.B)
}

type unmarshalerOnlyTree struct {
	Children map[string]unmarshalerOnlyChild
}

func (*unmarshalerOnlyTree) UnmarshalSEF([]byte) error { return nil }

type unmarshalerOnlyChild struct {
	Subtree unmarshalerOnlyTree
}

func TestCompileUnmarshalerOnlyRecursiveOrder(t *testing.T) {
	var first Planner
	treeEnc, err := CompileEncoder[unmarshalerOnlyTree](MarshalOptions{Planner: &first})
	require.NoError(t, err)
	childEnc, err := CompileEncoder[unmarshalerOnlyChild](MarshalOptions{Planner: &first})
	require.NoError(t, err)

	var second Planner
	childEnc2, err := CompileEncoder[unmarshalerOnlyChild](MarshalOptions{Planner: &second})
	require.NoError(t, err)
	treeEnc2, err := CompileEncoder[unmarshalerOnlyTree](MarshalOptions{Planner: &second})
	require.NoError(t, err)

	tree := unmarshalerOnlyTree{Children: map[string]unmarshalerOnlyChild{"a": {}}}
	child := unmarshalerOnlyChild{Subtree: tree}

	b1, err := treeEnc.Marshal(&tree)
	require.NoError(t, err)
	b2, err := treeEnc2.Marshal(&tree)
	require.NoError(t, err)
	assert.Equal(t, b1, b2)

	c1, err := childEnc.Marshal(&child)
	require.NoError(t, err)
	c2, err := childEnc2.Marshal(&child)
	require.NoError(t, err)
	assert.Equal(t, c1, c2)
}

func TestDecodeNamedByteArray(t *testing.T) {
	type namedByte uint8
	value := [4]namedByte{1, 2, 3, 4}
	checkCompiled(t, value)
}

func TestCompiledNamedSlices(t *testing.T) {
	type myStrings []string
	type myString string
	type myBytes []byte
	type record struct {
		Tags  myStrings
		Names []myString
		Data  []myBytes
	}

	value := record{
		Tags:  myStrings{"", "tag"},
		Names: []myString{"name", myString(bytes.Repeat([]byte("x"), 128))},
		Data:  []myBytes{{}, {1, 2}},
	}
	checkCompiled(t, value)
	checkCompiled(t, value.Tags)
	checkCompiled(t, value.Names)
	checkCompiled(t, value.Data)
}

func TestCompiledStringSliceValidation(t *testing.T) {
	invalid := []string{"a", "\xff"}
	_, err := MustCompileEncoder[[]string](MarshalOptions{}).Marshal(&invalid)
	require.ErrorContains(t, err, "UTF-8")

	decoder := MustCompileDecoder[[]string](UnmarshalOptions{MaxByteLength: 1})
	out := []string{"unchanged"}
	for _, data := range [][]byte{
		{typeArray, typeString, 2, 1, 'a', 1, 0xff},
		{typeArray, typeString, 2, 1, 'a', 2, 'b', 'c'},
		{typeArray, typeString, 2, 1, 'a', 1},
		{typeArray, typeString, 2, 1, 'a', 0x80},
	} {
		require.Error(t, decoder.Unmarshal(data, &out))
		assert.Equal(t, []string{"unchanged"}, out)
	}
}
