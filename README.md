# SEF

SEF (SEF Encoding Format) is a self-describing, deterministic binary format, with schema-driven typed codecs provided by its implementations. Each value has one canonical encoding, and conforming decoders strictly validate the complete input rather than accepting alternate representations.

The specification is currently revision 1, a working draft.

Use SEF when byte-identical output matters for signing, hashing, content-addressing, or deduplication, and when a small, closed specification is preferable to extensibility. Use CBOR when you need a broad self-describing data model or standardized extension ecosystem; use Protobuf when you need mature schema evolution, code generation, and cross-service tooling.

The wire format is defined by [RFC.md](RFC.md). Implementations:

- [Go](go/) — [`github.com/neko-sc/sef/go`](https://pkg.go.dev/github.com/neko-sc/sef/go)
- [TypeScript](ts/) — [`@neko-sc/sef`](https://www.npmjs.com/package/@neko-sc/sef)
- [Kotlin/JVM](kotlin/) — [`sc.neko:sef`](https://central.sonatype.com/artifact/sc.neko/sef)

All three implementations provide canonical encoding, strict validation, typed encoding and decoding, scalar and container types, tagged timestamps/durations/UUIDs, and unions (`0x42 name_len(VLQ) name(UTF-8, at least 1 byte) value(complete self-describing value)`) for discriminated values and sealed hierarchies. Unions cannot be map keys; `option(union)` and `array(union)` are valid. All implementations conform against the shared vectors in [`tests/vectors.json`](tests/vectors.json). Go exposes dynamic and registered interface unions. TypeScript exposes opaque schemas with typed unions, recursion, and renamed or integer struct keys. Kotlin supports sealed hierarchies, enums, serializable objects, and integer property keys. The TypeScript and Kotlin typed APIs deliberately omit nested options and heterogeneous-key maps; these values remain supported by validation and raw-value APIs. This is an intentional language profile, not a wire-format difference.

SEF is available under the [MIT License](LICENSE).
