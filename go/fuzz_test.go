package sef

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"
)

func FuzzValidate(f *testing.F) {
	f.Add([]byte{typeBool, 0x01})
	f.Add([]byte{typeArray, typeUint32, 0x02, 1, 0, 0, 0, 2, 0, 0, 0})
	f.Add([]byte{typeMap, 0x01, typeString, 0x01, 0x61, typeUint8, 0x01})
	f.Add([]byte{typeUnion, 0x01, 0x61, typeUint8, 0x07})
	f.Add([]byte{typeUnion, 0x01, 0x78, typeUnion, 0x01, 0x79, typeBool, 0x01})
	f.Add([]byte{typeArray, typeUnion, 0x01, 0x01, 0x61, typeUint8, 0x07})

	f.Fuzz(func(t *testing.T, data []byte) {
		if Validate(data) != nil {
			return
		}

		var v any
		if err := Unmarshal(data, &v); err != nil {
			t.Fatalf("Validate accepted but Unmarshal rejected: %v", err)
		}

		reencoded, err := Marshal(v)
		if err != nil {
			t.Fatalf("re-encode failed: %v", err)
		}
		if string(reencoded) != string(data) {
			t.Fatalf("round-trip mismatch:\n in  % X\n out % X", data, reencoded)
		}
	})
}

// fuzzTarget combines pointer, slice, map and tag decoders at struct field offsets.
type fuzzTarget struct {
	ID     uint64            `sef:"id"`
	Name   string            `sef:"name"`
	Email  *string           `sef:"email"`
	Active bool              `sef:"active"`
	Score  float64           `sef:"score"`
	Tags   []string          `sef:"tags"`
	Nums   []float64         `sef:"nums"`
	Meta   map[string]uint32 `sef:"meta"`
	Joined time.Time         `sef:"joined"`
}

type fuzzInner struct {
	N uint32  `sef:"n"`
	S *string `sef:"s"`
}

type fuzzNested struct {
	Inner fuzzInner  `sef:"inner"`
	Opt   *fuzzInner `sef:"opt"`
}

type fuzzNode struct {
	Value uint8     `sef:"value"`
	Next  *fuzzNode `sef:"next"`
}

type fuzzHeadless struct {
	Any any `sef:"any"`
	Raw Raw `sef:"raw"`
}

type fuzzIntegerKey struct {
	Value uint8 `sef:"1,key=uint16"`
}

// fuzzTargets includes distinct plan shapes so each seed also probes mismatches and rewinds.
var fuzzTargets = []func() any{
	func() any { return new(bool) },
	func() any { return new(uint8) },
	func() any { return new(int32) },
	func() any { return new(uint64) },
	func() any { return new(float32) },
	func() any { return new(float64) },
	func() any { return new(string) },
	func() any { return new([]byte) },
	func() any { return new([][]byte) },
	func() any { return new([4]byte) },
	func() any { return new(*uint32) },
	func() any { return new(**string) },
	func() any { return new([]uint64) },
	func() any { return new([]float32) },
	func() any { return new([]float64) },
	func() any { return new([]string) },
	func() any { return new([]time.Duration) },
	func() any { return new([][]string) },
	func() any { return new([]any) },
	func() any { return new([2]uint16) },
	func() any { return new(map[string]uint32) },
	func() any { return new(map[int32]string) },
	func() any { return new(map[any]any) },
	func() any { return new(map[[2]byte]bool) },
	func() any { return new(time.Time) },
	func() any { return new(time.Duration) },
	func() any { return new(uuid.UUID) },
	func() any { return new(Raw) },
	func() any { return new(Union) },
	func() any { return new(*Union) },
	func() any { return new([]Union) },
	func() any { return new(unionTestValue) },
	func() any { return new(customValue) },
	func() any { return new(any) },
	func() any { return new(fuzzTarget) },
	func() any { return new(fuzzNested) },
	func() any { return new(fuzzNode) },
	func() any { return new(fuzzHeadless) },
	func() any { return new(fuzzIntegerKey) },
}

type fuzzRoundValue struct {
	ID     uint64            `sef:"id"`
	Name   string            `sef:"name"`
	Email  *string           `sef:"email"`
	Active bool              `sef:"active"`
	Score  float64           `sef:"score"`
	Ratio  float32           `sef:"ratio"`
	Count  time.Duration     `sef:"count"`
	Blob   []byte            `sef:"blob"`
	Tags   []string          `sef:"tags"`
	Nums   []float64         `sef:"nums"`
	Meta   map[string]uint32 `sef:"meta"`
	Joined time.Time         `sef:"joined"`
}

// FuzzUnmarshalTyped checks that accepted inputs validate and re-encode deterministically.
func FuzzUnmarshalTyped(f *testing.F) {
	seeds := []any{
		fuzzTarget{
			ID:     7,
			Name:   "seed",
			Email:  new("s@example.com"),
			Active: true,
			Score:  2.5,
			Tags:   []string{"a", ""},
			Nums:   []float64{1, -2},
			Meta:   map[string]uint32{"k": 9},
			Joined: time.Unix(1719100800, 1).UTC(),
		},
		fuzzNested{Inner: fuzzInner{N: 1, S: new("x")}, Opt: new(fuzzInner{N: 2})},
		fuzzNode{Value: 1, Next: new(fuzzNode{Value: 2})},
		fuzzHeadless{Any: uint8(3), Raw: Raw{typeBool, 1}},
		Union{Variant: "seed", Value: uint8(7)},
		[]Union{{Variant: "seed", Value: "value"}},
		struct {
			Value unionTestValue `sef:"value"`
		}{Value: unionText("text")},
		fuzzIntegerKey{Value: 1},
		customValue(4),
		[]string{"a", ""},
		[][]byte{{1, 2}, {}, {3}},
		[]time.Duration{time.Second},
		map[any]any{"k": uint8(1)},
		[4]byte{1, 2, 3, 4},
		uuid.Nil(),
	}

	for _, seed := range seeds {
		data, err := Marshal(seed)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		for _, newTarget := range fuzzTargets {
			for _, alias := range []bool{false, true} {
				options := UnmarshalOptions{AliasBytes: alias}
				target := newTarget()
				if options.Unmarshal(data, target) != nil {
					continue
				}

				if err := Validate(data); err != nil {
					t.Fatalf("%T: Unmarshal accepted but Validate rejected: %v", target, err)
				}

				reencoded, err := Marshal(reflect.ValueOf(target).Elem().Interface())
				if err != nil {
					t.Fatalf("%T: re-encode failed: %v", target, err)
				}

				second := newTarget()
				if err := options.Unmarshal(reencoded, second); err != nil {
					t.Fatalf("%T: re-decode failed: %v", target, err)
				}
				final, err := Marshal(reflect.ValueOf(second).Elem().Interface())
				if err != nil {
					t.Fatalf("%T: second re-encode failed: %v", target, err)
				}
				if string(final) != string(reencoded) {
					t.Fatalf("%T: non-deterministic round-trip:\n first  % X\n second % X", target, reencoded, final)
				}
			}
		}
	})
}

// FuzzRoundTrip checks that valid UTF-8 inputs produce canonical, byte-stable messages.
func FuzzRoundTrip(f *testing.F) {
	enc := MustCompileEncoder[fuzzRoundValue](MarshalOptions{})
	f.Add(uint64(1), "name", "k1", "k2", 1.5, float32(-2.5), int64(-3), []byte{1, 2}, true, int64(1719100800), uint32(500))

	f.Fuzz(func(t *testing.T, id uint64, name, key1, key2 string, score float64, ratio float32, count int64, blob []byte, active bool, sec int64, nanos uint32) {
		name = strings.ToValidUTF8(name, "�")
		key1 = strings.ToValidUTF8(key1, "�")
		key2 = strings.ToValidUTF8(key2, "�")

		value := fuzzRoundValue{
			ID:     id,
			Name:   name,
			Email:  new(key2),
			Active: active,
			Score:  score,
			Ratio:  ratio,
			Count:  time.Duration(count),
			Blob:   blob,
			Tags:   []string{name, key1, ""},
			Nums:   []float64{score, -score, score * 1e300},
			Meta:   map[string]uint32{key1: uint32(id), key2: nanos, name: 7},
			Joined: time.Unix(sec, int64(nanos)).UTC(),
		}

		data, err := Marshal(value)
		if err != nil {
			t.Fatalf("Marshal failed: %v", err)
		}

		compiled, err := enc.Marshal(&value)
		if err != nil || string(compiled) != string(data) {
			t.Fatalf("compiled encoding mismatch: %v\n Marshal % X\n compiled % X", err, data, compiled)
		}
		if err := Validate(data); err != nil {
			t.Fatalf("Marshal produced an invalid message: %v", err)
		}

		var out fuzzRoundValue
		if err := Unmarshal(data, &out); err != nil {
			t.Fatalf("decode of own encoding failed: %v", err)
		}

		reencoded, err := Marshal(out)
		if err != nil {
			t.Fatalf("re-encode failed: %v", err)
		}
		if string(reencoded) != string(data) {
			t.Fatalf("round-trip not byte-identical:\n in  % X\n out % X", data, reencoded)
		}
	})
}
