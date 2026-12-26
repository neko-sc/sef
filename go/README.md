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
err = sef.UnmarshalOptions{RejectUnknownKeys: true}.Unmarshal(data, &value)
data, err = sef.MarshalOptions{MaxDepth: 64}.Marshal(value)
```

`MarshalOptions` and `UnmarshalOptions` configure limits; they never change the bytes, which the value alone determines. `UnmarshalOptions.MaxDepth` bounds nesting: maps (including structs), typed arrays, unions, and options (Some or None) each add one level, and a value head may hold at most `MaxDepth` option/array descriptor bytes. `MarshalOptions.MaxDepth` uses the same accounting, so output produced under `MarshalOptions{MaxDepth: N}` is accepted by a decoder with `MaxDepth: N` as far as depth is concerned; the other decoder limits are not enforced when encoding. `Raw` and `Marshaler` output must be exactly one valid canonical value; its depth counts from the position where it is embedded, and the element and byte-length limits do not apply to it. Package-level `Marshal`, `MarshalAppend`, `Unmarshal`, and `Validate` use the defaults: `MaxDepth: 32`, `MaxElements: 131072` per array or map, `MaxTotalElements: 262144` cumulatively, and `MaxByteLength: 67108864` (64 MiB) per string or bytes value. A zero limit selects its default; `MaxTotalElements` then defaults to twice `MaxElements`. Negative limits and invalid decode targets return plain errors, not `EncodeError`. `Marshal`, `MarshalAppend`, `Unmarshal`, `Validate`, and the methods of both option types are safe for concurrent use.

### Reusing plans and input buffers

Both option types accept a `Planner` pointer. Nil uses the package cache. A zero-value `sef.Planner` gives you isolated caches; do not copy it after first use. `sef.NewPlanner(sef.PlannerOptions{MaxDynamicDecodePlans: 128})` sets the FIFO limit for wire-derived plans used by `any` (default 64). Union registrations remain global.

```go
var plans sef.Planner
enc := sef.MustCompileEncoder[Record](sef.MarshalOptions{Planner: &plans})
dec := sef.MustCompileDecoder[Record](sef.UnmarshalOptions{Planner: &plans})
data, err := enc.MarshalAppend(buf[:0], &record)
if err == nil {
    err = dec.Unmarshal(data, &result)
}
```

`CompileEncoder[T]` and `CompileDecoder[T]` return a handle and an error; the `MustCompile` variants panic on error. Unlike `Marshal` and `Unmarshal`, compilation validates every reachable type eagerly, rejecting unsupported element or pointee types even when a nil pointer or empty container would succeed lazily. Planners and compiled handles are safe for concurrent use. `enc.Marshal(&record)` and `MarshalAppend` encode `T` itself, not an option. Compile `*T` for a top-level option. Decoding commits only after validating the entire message.

By default decoded bytes are copied. `UnmarshalOptions{AliasBytes: true}` lets `[]byte` and `Raw` share the input with capacity limited to length. Mutations are visible in both directions; keep the input unchanged and do not recycle it while retaining those slices. Retaining even one non-empty aliased slice pins the entire input. In copy mode, retaining one element of a `[][]byte` can keep up to 1 MiB of shared backing storage alive. Strings never alias the input.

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

Structs always encode every exported field (no `omitempty` — absence must be written as present-with-None). String keys use `sef:"name"`; fixed-width integer keys use tags such as `sef:"1,key=uint16"`, with all eight signed and unsigned widths supported. Mixed string and integer keys are sorted by their complete canonical encoded bytes. Nil and empty slices or maps are not distinguished on the wire; use `*T`/option when presence matters. Decoding into `any` produces typed values: options as pointers, arrays as typed slices, maps as `map[any]any`, and unions as `sef.Union{Variant string; Value any}`. Bytes keys up to 32 bytes surface as `[N]byte`; larger bytes keys use the comparable `sef.BytesKey` representation and expose their bytes through `Bytes()`.

### Embedded structs

Untagged embedded structs and pointers to structs flatten recursively into the containing struct's key space, following `encoding/json/v2`-style field selection. A tagged embedded field remains nested under its declared key. Shallower fields shadow deeper fields, and a sole tagged field wins an equal-depth conflict; other equal-depth conflicts are errors rather than silently omitted. Encoding fails if a promoted field is reached through a nil embedded pointer. Custom SEF methods follow Go method sets as in `encoding/json/v2`, including promoted methods. A type with custom SEF methods cannot be an untagged embedded field of a struct that is encoded structurally.

Register a closed non-empty interface union before its first use:

```go
sef.RegisterUnion[Node](
    sef.Variant[*TextNode]("text"),
    sef.Variant[*ImageNode]("image"),
)
```

Registration is write-once and panics on invalid registration, following the `gob.Register` convention. Pointer variants encode the pointee value; a nil pointer variant is an encode error. Decoding an unknown wire variant into the registered interface returns `DecodeError`. Union encoding requires a statically interface-typed position — a struct field, slice element, or map value declared as the interface. Passing an interface value directly to `Marshal` encodes the dynamic concrete type instead, because `Marshal(v any)` cannot observe the static type; compile `sef.CompileEncoder[Node]`, wrap the value (e.g. in a struct field), or use `sef.Union` explicitly for top-level union messages.

`Marshaler` and `Unmarshaler` customize complete values through `MarshalSEF() ([]byte, error)` and `UnmarshalSEF([]byte) error`. Like `Raw`, they are valid only in full-value positions, not under typed array or option descriptors or as map keys. The encoder validates hook output as exactly one canonical value, counting its depth at the embedding position. Data passed to `UnmarshalSEF` aliases the input and must be copied if retained.

## Conformance and benchmarks

`go test ./...` runs the language-neutral suite from `testdata/vectors.json` (encode, decode, reject, VLQ) plus fuzz seeds that cross-check `Validate`, `Unmarshal`, and byte-identical re-encode. A repository-only test checks that this module-local copy remains byte-identical to `../tests/vectors.json`.

The repository includes benchmarks comparing SEF with `encoding/json`; run them with `go test -bench=. -benchmem ./...`.
