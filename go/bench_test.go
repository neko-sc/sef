package sef

import (
	"encoding/json"
	"runtime"
	"testing"
	"time"
)

type benchStruct struct {
	ID      uint64            `sef:"id" json:"id"`
	Name    string            `sef:"name" json:"name"`
	Email   *string           `sef:"email" json:"email"`
	Active  bool              `sef:"active" json:"active"`
	Balance float64           `sef:"balance" json:"balance"`
	Tags    []string          `sef:"tags" json:"tags"`
	Meta    map[string]string `sef:"meta" json:"meta"`
	Joined  time.Time         `sef:"joined" json:"joined"`
}

func benchStructValue() benchStruct {
	return benchStruct{
		ID:      982451653,
		Name:    "benchmark subject",
		Email:   new("subject@example.com"),
		Active:  true,
		Balance: 1234.5625,
		Tags:    []string{"alpha", "beta", "gamma", "delta"},
		Meta:    map[string]string{"region": "ap-northeast-2", "tier": "gold", "ref": "d34db33f"},
		Joined:  time.Unix(1719100800, 0).UTC(),
	}
}

func benchUints() []uint64 {
	s := make([]uint64, 4096)
	for i := range s {
		s[i] = uint64(i) * 2654435761
	}

	return s
}

func benchFloats() []float64 {
	s := make([]float64, 4096)
	for i := range s {
		s[i] = float64(i) * 1.618033988749
	}

	return s
}

func benchStrings() []string {
	s := make([]string, 512)
	for i := range s {
		s[i] = "payload-item-with-some-length-" + string(rune('a'+i%26))
	}

	return s
}

func benchMap() map[string]uint32 {
	m := make(map[string]uint32, 64)
	for i := range uint32(64) {
		m["key-"+string(rune('a'+i%26))+string(rune('a'+(i/26)%26))+string(rune('0'+i%10))] = i * 7
	}

	return m
}

func benchEncode[T any](b *testing.B, value T) {
	b.Run("sef", func(b *testing.B) {
		data, err := Marshal(value)
		if err != nil {
			b.Fatal(err)
		}

		b.SetBytes(int64(len(data)))
		runtime.GC()

		for b.Loop() {
			if _, err := Marshal(value); err != nil {
				b.Fatal(err)
			}
		}

		b.ReportMetric(float64(len(data)), "bytes/msg")
	})

	b.Run("sef-append", func(b *testing.B) {
		buf, err := MarshalAppend(nil, value)
		if err != nil {
			b.Fatal(err)
		}

		b.SetBytes(int64(len(buf)))
		messageLength := len(buf)
		runtime.GC()

		for b.Loop() {
			buf = buf[:0]
			if buf, err = MarshalAppend(buf, value); err != nil {
				b.Fatal(err)
			}
		}

		b.ReportMetric(float64(messageLength), "bytes/msg")
	})

	b.Run("json", func(b *testing.B) {
		data, err := json.Marshal(value)
		if err != nil {
			b.Fatal(err)
		}

		b.SetBytes(int64(len(data)))
		runtime.GC()

		for b.Loop() {
			if _, err := json.Marshal(value); err != nil {
				b.Fatal(err)
			}
		}

		b.ReportMetric(float64(len(data)), "bytes/msg")
	})
}

func benchDecode[T any](b *testing.B, value T) {
	sefData, err := Marshal(value)
	if err != nil {
		b.Fatal(err)
	}
	jsonData, err := json.Marshal(value)
	if err != nil {
		b.Fatal(err)
	}

	b.Run("sef", func(b *testing.B) {
		b.SetBytes(int64(len(sefData)))
		runtime.GC()

		for b.Loop() {
			var out T
			if err := Unmarshal(sefData, &out); err != nil {
				b.Fatal(err)
			}
		}

		b.ReportMetric(float64(len(sefData)), "bytes/msg")
	})

	b.Run("json", func(b *testing.B) {
		b.SetBytes(int64(len(jsonData)))
		runtime.GC()

		for b.Loop() {
			var out T
			if err := json.Unmarshal(jsonData, &out); err != nil {
				b.Fatal(err)
			}
		}

		b.ReportMetric(float64(len(jsonData)), "bytes/msg")
	})
}

type benchFlatStruct struct {
	ID      uint64    `sef:"id" json:"id"`
	Name    string    `sef:"name" json:"name"`
	Email   *string   `sef:"email" json:"email"`
	Active  bool      `sef:"active" json:"active"`
	Balance float64   `sef:"balance" json:"balance"`
	Tags    []string  `sef:"tags" json:"tags"`
	Joined  time.Time `sef:"joined" json:"joined"`
}

func benchFlatStructValue() benchFlatStruct {
	s := benchStructValue()
	return benchFlatStruct{
		ID:      s.ID,
		Name:    s.Name,
		Email:   s.Email,
		Active:  s.Active,
		Balance: s.Balance,
		Tags:    s.Tags,
		Joined:  s.Joined,
	}
}

func BenchmarkEncodeStruct(b *testing.B) { benchEncode(b, benchStructValue()) }

func BenchmarkDecodeStruct(b *testing.B) { benchDecode(b, benchStructValue()) }

func BenchmarkEncodeFlatStruct(b *testing.B) { benchEncode(b, benchFlatStructValue()) }

func BenchmarkDecodeFlatStruct(b *testing.B) { benchDecode(b, benchFlatStructValue()) }

func BenchmarkEncodeUints(b *testing.B) { benchEncode(b, benchUints()) }

func BenchmarkDecodeUints(b *testing.B) { benchDecode(b, benchUints()) }

func BenchmarkEncodeFloats(b *testing.B) { benchEncode(b, benchFloats()) }

func BenchmarkDecodeFloats(b *testing.B) { benchDecode(b, benchFloats()) }

func BenchmarkEncodeStrings(b *testing.B) { benchEncode(b, benchStrings()) }

func BenchmarkDecodeStrings(b *testing.B) { benchDecode(b, benchStrings()) }

func BenchmarkEncodeMap(b *testing.B) { benchEncode(b, benchMap()) }

func BenchmarkDecodeMap(b *testing.B) { benchDecode(b, benchMap()) }

func BenchmarkDecodeAnyNested(b *testing.B) {
	value := make([][]*uint64, 32)
	for i := range value {
		value[i] = make([]*uint64, 16)
		for j := range value[i] {
			value[i][j] = new(uint64(i*len(value[i]) + j))
		}
	}

	data, err := Marshal(value)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(data)))

	for b.Loop() {
		var out any
		if err := Unmarshal(data, &out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeLargeElementSlice(b *testing.B) {
	type largeElement [64 << 10]byte
	data := append([]byte{typeArray, typeBytes, 32}, make([]byte, 32)...)
	b.ReportAllocs()

	for b.Loop() {
		var out []largeElement
		if err := Unmarshal(data, &out); err == nil {
			b.Fatal("expected element length error")
		}
	}
}

func BenchmarkDecodeLargeStrings(b *testing.B) {
	value := make([]string, 16)
	for i := range value {
		value[i] = string(make([]byte, 80<<10))
	}

	data, err := Marshal(value)
	if err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.SetBytes(int64(len(data)))

	for b.Loop() {
		var out []string
		if err := Unmarshal(data, &out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCompiled(b *testing.B) {
	b.Run("Struct", func(b *testing.B) { benchCompiled(b, benchStructValue()) })
	b.Run("FlatStruct", func(b *testing.B) { benchCompiled(b, benchFlatStructValue()) })
}

func benchCompiled[T any](b *testing.B, value T) {
	enc := MustCompileEncoder[T](MarshalOptions{})
	dec := MustCompileDecoder[T](UnmarshalOptions{})
	data, err := enc.Marshal(&value)
	if err != nil {
		b.Fatal(err)
	}

	b.Run("Marshal", func(b *testing.B) {
		for b.Loop() {
			if _, err := enc.Marshal(&value); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("MarshalAppend", func(b *testing.B) {
		dst := make([]byte, 0, len(data))
		for b.Loop() {
			if _, err := enc.MarshalAppend(dst, &value); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Unmarshal", func(b *testing.B) {
		for b.Loop() {
			var out T
			if err := dec.Unmarshal(data, &out); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkScalar(b *testing.B) {
	const value = uint64(1234)
	data, err := Marshal(value)
	if err != nil {
		b.Fatal(err)
	}

	b.Run("MarshalAppend", func(b *testing.B) {
		dst := make([]byte, 0, len(data))
		for b.Loop() {
			if _, err := MarshalAppend(dst, value); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Unmarshal", func(b *testing.B) {
		var out uint64
		for b.Loop() {
			if err := Unmarshal(data, &out); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkDecodeByteSlices(b *testing.B) {
	value := make([][]byte, 512)
	for i := range value {
		value[i] = make([]byte, 32)
	}

	data, err := Marshal(value)
	if err != nil {
		b.Fatal(err)
	}

	for _, name := range []string{"copy", "alias"} {
		b.Run(name, func(b *testing.B) {
			options := UnmarshalOptions{AliasBytes: name == "alias"}
			b.SetBytes(int64(len(data)))
			for b.Loop() {
				var out [][]byte
				if err := options.Unmarshal(data, &out); err != nil {
					b.Fatal(err)
				}
			}
		})
	}

	b.Run("compiled-alias", func(b *testing.B) {
		decoder := MustCompileDecoder[[][]byte](UnmarshalOptions{AliasBytes: true})
		b.SetBytes(int64(len(data)))
		for b.Loop() {
			var out [][]byte
			if err := decoder.Unmarshal(data, &out); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkValidate(b *testing.B) {
	data, err := Marshal(benchFlatStructValue())
	if err != nil {
		b.Fatal(err)
	}

	b.SetBytes(int64(len(data)))
	for b.Loop() {
		if err := Validate(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDecodeUnionStruct(b *testing.B) {
	type record struct {
		Dynamic    Union
		Registered unionTestValue
	}
	data, err := Marshal(record{Union{Variant: "flag", Value: true}, unionText("hello")})
	if err != nil {
		b.Fatal(err)
	}

	b.SetBytes(int64(len(data)))
	for b.Loop() {
		var out record
		if err := Unmarshal(data, &out); err != nil {
			b.Fatal(err)
		}
	}
}
