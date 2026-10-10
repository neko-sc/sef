# @neko-sc/sef

[![npm](https://img.shields.io/npm/v/@neko-sc/sef)](https://www.npmjs.com/package/@neko-sc/sef)

TypeScript implementation of SEF revision 1 (draft). It provides strict structural validation and schema-driven encoding and decoding; arbitrary JavaScript values are never encoded schemalessly.

This package is ESM-only and requires Node.js 24 or newer.

## Install

```sh
pnpm add @neko-sc/sef @neko-sc/time @neko-sc/uuid
```

## Usage

```ts
import { decode, encode, option, string, struct, uint64 } from '@neko-sc/sef';

const profile = struct({
	id: uint64,
	displayName: option(string)
});

const bytes = encode(profile, { id: 42n, displayName: 'Neko' });
const value = decode(profile, bytes);
```

## Type mapping

| SEF type                 | TypeScript value                                       |
| ------------------------ | ------------------------------------------------------ |
| bool                     | `boolean`                                              |
| uint8–uint32, int8–int32 | `number`                                               |
| uint64, int64            | `bigint`                                               |
| float32, float64         | `number`                                               |
| bytes                    | `Uint8Array`                                           |
| string                   | `string`                                               |
| option(T)                | `T \| null`                                            |
| array(T)                 | `T[]`                                                  |
| map(K, V)                | `Map<K, V>`                                            |
| timestamp                | `Time` from `@neko-sc/time`                            |
| duration                 | `Duration` (`bigint` nanoseconds) from `@neko-sc/time` |
| uuid                     | `UUID` from `@neko-sc/uuid`                            |
| any                      | `RawValue` as an `array(any)` element                  |
| union                    | `{ variant, value }` discriminated union               |
| raw                      | `RawValue` as a complete value                         |

## API

Primitive schemas are exported as `bool`, `uint8`, `uint16`, `uint32`, `uint64`, `int8`, `int16`, `int32`, `int64`, `float32`, `float64`, `bytes`, `string`, `timestamp`, `duration`, `uuid`, `any`, and `raw`.

`any` is descriptor-only and can be used only as the element schema of `array(any)`. `option`, `map`, `struct`, and `union` reject it when the schema is built, or, through `lazy`, when encoding or decoding first reaches the lazy schema; a value that never reaches it, such as an empty `map(string, lazy(() => any))`, is not rejected, and `encode(any, ...)` and `decode(any, ...)` always fail. Use `raw` for one complete `RawValue`, such as a dynamic map value, struct field, or union variant.

Schema objects are opaque tokens with no inspectable metadata. Build composite schemas with `option(inner)`, `array(element)`, `map(key, value)`, `struct(shape)`, and `union(variants)`. `Infer<typeof schema>` obtains the corresponding TypeScript type.

```ts
const node = union({
	text: struct({ content: string }),
	image: struct({ source: string })
});
```

`Infer<typeof node>` is the discriminated union `{ variant: 'text'; value: { content: string } } | { variant: 'image'; value: { source: string } }`. Typed decode rejects unknown variants; wire-level `validate()` accepts any structurally valid variant.

Use `lazy(() => schema)` to defer recursive references, for example document trees. Recursive schemas must pass through a container or union; direct lazy-resolution and descriptor cycles are rejected.

Use `field(schema, wireKey)` to separate a property name from its string wire key, or `field(schema, key(uint16, 1))` for a fixed-width integer wire key. All eight signed and unsigned integer schemas are supported, and struct fields are sorted by complete encoded key bytes.

- `encode(schema, value, options?)` produces one complete canonical SEF value.
- `decode(schema, input, options?)` requires the wire descriptor to match the schema and consumes the entire input.
- `validate(input, options?)` performs schema-free structural validation.
- `RawValue` validates and preserves one complete encoded value byte-for-byte.
- `f32(value)` explicitly opts into lossy binary32 narrowing.

Encode options accept `maxDepth` (default 32, same validation as decode). The encoder applies the decoder's depth rule, so a value that `encode(schema, value, { maxDepth })` accepts never exceeds the same `maxDepth` when decoded; the other decode limits (`maxElements`, `maxTotalElements`, `maxByteLength`) are enforced independently. Under that rule, maps, structs, arrays, unions, and options (including `null`) each add one nesting level; a value head may hold at most `maxDepth` option/array descriptor bytes, limited separately from value nesting; and a `RawValue` counts from the depth where it is embedded. Options never change the encoded bytes.

Decode options control unknown struct keys and resource limits. Unknown struct keys are skipped after full validation by default; set `rejectUnknownKeys: true` to reject them.

The defaults are `maxDepth: 32`, `maxElements: 131072`, `maxTotalElements: 262144`, and `maxByteLength: 67108864` (64 MiB). `maxElements` applies separately to each array, map, or struct. `maxTotalElements` limits the sum of all array elements, map entries, struct fields, and containers visited during one `decode()` or `validate()` call; when omitted, it defaults to twice `maxElements`. Every provided limit must be a positive finite integer; explicit zero or negative values throw `RangeError`, while omitted limits use their defaults.

## Encoded result ownership

For small values, `encode()` returns a `Uint8Array` carved from a shared 64 KiB backing `ArrayBuffer`, similar to Node.js's `Buffer` pool. Results never overlap, but multiple results may share that buffer. Always respect the result's `byteOffset` and `byteLength`; never read `result.buffer` directly. Use `result.slice()` before transferring it, persisting its `.buffer`, or writing into the backing buffer.

Module state, including the result slab and schema plan caches, is local to each worker. It is not shared across threads or workers.

## Map key identity

Decoded `bytes` map keys are `Uint8Array` objects, so JavaScript `Map` lookups use object identity rather than byte content. To find a key by content, compare entries explicitly:

```ts
const wanted = Uint8Array.of(1, 2);
const entry = [...decodedMap].find(
	([key]) => key.length === wanted.length && key.every((byte, index) => byte === wanted[index])
);
```

## Canonical numbers

SEF canonicalizes floating-point values: `-0` encodes as `+0`, and all NaN values encode with one canonical bit pattern. Consequently, `Object.is(decode(float64, encode(float64, -0)), -0)` is false, while decoded NaN still satisfies `Number.isNaN()`.

## Schema evolution

Struct fields are required. To add a field safely, deploy writers that include it before readers that require it. To remove a field, deploy readers that no longer require it before writers stop sending it. Readers skip fully validated unknown fields by default.

## Limitations

- Encoding always requires a schema; there is no schemaless value inference.
- Nested options are intentionally unsupported by schema combinators.
- `option(any)`, `option(raw)`, `array(uint8)`, and `array(raw)` are unsupported. Use `bytes` for byte sequences and `array(any)` for dynamic arrays.
- `any` is unsupported as a map value, struct field, or union variant. Use `raw` there.
- 64-bit integers and durations use `bigint`.
- Use `RawValue` as the dynamic and lossless escape hatch.

## Conformance

From this directory:

```sh
pnpm install
pnpm check
```

The test suite validates every revision-1 valid and invalid vector, VLQ vectors, typed encode/decode and byte-identical round trips, schema evolution behavior, and compile-only inference constraints.
