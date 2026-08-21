# sef (Go)

[![Go Reference](https://pkg.go.dev/badge/github.com/neko-sc/sef/go.svg)](https://pkg.go.dev/github.com/neko-sc/sef/go)

Reference implementation of SEF revision 1 (draft). Module `github.com/neko-sc/sef/go`, package `sef`.

## Install

```sh
go get github.com/neko-sc/sef/go@latest
```

The corresponding VCS tag is `go/vX.Y.Z`.

## Usage

```go
data, err := sef.Marshal(value)
err = sef.Unmarshal(data, &value)
err = sef.Validate(data) // structural validation only
err = sef.Options{RejectUnknownKeys: true}.Unmarshal(data, &value)
```

Encoding has no options: SEF is deterministic, so the value fully determines the bytes. `Options` configures decoding only. The defaults are `MaxDepth: 32`, `MaxElements: 131072` per array or map, `MaxTotalElements: 262144` cumulatively, and `MaxByteLength: 67108864` (64 MiB) per string or bytes value. A zero limit selects its default; `MaxTotalElements` then defaults to twice `MaxElements`. Negative limits and invalid decode targets return plain errors, not `EncodeError`. `Marshal`, `MarshalAppend`, `Unmarshal`, `Validate`, and `Options` methods are safe for concurrent use.

## Type mapping

| Go | SEF |
|---|---|
| `bool`, fixed-width ints, `float32/64`, `string` | same-width core types (`int`→int64, `uint`→uint64) |
| `[]byte`, `[N]byte` | bytes |
| `*T` | option(T) — nil is None |
| `[]T`, `[N]T` | array(T); `[]any` is array(any) |
| `map[K]V`, struct | map — struct keys come from the `sef:"name"` tag or field name |
| `sef.Union`, registered non-empty interface | union |
| `time.Time`, `time.Duration`, `uuid.UUID` | tags 0–2 (timestamps decode as UTC) |
| `sef.Raw`, `Marshaler`/`Unmarshaler` | any complete value |

Structs always encode every exported field (no `omitempty` — absence must be written as present-with-None). Embedded structs are not flattened; they encode under their field name. String keys use `sef:"name"`; fixed-width integer keys use tags such as `sef:"1,key=uint16"`, with all eight signed and unsigned widths supported. Mixed string and integer keys are sorted by their complete canonical encoded bytes. Nil and empty slices or maps are not distinguished on the wire; use `*T`/option when presence matters. Decoding into `any` produces typed values: options as pointers, arrays as typed slices, maps as `map[any]any`, and unions as `sef.Union{Variant string; Value any}`. Bytes keys up to 32 bytes surface as `[N]byte`; larger bytes keys use the comparable `sef.BytesKey` representation and expose their bytes through `Bytes()`.

Register a closed non-empty interface union before its first use:

```go
sef.RegisterUnion[Node](
    sef.Variant[*TextNode]("text"),
    sef.Variant[*ImageNode]("image"),
)
```

Registration is write-once and panics on invalid registration, following the `gob.Register` convention. Pointer variants encode the pointee value; a nil pointer variant is an encode error. Decoding an unknown wire variant into the registered interface returns `DecodeError`. Union encoding requires a statically interface-typed position — a struct field, slice element, or map value declared as the interface. Passing an interface value directly to `Marshal` encodes the dynamic concrete type instead, because `Marshal(v any)` cannot observe the static type; wrap the value (e.g. in a struct field) or use `sef.Union` explicitly for top-level union messages.

`Marshaler` and `Unmarshaler` customize complete values through `MarshalSEF() ([]byte, error)` and `UnmarshalSEF([]byte) error`. Like `Raw`, they are valid only in full-value positions, not under typed array or option descriptors or as map keys. The encoder validates hook output as exactly one canonical value. Data passed to `UnmarshalSEF` aliases the input and must be copied if retained.

## Conformance and benchmarks

`go test ./...` runs the language-neutral suite from `testdata/vectors.json` (encode, decode, reject, VLQ) plus fuzz seeds that cross-check `Validate`, `Unmarshal`, and byte-identical re-encode. A repository-only test checks that this module-local copy remains byte-identical to `../tests/vectors.json`.

The repository includes benchmarks comparing SEF with `encoding/json`; run them with `go test -bench=. -benchmem ./...`.
