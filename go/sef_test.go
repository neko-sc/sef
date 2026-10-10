package sef

import (
	"math"
	"reflect"
	"sync"
	"testing"
	"time"
	"unsafe"
	"uuid"

	googleuuid "github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type profile struct {
	ID     uint64         `sef:"id"`
	Name   string         `sef:"name"`
	Email  *string        `sef:"email"`
	Active bool           `sef:"active"`
	Scores []float64      `sef:"scores"`
	Labels map[string]int `sef:"labels"`
	Joined time.Time      `sef:"joined"`
}

func TestMarshal_InvalidUTF8(t *testing.T) {
	tests := []struct {
		name  string
		value any
	}{
		{name: "scalar", value: string([]byte{0xFF})},
		{name: "slice element", value: []string{string([]byte{0xFF})}},
		{name: "map key", value: map[string]bool{string([]byte{0xFF}): true}},
		{name: "struct tag", value: reflect.New(reflect.StructOf([]reflect.StructField{{
			Name: "Field",
			Type: reflect.TypeFor[uint8](),
			Tag:  reflect.StructTag("sef:\"\\xff\""),
		}})).Elem().Interface()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Marshal(tt.value)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "UTF-8")
			var encodeError *EncodeError
			assert.ErrorAs(t, err, &encodeError)
		})
	}
}

func TestMarshal_DuplicateCanonicalMapKey(t *testing.T) {
	_, err := Marshal(map[any]any{int(1): true, int64(1): false})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "duplicate map key")
	var encodeError *EncodeError
	assert.ErrorAs(t, err, &encodeError)
}

func TestMarshal_UnknownStructTagOption(t *testing.T) {
	type invalidTag struct {
		Value uint8 `sef:"value,unknownopt"`
	}
	_, err := Marshal(invalidTag{Value: 1})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown tag option")
	var encodeError *EncodeError
	assert.ErrorAs(t, err, &encodeError)
}

func TestEncodeError_Taxonomy(t *testing.T) {
	for _, call := range []func() error{
		func() error { _, err := Marshal(nil); return err },
		func() error { _, err := Marshal(make(chan int)); return err },
	} {
		var encodeError *EncodeError
		require.ErrorAs(t, call(), &encodeError)
	}
	for _, call := range []func() error{
		func() error { return Unmarshal([]byte{typeBool, 1}, true) },
		func() error { return UnmarshalOptions{MaxElements: -1}.Validate([]byte{typeBool, 1}) },
	} {
		var encodeError *EncodeError
		assert.NotErrorAs(t, call(), &encodeError)
	}

	var decodeError *DecodeError
	require.ErrorAs(t, Validate([]byte{0}), &decodeError)
	var encodeError *EncodeError
	assert.NotErrorAs(t, Validate([]byte{0}), &encodeError)
}

func TestUnmarshal_MaxDepthTyped(t *testing.T) {
	outerData, err := Marshal(new(new(uint8(1))))
	require.NoError(t, err)
	var pointer **uint8
	require.Error(t, UnmarshalOptions{MaxDepth: 1}.Unmarshal(outerData, &pointer))

	nested, err := Marshal([][]uint64{{1}})
	require.NoError(t, err)
	var out [][]uint64
	require.Error(t, UnmarshalOptions{MaxDepth: 1}.Unmarshal(nested, &out))
}

func TestUnmarshal_MaxDepthTypedMapFastPath(t *testing.T) {
	data, err := Marshal(map[string]*uint8{"value": new(uint8(1))})
	require.NoError(t, err)
	var out map[string]*uint8
	assert.Error(t, UnmarshalOptions{MaxDepth: 1}.Unmarshal(data, &out))
}

func TestUnmarshalOptions_NegativeLimits(t *testing.T) {
	tests := []struct {
		name    string
		options UnmarshalOptions
	}{
		{name: "depth", options: UnmarshalOptions{MaxDepth: -1}},
		{name: "elements", options: UnmarshalOptions{MaxElements: -1}},
		{name: "total elements", options: UnmarshalOptions{MaxTotalElements: -1}},
		{name: "byte length", options: UnmarshalOptions{MaxByteLength: -1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Error(t, tt.options.Validate([]byte{typeBool, 1}))
			var out bool
			require.Error(t, tt.options.Unmarshal([]byte{typeBool, 1}, &out))
		})
	}
}

func TestUnmarshalOptions_MaxTotalElements(t *testing.T) {
	data, err := Marshal([]any{[]uint16{1, 2}, []uint16{3, 4}})
	require.NoError(t, err)
	for _, validate := range []func(UnmarshalOptions) error{
		func(options UnmarshalOptions) error { return options.Validate(data) },
		func(options UnmarshalOptions) error { var out any; return options.Unmarshal(data, &out) },
	} {
		require.Error(t, validate(UnmarshalOptions{MaxElements: 3, MaxTotalElements: 8}))
		require.NoError(t, validate(UnmarshalOptions{MaxElements: 3, MaxTotalElements: 9}))
		require.NoError(t, validate(UnmarshalOptions{MaxElements: 5}), "default total is twice MaxElements")
		require.Error(t, validate(UnmarshalOptions{MaxElements: 4}), "default total is twice MaxElements")
	}
}

func TestUnmarshal_FastPathRewindRestoresTotalElements(t *testing.T) {
	type source struct {
		A []uint16 `sef:"a"`
		C uint8    `sef:"c"`
	}
	type target struct {
		A []uint16 `sef:"a"`
		B uint8    `sef:"b"`
	}
	data, err := Marshal(source{A: []uint16{1}, C: 2})
	require.NoError(t, err)
	var out target
	err = UnmarshalOptions{MaxTotalElements: 6}.Unmarshal(data, &out)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `missing field "b"`)
	assert.NotContains(t, err.Error(), "total element limit")
}

func TestDecodeState_CheckLengthPlatformOverflow(t *testing.T) {
	d := &decodeState{options: UnmarshalOptions{}.resolved()}
	if uint64(math.MaxInt) == math.MaxUint64 {
		t.Skip("VLQ values cannot exceed int on 64-bit platforms")
	}
	_, err := d.checkLength(uint64(math.MaxInt)+1, math.MaxInt, "element count")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "platform maximum")
}

func TestUnmarshal_IntUintPlatformRanges(t *testing.T) {
	tests := []struct {
		name string
		data []byte
		out  any
	}{
		{name: "int above maximum", data: []byte{typeInt64, 0, 0, 0, 0x80, 0, 0, 0, 0}, out: new(int)},
		{name: "int below minimum", data: []byte{typeInt64, 0xFF, 0xFF, 0xFF, 0x7F, 0xFF, 0xFF, 0xFF, 0xFF}, out: new(int)},
		{name: "uint above maximum", data: []byte{typeUint64, 0, 0, 0, 0, 1, 0, 0, 0}, out: new(uint)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Unmarshal(tt.data, tt.out)
			if unsafe.Sizeof(int(0)) == 4 {
				assert.Error(t, err)
			} else {
				assert.NoError(t, err)
			}
		})
	}
}

func TestMarshal_IntUintSlicesUse64BitWire(t *testing.T) {
	ints, err := Marshal([]int{-1, 2})
	require.NoError(t, err)
	assert.Equal(t, []byte{typeArray, typeInt64, 2, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 2, 0, 0, 0, 0, 0, 0, 0}, ints)

	uints, err := Marshal([]uint{1, 2})
	require.NoError(t, err)
	assert.Equal(t, []byte{typeArray, typeUint64, 2, 1, 0, 0, 0, 0, 0, 0, 0, 2, 0, 0, 0, 0, 0, 0, 0}, uints)
}

func TestUnmarshal_LargeCompositeElementAvoidsFullPreallocation(t *testing.T) {
	type largeElement [64 << 10]byte
	data := append([]byte{typeArray, typeBytes, 32}, make([]byte, 32)...)
	result := testing.Benchmark(func(b *testing.B) {
		for b.Loop() {
			var out []largeElement
			if Unmarshal(data, &out) == nil {
				b.Fatal("expected element length error")
			}
		}
	})
	assert.Less(t, result.AllocedBytesPerOp(), int64(maxSlicePreallocationBytes))
}

func TestUnmarshal_LargeStrings(t *testing.T) {
	value := []string{
		string(make([]byte, maxSharedStringBytes/2+1)),
		string(make([]byte, maxSharedStringBytes/2+1)),
	}
	data, err := Marshal(value)
	require.NoError(t, err)
	var out []string
	require.NoError(t, Unmarshal(data, &out))
	assert.Equal(t, value, out)
}

func TestDecodeAny_BoundedPlanCache(t *testing.T) {
	bases := []byte{typeBool, typeUint16, typeFloat64, typeString, typeMap}
	for _, base := range bases {
		for depth := 1; depth <= 16; depth++ {
			data := append(make([]byte, depth), base)
			for i := range depth {
				data[i] = typeArray
			}
			data = append(data, 0)
			var out any
			require.NoError(t, Unmarshal(data, &out))
		}
	}
	dynamicDecodePlans.mu.Lock()
	defer dynamicDecodePlans.mu.Unlock()
	assert.LessOrEqual(t, len(dynamicDecodePlans.cache), maxDynamicDecodePlans)
}

func TestUnmarshal_LargeBytesMapKeyUsesStableType(t *testing.T) {
	key := make([]byte, maxArrayBytesKeyLength+1)
	data := append([]byte{typeMap, 1, typeBytes, byte(len(key))}, key...)
	data = append(data, typeBool, 1)
	var out map[any]any
	require.NoError(t, Unmarshal(data, &out))
	for decoded := range out {
		bytesKey, ok := decoded.(BytesKey)
		require.True(t, ok)
		assert.Equal(t, key, bytesKey.Bytes())
	}
	reencoded, err := Marshal(out)
	require.NoError(t, err)
	assert.Equal(t, data, reencoded)
}

func TestMarshal_StructRoundTrip(t *testing.T) {
	in := profile{
		ID:     42,
		Name:   "delta",
		Email:  new("delta@example.com"),
		Active: true,
		Scores: []float64{1.5, -2.25},
		Labels: map[string]int{"z": 1, "ab": 2, "a": 3},
		Joined: time.Unix(1719100800, 500).UTC(),
	}
	data, err := Marshal(in)
	require.NoError(t, err)
	var out profile
	require.NoError(t, Unmarshal(data, &out))
	assert.Equal(t, in, out)

	reencoded, err := Marshal(out)
	require.NoError(t, err)
	assert.Equal(t, data, reencoded, "round-trip must be byte-identical")
}

func TestMarshal_OptionFields(t *testing.T) {
	in := profile{Name: "x", Labels: map[string]int{}, Scores: []float64{}, Joined: time.Unix(0, 0).UTC()}
	data, err := Marshal(in)
	require.NoError(t, err)
	var out profile
	require.NoError(t, Unmarshal(data, &out))
	assert.Nil(t, out.Email, "nil pointer encodes as None and decodes as nil")
}

func TestMarshal_UntypedNil(t *testing.T) {
	_, err := Marshal(nil)
	require.Error(t, err)
	_, err = Marshal([]any{nil})
	assert.Error(t, err, "untyped nil has no SEF encoding (RFC 8 rule 5)")
}

func TestMarshalAppend(t *testing.T) {
	value := profile{
		ID:     42,
		Name:   "delta",
		Email:  new("delta@example.com"),
		Active: true,
		Scores: []float64{1.5, -2.25},
		Labels: map[string]int{"z": 1, "ab": 2, "a": 3},
		Joined: time.Unix(1719100800, 500).UTC(),
	}
	data, err := Marshal(value)
	require.NoError(t, err)

	appended, err := MarshalAppend(nil, value)
	require.NoError(t, err)
	assert.Equal(t, data, appended)

	prefixed, err := MarshalAppend([]byte("prefix"), value)
	require.NoError(t, err)
	assert.Equal(t, append([]byte("prefix"), data...), prefixed)

	dst := []byte("keep")
	failed, err := MarshalAppend(dst, nil)
	require.Error(t, err)
	assert.Equal(t, dst, failed)

	failed, err = MarshalAppend(dst, make(chan int))
	require.Error(t, err)
	assert.Equal(t, dst, failed)

	buf, err := MarshalAppend(nil, uint8(1))
	require.NoError(t, err)
	assert.Equal(t, []byte{typeUint8, 1}, buf)
	buf = buf[:0]
	buf, err = MarshalAppend(buf, "x")
	require.NoError(t, err)
	expected, err := Marshal("x")
	require.NoError(t, err)
	assert.Equal(t, expected, buf)
}

func TestMarshal_CycleDetection(t *testing.T) {
	type node struct {
		Next *node
	}
	n := new(node{})
	n.Next = n
	_, err := Marshal(n)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "deeper than")
}

func TestMarshal_FloatCanonicalization(t *testing.T) {
	data, err := Marshal(negativeZero())
	require.NoError(t, err)
	assert.Equal(t, []byte{typeFloat64, 0, 0, 0, 0, 0, 0, 0, 0}, data, "-0.0 encodes as +0.0")
}

// negativeZero defeats the constant folder: the literal -0.0 is +0.0 in Go.
func negativeZero() float64 {
	zero := 0.0
	return -zero
}

func TestMarshal_TagTypes(t *testing.T) {
	u := googleuuid.Must(googleuuid.Parse("550e8400-e29b-41d4-a716-446655440000"))
	for _, v := range []any{u, 90 * time.Minute, time.Unix(-1, 999_999_999).UTC()} {
		data, err := Marshal(v)
		require.NoError(t, err)
		var out any
		require.NoError(t, Unmarshal(data, &out))
		assert.Equal(t, v, out)
	}
}

func TestMarshal_StdlibUUID(t *testing.T) {
	u := uuid.MustParse("550e8400-e29b-41d4-a716-446655440000")
	g := googleuuid.Must(googleuuid.Parse("550e8400-e29b-41d4-a716-446655440000"))

	stdlibData, err := Marshal(u)
	require.NoError(t, err)
	googleData, err := Marshal(g)
	require.NoError(t, err)
	assert.Equal(t, googleData, stdlibData, "stdlib and google UUIDs encode identically")
	assert.Equal(t, byte(0xC2), stdlibData[0])
	assert.Len(t, stdlibData, 17)

	// Round-trip: bare value, non-addressable Marshal argument, and struct field.
	var roundTripped uuid.UUID
	require.NoError(t, Unmarshal(stdlibData, &roundTripped))
	assert.Equal(t, u, roundTripped)

	type holder struct {
		ID uuid.UUID `sef:"id"`
	}
	h := holder{ID: u}
	data, err := Marshal(h)
	require.NoError(t, err)
	var decoded holder
	require.NoError(t, Unmarshal(data, &decoded))
	assert.Equal(t, h, decoded)

	var fromGoogle uuid.UUID
	require.NoError(t, Unmarshal(googleData, &fromGoogle))
	assert.Equal(t, u, fromGoogle)
	var fromStdlib googleuuid.UUID
	require.NoError(t, Unmarshal(stdlibData, &fromStdlib))
	assert.Equal(t, g, fromStdlib)

	// Decoding into any keeps yielding github.com/google/uuid's UUID.
	var out any
	require.NoError(t, Unmarshal(stdlibData, &out))
	assert.Equal(t, g, out)
}

func TestMarshal_StdlibUUIDMapKeyRejected(t *testing.T) {
	_, err := Marshal(map[uuid.UUID]int{uuid.Nil(): 1})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a valid map key type")
}

func TestUnmarshal_UnknownKeys(t *testing.T) {
	type wide struct {
		A uint8  `sef:"a"`
		B string `sef:"b"`
	}
	type narrow struct {
		B string `sef:"b"`
	}
	data, err := Marshal(wide{A: 1, B: "x"})
	require.NoError(t, err)

	var out narrow
	require.NoError(t, Unmarshal(data, &out), "ignore mode skips unknown keys")
	assert.Equal(t, "x", out.B)

	assert.Error(t, UnmarshalOptions{RejectUnknownKeys: true}.Unmarshal(data, &out))
}

func TestUnmarshal_MissingField(t *testing.T) {
	type narrow struct {
		B string `sef:"b"`
	}
	type wide struct {
		A uint8  `sef:"a"`
		B string `sef:"b"`
	}
	data, err := Marshal(narrow{B: "x"})
	require.NoError(t, err)
	var out wide
	err = Unmarshal(data, &out)
	require.Error(t, err, "schema field absent from the wire is an error (RFC 9.2)")
	assert.Contains(t, err.Error(), `missing field "a"`)
}

func TestUnmarshal_RejectionLeavesTargetUntouched(t *testing.T) {
	out := uint32(7)
	err := Unmarshal([]byte{typeUint32, 0x01, 0x00, 0x00, 0x00, 0xFF}, &out)
	require.Error(t, err, "trailing byte")
	assert.Equal(t, uint32(7), out, "rejected message must not expose partial results")
}

func TestUnmarshal_TypeMismatch(t *testing.T) {
	data, err := Marshal(uint32(5))
	require.NoError(t, err)
	var out uint8
	assert.Error(t, Unmarshal(data, &out), "uint32(5) is not uint8(5)")
}

func TestRaw_PassThrough(t *testing.T) {
	type inner struct {
		Extra  uint32 `sef:"extra"`
		Shared string `sef:"shared"`
	}
	type passthrough struct {
		Extra  Raw    `sef:"extra"`
		Shared string `sef:"shared"`
	}
	data, err := Marshal(inner{Extra: 9, Shared: "keep"})
	require.NoError(t, err)

	var proxy passthrough
	require.NoError(t, Unmarshal(data, &proxy))
	reencoded, err := Marshal(proxy)
	require.NoError(t, err)
	assert.Equal(t, data, reencoded, "Raw preserves fields byte-identically")

	proxy.Extra = Raw{0x00}
	_, err = Marshal(proxy)
	assert.Error(t, err, "invalid Raw bytes are rejected at encode time")
}

func TestUnmarshalOptions_Limits(t *testing.T) {
	data, err := Marshal("hello")
	require.NoError(t, err)
	require.Error(t, UnmarshalOptions{MaxByteLength: 4}.Validate(data))
	require.NoError(t, UnmarshalOptions{MaxByteLength: 5}.Validate(data))

	nested, err := Marshal([]any{[]any{[]any{uint8(1)}}})
	require.NoError(t, err)
	require.Error(t, UnmarshalOptions{MaxDepth: 2}.Validate(nested))
	require.NoError(t, UnmarshalOptions{MaxDepth: 3}.Validate(nested))

	list, err := Marshal([]uint8{1, 2, 3})
	require.NoError(t, err)
	assert.Error(t, UnmarshalOptions{MaxByteLength: 2}.Validate(list))
}

func TestMarshal_IntegerKeyOrder(t *testing.T) {
	// Little-endian byte comparison puts 256 (00 01) before 1 (01 00).
	data, err := Marshal(map[uint16]bool{1: true, 256: true})
	require.NoError(t, err)
	require.NoError(t, Validate(data))
	assert.Equal(t, []byte{typeMap, 2, typeUint16, 0x00, 0x01, typeBool, 1, typeUint16, 0x01, 0x00, typeBool, 1}, data)
}

func TestMarshal_BytesMapKeys(t *testing.T) {
	data, err := Marshal(map[[2]byte]uint8{{0xAA, 0xBB}: 1})
	require.NoError(t, err)
	var out map[any]any
	require.NoError(t, Unmarshal(data, &out))
	assert.Equal(t, map[any]any{[2]byte{0xAA, 0xBB}: uint8(1)}, out)
}

func TestMarshal_UnsupportedTypes(t *testing.T) {
	_, err := Marshal(make(chan int))
	require.Error(t, err)
	_, err = Marshal(map[float64]bool{1: true})
	require.Error(t, err, "float map keys are invalid")
	_, err = Marshal(new(any))
	assert.Error(t, err, "*any maps to option(any), which is invalid")
}

// TestPlanCache_Concurrent exercises first-build races in the plan cache:
// the types are fresh to this test binary, so goroutines compile plans
// concurrently. Run under -race for this to prove anything.
func TestPlanCache_Concurrent(t *testing.T) {
	type inner struct {
		N uint32 `sef:"n"`
	}
	type concurrentA struct {
		A []string          `sef:"a"`
		B map[string]uint16 `sef:"b"`
	}
	type concurrentB struct {
		I *inner    `sef:"i"`
		T time.Time `sef:"t"`
	}
	type concurrentC struct {
		F []float64 `sef:"f"`
		R Raw       `sef:"r"`
	}
	values := []any{
		concurrentA{A: []string{"x", ""}, B: map[string]uint16{"k": 1}},
		concurrentB{I: new(inner{N: 5}), T: time.Unix(1719100800, 0).UTC()},
		concurrentC{F: []float64{1.5}, R: Raw{typeBool, 1}},
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 50 {
				for _, value := range values {
					data, err := Marshal(value)
					if err != nil {
						t.Error(err)
						return
					}
					target := reflect.New(reflect.TypeOf(value))
					if err := Unmarshal(data, target.Interface()); err != nil {
						t.Error(err)
						return
					}
				}
			}
		})
	}
	wg.Wait()
}

// TestMarshal_RecursiveType passes the deferred-closure path that plan
// building takes for self-referential types, on a finite value.
func TestMarshal_RecursiveType(t *testing.T) {
	type node struct {
		Value uint32 `sef:"value"`
		Next  *node  `sef:"next"`
	}
	in := node{Value: 1, Next: new(node{Value: 2, Next: new(node{Value: 3})})}
	data, err := Marshal(in)
	require.NoError(t, err)
	var out node
	require.NoError(t, Unmarshal(data, &out))
	assert.Equal(t, in, out)
}

// TestUnmarshal_FastPathRewind: same field count as the schema but a key
// mismatch forces the struct fast path to rewind into the general merge.
func TestUnmarshal_FastPathRewind(t *testing.T) {
	type source struct {
		A uint8 `sef:"a"`
		C uint8 `sef:"c"`
	}
	type target struct {
		A uint8 `sef:"a"`
		B uint8 `sef:"b"`
	}
	data, err := Marshal(source{A: 1, C: 2})
	require.NoError(t, err)
	var out target
	err = Unmarshal(data, &out)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `missing field "b"`)
}

// TestUnmarshal_FastPathRewindTypeMismatch: matching keys but a different
// wire type in the first field also rewinds, then fails in the merge with
// the type error.
func TestUnmarshal_FastPathRewindTypeMismatch(t *testing.T) {
	type source struct {
		A uint16 `sef:"a"`
		B uint8  `sef:"b"`
	}
	type target struct {
		A uint8 `sef:"a"`
		B uint8 `sef:"b"`
	}
	data, err := Marshal(source{A: 1, B: 2})
	require.NoError(t, err)
	var out target
	err = Unmarshal(data, &out)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "wire type does not match")
}

func TestMarshal_EmptyStringsInSlice(t *testing.T) {
	in := []string{"", "a", "", "bc", ""}
	data, err := Marshal(in)
	require.NoError(t, err)
	var out []string
	require.NoError(t, Unmarshal(data, &out))
	assert.Equal(t, in, out)
}

func TestMarshal_IntAndUint(t *testing.T) {
	type platform struct {
		I int  `sef:"i"`
		U uint `sef:"u"`
	}
	type fixed struct {
		I int64  `sef:"i"`
		U uint64 `sef:"u"`
	}
	data, err := Marshal(platform{I: -5, U: 7})
	require.NoError(t, err)
	var out fixed
	require.NoError(t, Unmarshal(data, &out), "int and uint encode as int64 and uint64")
	assert.Equal(t, fixed{I: -5, U: 7}, out)
	var back platform
	require.NoError(t, Unmarshal(data, &back))
	assert.Equal(t, platform{I: -5, U: 7}, back)
}

func TestMarshal_NonUTCTime(t *testing.T) {
	in := time.Unix(1719100800, 123).In(time.FixedZone("UTC+5", 5*3600))
	data, err := Marshal(in)
	require.NoError(t, err)
	var out time.Time
	require.NoError(t, Unmarshal(data, &out))
	assert.Equal(t, in.UTC(), out, "timestamps decode as UTC")
	assert.Equal(t, time.UTC, out.Location())
}

func TestUnmarshal_InvalidTarget(t *testing.T) {
	data, err := Marshal(uint8(1))
	require.NoError(t, err)
	require.Error(t, Unmarshal(data, uint8(0)), "non-pointer target")
	require.Error(t, Unmarshal(data, nil))
	assert.Error(t, Unmarshal(data, (*uint8)(nil)), "nil pointer target")
}

func TestUnmarshalOptions_LimitsOnUnmarshal(t *testing.T) {
	list, err := Marshal([]uint32{1, 2, 3})
	require.NoError(t, err)
	var out []uint32
	require.Error(t, UnmarshalOptions{MaxElements: 2}.Unmarshal(list, &out))
	require.NoError(t, UnmarshalOptions{MaxElements: 3}.Unmarshal(list, &out))

	nested, err := Marshal([]any{[]any{[]any{uint8(1)}}})
	require.NoError(t, err)
	var anyOut any
	require.Error(t, UnmarshalOptions{MaxDepth: 2}.Unmarshal(nested, &anyOut))
	require.NoError(t, UnmarshalOptions{MaxDepth: 3}.Unmarshal(nested, &anyOut))
}
