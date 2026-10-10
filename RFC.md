# SEF: SEF Encoding Format

**Revision:** 1 (draft)
**Status:** Working draft — normative once frozen

---

## Abstract

The SEF Encoding Format (SEF) is a self-describing binary serialization format in which every value has exactly one valid encoding. Encoders MUST produce that encoding; decoders MUST reject every alternative. This property makes byte-level comparison, content addressing, hashing, and signing of encoded values well-defined without a canonicalization step, and eliminates decoder heuristics as a source of interoperability failure.

This document defines the SEF data model, the wire format, canonical-form rules, conformance requirements for encoders and decoders, and the closed extension-type registry.

## Status of This Document

This is revision 1. The type byte registry and the extension tag registry are defined exclusively by revisions of this document (see [Section 7](#7-extension-types-tags)).

---

## 1. Introduction

SEF is inspired by CBOR ([RFC 8949]) but makes a different set of trade-offs. Where CBOR offers a deterministic encoding as an optional profile, SEF has no non-deterministic mode: the canonical form is the only form. Where CBOR packs small values into the initial byte and selects the shortest integer width, SEF keeps the type byte separate and gives every type a fixed layout, trading a small amount of space for branch-free, bulk-copyable decoding of fixed-width data.

### 1.1. Design Goals

1. **Explicit types.** `uint8` and `uint32` are distinct wire types, not encoding hints for a single integer space. The type byte fully determines the payload layout. There is no shortest-width rule; the schema, not the value, selects the type.
2. **Determinism.** For every (type, value) pair there is exactly one valid byte sequence. Any input that is not that byte sequence for some value is invalid.
3. **Self-description.** A well-formed message can be structurally decoded without an external schema. Schemas add meaning and validation; they are never required to parse.
4. **No indefinite lengths.** All variable-length data is preceded by its length or element count. Encoders know sizes up front; decoders never scan for terminators.
5. **Typed absence.** There is no untyped null. Absence is `option(T, None)`, which carries the type the value would have had.

### 1.2. Non-Goals

- **Lossless transcoding of arbitrary JSON.** JSON's untyped numbers, untyped `null`, and freely heterogeneous arrays have no direct SEF equivalent by design. Mapping JSON into SEF requires a schema that assigns concrete types.
- **Streaming of partially known data.** SEF has no indefinite-length encodings. A value's size must be known before its container's count is written.
- **Graphs.** SEF represents trees. Circular references are not expressible (see [Section 10.3](#103-circular-references)).
- **Schema definition language.** Schema evolution rules are normative ([Section 9](#9-schema-evolution)); how schemas are declared is out of scope.
- **Message streams.** A SEF message is exactly one value ([Section 3.1](#31-message-framing)). Framing multiple messages is an application or transport concern.

### 1.3. Terminology and Conventions

The key words "MUST", "MUST NOT", "REQUIRED", "SHALL", "SHALL NOT", "SHOULD", "SHOULD NOT", "RECOMMENDED", "NOT RECOMMENDED", "MAY", and "OPTIONAL" in this document are to be interpreted as described in BCP 14 [RFC 2119] [RFC 8174] when, and only when, they appear in all capitals.

- **Message**: a complete unit of SEF input — exactly one value.
- **Value**: a type byte followed by its payload.
- **Payload**: the bytes following a type byte (or, inside containers, following the container's shared type descriptor), laid out as the type prescribes.
- **Type descriptor**: a recursive, byte-level description of a type, used where a type is stated once for many payloads ([Section 5](#5-type-descriptors)).
- **Reject**: abort decoding and report an error for the entire message. Rejection is never partial; there is no error recovery within a message.

Hex byte sequences in this document are written space-separated, e.g. `12 E8 03 00 00`.

---

## 2. Data Model

A SEF value is one of:

- a **boolean**;
- an **option**: `Some(v)` where `v` is a value of a stated inner type, or `None` of a stated inner type;
- an **unsigned integer** of width 8, 16, 32, or 64 bits;
- a **signed integer** (two's complement) of width 8, 16, 32, or 64 bits;
- a **binary floating-point number** of width 32 or 64 bits (IEEE 754 [IEEE754]);
- a **byte string** (opaque octets);
- a **text string** (Unicode text encoded as UTF-8);
- a **typed array**: a sequence of elements sharing one element type, which MAY be `any` ([Section 5.2](#52-the-any-descriptor));
- a **map**: an ordered set of key-value pairs with scalar keys;
- a **union**: a variant name paired with one value;
- a **tagged value**: a semantic type from the closed registry with a fixed inner layout ([Section 7](#7-extension-types-tags)).

Two values are equal if and only if their encodings are byte-identical. Note that equality is defined per (type, value) pair: `uint8(5)` and `uint32(5)` are different values with different encodings, even though an application schema may consider them to carry the same number. Systems that rely on byte comparison (content addressing, signatures, deduplication) MUST agree on the schema — including integer widths and the choice between `array(T)` and `array(any)` — for such comparisons to be meaningful.

---

## 3. Wire Format

### 3.1. Message Framing

A well-formed SEF message is exactly one value.

- Decoders MUST consume the entire input. Bytes remaining after the value are an error.
- Truncated input — the input ends before the value is complete — is an error.

There is no magic number, version header, or envelope. Format identification and multi-message framing are the responsibility of the surrounding protocol or storage layer.

### 3.2. Value Encoding

Every value is encoded as:

```
type_byte [payload]
```

The type byte fully determines how to parse the payload. Inside values with a shared type descriptor (typed arrays and option payloads), payloads appear without repeating the type byte.

### 3.3. Byte Order

All fixed-width multi-byte payloads — integers, floating-point values, and the fixed-width fields inside tag payloads — are encoded **little-endian**.

Byte order affects only how the bytes of one fixed-width value are assembled into a number. Values are always read from the stream front to back; streaming decoding is unaffected.

VLQ ([Section 3.4](#34-variable-length-quantities)) is a byte-oriented encoding and is not affected by this rule. The UUID tag payload is a byte sequence, not an integer, and is likewise unaffected ([Section 7.3.3](#733-tag-2--uuid)).

*Rationale: mainstream CPUs are little-endian; fixed-width scalars decode as plain loads, and a typed array of fixed-width elements can be bulk-copied to and from native memory without per-element byte swapping.*

### 3.4. Variable-Length Quantities

All lengths and counts use the offset-carrying VLQ encoding (as used in Git's packfile format). Each group of 7 value bits is carried in one byte; the most significant group comes first; the high bit of each byte is a continuation flag (1 = more bytes follow). Multi-byte encodings subtract an offset such that every value has exactly one representation.

Encoding:

```
encode_vlq(n):
  buf = [n & 0x7F]
  n >>= 7
  while n > 0:
    n -= 1
    buf.prepend(0x80 | (n & 0x7F))
    n >>= 7
  return buf
```

Decoding:

```
decode_vlq(stream):
  n = 0
  loop:
    byte = stream.read_byte()
    n = (n << 7) | (byte & 0x7F)
    if byte & 0x80 == 0:
      if n > 0xFFFFFFFF: reject   # exceeds maximum
      return n
    n += 1
    if n > 0xFFFFFFFF: reject     # exceeds maximum
```

#### 3.4.1. Ranges

| Bytes | Range                        |
|-------|------------------------------|
| 1     | 0 – 127                      |
| 2     | 128 – 16,511                 |
| 3     | 16,512 – 2,113,663           |
| 4     | 2,113,664 – 270,549,119      |
| 5     | 270,549,120 – 34,630,287,487 |

The offset construction makes overlong forms unrepresentable: no separate canonicality check is needed. The encoding is prefix-free: no valid VLQ is a proper prefix of another.

#### 3.4.2. Maximum Value

A VLQ value MUST NOT exceed 2³² − 1 (4,294,967,295). Decoders MUST reject VLQ values that exceed this limit. Together with the ranges above, this bounds any VLQ to at most 5 bytes.

Decoders MUST use an accumulator wider than 32 bits, or bounds-check before each shift: on a hostile stream of continuation bytes, the intermediate value overflows 32-bit arithmetic before the limit check fires ([Section 11.1](#111-hostile-input)).

### 3.5. Type Byte Registry

```
Core (0x00–0xBF):

0x00        (reserved)
0x01        bool
0x02        any            (descriptor-only; invalid as a value type byte)
0x03        option
0x04–0x0F   (reserved)

0x10        uint8
0x11        uint16
0x12        uint32
0x13        uint64
0x14–0x17   (reserved)

0x18        int8
0x19        int16
0x1A        int32
0x1B        int64
0x1C–0x1F   (reserved)

0x20        float32
0x21        float64
0x22–0x2F   (reserved)

0x30        bytes
0x31        string
0x32–0x3F   (reserved)

0x40        typed array
0x41        map
0x42        union
0x43–0x4F   (reserved)

0x50–0xBF   (reserved)

Extension (0xC0–0xFF):

0xC0–0xCF   tag 0–15
0xD0–0xFF   (reserved — future tag forms)
```

The type byte space has two tiers:

- **Core types** (`0x00`–`0xBF`): the structural vocabulary of the format. Every conformant decoder implements all assigned core types of the revision it targets. Unassigned bytes in this range are reserved for future core types.
- **Extension types** (`0xC0`–`0xFF`): tags — semantic types layered on fixed payloads ([Section 7](#7-extension-types-tags)).

Encoders MUST NOT emit reserved type bytes. Decoders MUST reject them. Assigning a reserved byte — core or extension — is a reader-breaking change: decoders that understand the new revision MUST be deployed before any encoder emits it.

---

## 4. Type Encodings

### 4.1. Bool

| Type byte | Name | Payload |
|-----------|------|---------|
| `0x01`    | bool | 1 byte  |

Payload `0x00` = false, `0x01` = true. Decoders MUST reject any other payload byte.

The value lives in the payload rather than the type byte so that bool has a type descriptor and composes with options and typed arrays like every other type.

### 4.2. Option

| Type byte | Name   | Payload                                        |
|-----------|--------|------------------------------------------------|
| `0x03`    | option | type_descriptor + presence(1 byte) + [payload] |

Option represents typed absence. Every absent value carries the type it would have had.

```
option(T, Some(v)):  0x03 [descriptor(T)] 0x01 [payload of v]
option(T, None):     0x03 [descriptor(T)] 0x00
```

- The presence byte is `0x01` (Some) or `0x00` (None). Decoders MUST reject any other value.
- When present, the payload follows the inner type's encoding rules without repeating any part of the type descriptor. For composite inner types this omission is recursive: the payload of a nested option is its presence byte and (if present) payload; the payload of a nested typed array is its count and element payloads. All type structure was already stated in the outer descriptor ([Section 5.1](#51-grammar)).
- The inner descriptor is recursive: options of options, options of typed arrays, options of maps, options of unions, and options of tagged types are all valid. `option(any)` is invalid ([Section 5.2](#52-the-any-descriptor)).

Examples:

```
option(uint32, Some(42)):                03 12 01 2A 00 00 00
option(uint32, None):                    03 12 00
option(option(uint32), Some(Some(42))):  03 03 12 01 01 2A 00 00 00
option(option(uint32), Some(None)):      03 03 12 01 00
option(option(uint32), None):            03 03 12 00
```

### 4.3. Unsigned Integers

| Type byte | Name   | Payload          |
|-----------|--------|------------------|
| `0x10`    | uint8  | 1 byte           |
| `0x11`    | uint16 | 2 bytes, LE      |
| `0x12`    | uint32 | 4 bytes, LE      |
| `0x13`    | uint64 | 8 bytes, LE      |

All payload bit patterns are valid. There is no shortest-width rule: `uint32(5)` is encoded in 4 payload bytes and is a different value from `uint8(5)`.

### 4.4. Signed Integers

Two's complement.

| Type byte | Name  | Payload     |
|-----------|-------|-------------|
| `0x18`    | int8  | 1 byte      |
| `0x19`    | int16 | 2 bytes, LE |
| `0x1A`    | int32 | 4 bytes, LE |
| `0x1B`    | int64 | 8 bytes, LE |

All payload bit patterns are valid.

### 4.5. Floating Point

IEEE 754 binary32 and binary64, with canonicalization.

| Type byte | Name    | Payload     |
|-----------|---------|-------------|
| `0x20`    | float32 | 4 bytes, LE |
| `0x21`    | float64 | 8 bytes, LE |

Bit patterns below are IEEE 754 representations; on the wire they are serialized little-endian.

#### 4.5.1. Canonicalization

- **Negative zero** MUST be encoded as positive zero. Encoders MUST clear the sign bit; decoders MUST reject the negative-zero bit pattern.
  - float32: `0x00000000` only; reject `0x80000000`.
  - float64: `0x0000000000000000` only; reject `0x8000000000000000`.
- **NaN** has exactly one canonical bit pattern per width. Encoders MUST emit it; decoders MUST reject every other NaN pattern (any pattern with all exponent bits set and a nonzero significand, other than the canonical one).
  - float32: `0x7FC00000` (quiet, positive, zero payload).
  - float64: `0x7FF8000000000000` (quiet, positive, zero payload).
- **Infinities** are valid, distinct values.
  - float32: `+Inf` = `0x7F800000`, `−Inf` = `0xFF800000`.
  - float64: `+Inf` = `0x7FF0000000000000`, `−Inf` = `0xFFF0000000000000`.

All other bit patterns (normal, subnormal) are valid and carried verbatim.

### 4.6. Bytes

| Type byte | Name  | Payload            |
|-----------|-------|--------------------|
| `0x30`    | bytes | length(VLQ) + data |

The payload data is opaque. Length is the octet count.

A byte sequence has exactly one SEF representation: this type. Typed arrays of `uint8` are prohibited to preserve that uniqueness ([Section 5.3](#53-descriptor-restrictions)).

### 4.7. String

| Type byte | Name   | Payload             |
|-----------|--------|---------------------|
| `0x31`    | string | length(VLQ) + UTF-8 |

- Length is the octet count of the UTF-8 data, not the character count.
- The payload MUST be well-formed UTF-8 [RFC 3629]. Decoders MUST reject invalid sequences, including surrogate code points and overlong encodings.
- **Unicode normalization is out of scope.** SEF compares strings — including map keys — as raw bytes. Canonically equivalent but differently normalized strings (e.g. NFC vs NFD) are distinct values and distinct map keys. Applications requiring normalization-insensitive semantics MUST normalize before encoding.

### 4.8. Typed Array

| Type byte | Name        | Payload                                   |
|-----------|-------------|-------------------------------------------|
| `0x40`    | typed array | type_descriptor + count(VLQ) + N payloads |

```
0x40 [descriptor(T)] count [payload₁] [payload₂] … [payloadₙ]
```

All elements share the element type `T`, stated once. Each element payload follows `T`'s encoding rules without repeating any part of the type descriptor — recursively, per [Section 5.1](#51-grammar). `count` is the number of elements, which for variable-size element types is unrelated to the byte length; the payload sequence has no terminator and its total size emerges from decoding.

The element descriptor is recursive: `array(option(uint32))`, `array(array(string))`, `array(map)`, `array(union)`, and `array(timestamp)` are all valid. Two restrictions apply — no `uint8` element descriptor and heterogeneity only via `any` — defined in [Section 5.3](#53-descriptor-restrictions).

Examples:

```
array(uint32, [1, 2, 3]):            40 12 03  01 00 00 00  02 00 00 00  03 00 00 00
array(option(uint32),
      [Some(42), None, Some(7)]):    40 03 12 03  01 2A 00 00 00  00  01 07 00 00 00
array(string, ["hi", "bye"]):        40 31 02  02 68 69  03 62 79 65
array(bytes, [[01 02], [03]]):       40 30 02  02 01 02  01 03
array(any, [uint8(1), "x"]):         40 02 02  10 01  31 01 78
```

### 4.9. Map

| Type byte | Name | Payload                       |
|-----------|------|-------------------------------|
| `0x41`    | map  | count(VLQ) + N key-value pairs |

```
0x41 count [key₁ value₁] [key₂ value₂] … [keyₙ valueₙ]
```

- `count` is the number of key-value pairs.
- Keys and values are full self-describing values, each with its own type byte. Values may be of any type, so maps are inherently heterogeneous; the `any` descriptor has no role in maps.

#### 4.9.1. Key Types

Map keys are restricted to scalar types:

| Allowed  | Type bytes    |
|----------|---------------|
| bool     | `0x01`        |
| uint8–64 | `0x10`–`0x13` |
| int8–64  | `0x18`–`0x1B` |
| bytes    | `0x30`        |
| string   | `0x31`        |

Decoders MUST reject any other key type, including:

- `option` — absence as a key is meaningless;
- `float32` / `float64` — NaN breaks equality semantics;
- `typed array` / `map` / `union` — recursive key comparison is complex and rarely useful;
- tagged values — no currently defined tag permits key usage.

#### 4.9.2. Key Ordering

Map entries MUST be sorted by their complete encoded key — type byte followed by payload — compared as raw bytes, lexicographic ascending. Duplicate keys (byte-identical encoded keys) are prohibited. Decoders MUST reject maps whose keys are out of order or duplicated.

This single rule has the following consequences; they are implications, not additional rules:

- Keys group by type byte first, since it is the first byte compared.
- `string` and `bytes` keys sort shortlex: the VLQ length prefix is compared before content, so shorter keys precede longer ones (`"z"` < `"ab"`).
- Integer keys sort by their little-endian encoded bytes — least significant byte first. This is not numeric order: `uint32(256)` (`00 01 00 00`) sorts before `uint32(1)` (`01 00 00 00`). Implementations MUST NOT sort integer keys numerically. The ordering exists to make the canonical form a plain byte comparison, not to be human-meaningful.
- VLQ is prefix-free, so no encoded key is a proper prefix of another: comparison always terminates at a differing byte or exact equality.

Encoders sort pre-encoded key bytes. Decoders verify order with one byte comparison per adjacent key pair; no key decoding is required for the order check.

### 4.10. Union

| Type byte | Name  | Payload                                        |
|-----------|-------|------------------------------------------------|
| `0x42`    | union | name_length(VLQ) + name(UTF-8) + one value |

A complete union value and a union payload under an enclosing descriptor are encoded as:

```
complete value:  0x42 name_length name_utf8 [value]
payload:              name_length name_utf8 [value]
```

A union pairs a variant name with exactly one value. The wire format is open: any valid variant name may carry any value, as map values may be of any type. Typed codecs impose a closed set of variant names and corresponding value types at the schema layer. Unions are intended for discriminated unions, sealed hierarchies, and polymorphic document nodes.

#### 4.10.1. Variant Name

- `name_length` is the octet count of the UTF-8 name, not the character count, and MUST be at least 1. An empty variant name is invalid.
- The name MUST be well-formed UTF-8 [RFC 3629], under the same rules as strings ([Section 4.7](#47-string)). Decoders MUST reject invalid sequences, including surrogate code points, overlong encodings, and truncated sequences.
- Unicode normalization is out of scope. Variant names are compared as raw bytes; canonically equivalent but differently normalized names are distinct variants.
- The string/bytes length limit applies to the encoded UTF-8 octet length ([Section 10.2](#102-recommended-limits)).

#### 4.10.2. Child Value

The child is one complete self-describing SEF value, including its type byte. It may be of any value type, including another union. A union adds one level of value depth; its child counts by its own type ([Section 10.2.1](#1021-nesting-depth)).

`option(union)` (`03 42`) and `array(union)` (`40 42`) are valid descriptors. Under either descriptor, the union payload omits `0x42`, but its child remains a complete self-describing value.

#### 4.10.3. Canonicality

The name length uses canonical VLQ, the name is non-empty well-formed UTF-8, and the child value MUST itself be canonical. There is no name registry, normalization, or ordering rule at the wire level. A union contains exactly one child value; it MUST NOT contain trailing bytes as part of its payload.

A union is not a legal map key type. Decoders MUST reject `0x42` in a map-key position ([Section 4.9.1](#491-key-types)).

Examples:

```
union("a", uint8(7)):                  42 01 61 10 07
union("ok", string("hi")):             42 02 6F 6B 31 02 68 69
option(union, Some(union("a", 7))):    03 42 01 01 61 10 07
array(union, [("a", 7), ("b", "x")]): 40 42 02  01 61 10 07  01 62 31 01 78
union("x", union("y", true)):          42 01 78 42 01 79 01 01
```

---

## 5. Type Descriptors

A type descriptor is a recursive byte-level description of a type, used where a type is stated once and payloads follow without type bytes: typed array element types and option inner types.

### 5.1. Grammar

```
descriptor :=
    scalar_type_byte          ; 0x01, 0x10–0x13, 0x18–0x1B, 0x20, 0x21, 0x30, 0x31
  | 0x02                      ; any        (subject to Section 5.3)
  | 0x03 descriptor           ; option(T)  (subject to Section 5.3)
  | 0x40 descriptor           ; array(T)   (subject to Section 5.3)
  | 0x41                      ; map (self-describing; no further descriptor)
  | 0x42                      ; union (self-describing; no further descriptor)
  | tag_type_byte             ; 0xC0–0xCF
```

A descriptor is terminated implicitly: the parser reads exactly one complete descriptor by following the recursive structure. Reserved type bytes are invalid inside descriptors, exactly as they are invalid as value type bytes.

A descriptor fully describes nested type structure down to its leaves — scalars, `map`, `union`, `any`, and tags. Payloads encoded under a descriptor therefore contain no descriptor bytes at any depth: a nested option contributes only its presence byte and payload, a nested typed array only its count and element payloads, and a nested union only its name and child value. Type bytes reappear only where a complete self-describing value starts (map keys, map values, `any` array elements, and union child values).

Each option and array byte in a value's head (its type byte plus descriptor) counts toward that head's nesting, which the depth limit bounds separately from value depth ([Section 10.2.1](#1021-nesting-depth)).

### 5.2. The `any` Descriptor

`0x02` (`any`) is descriptor-only. It denotes "each element is a complete self-describing value". With element descriptor `any`, every element carries its own type byte:

```
array(any, [uint8(1), string("x")]):  40 02 02  10 01  31 01 78
```

- `0x02` MUST NOT appear as a value type byte. A standalone `any` value would be meaningless — every value is already self-describing.
- Elements of an `any` array may be tagged values; the usual rules apply, including rejection of unknown tags.
- `array(any)` and `array(T)` are distinct declared types, exactly as `uint8(5)` and `uint32(5)` are distinct values ([Section 2](#2-data-model)). An `array(any)` whose elements happen to share one type is valid; the schema determines which declared type a field uses.
- Maps need no `any`: keys are restricted to scalars and values are already full self-describing values.

### 5.3. Descriptor Restrictions

Two byte sequences are invalid inside a descriptor, at any position:

1. **`0x40 0x10`** — a typed array element descriptor MUST NOT be `uint8`, at any nesting depth. A byte sequence has exactly one representation: `bytes` (`0x30`). This prohibits `array(uint8)` directly and wherever nested (`array(array(uint8))` → use `array(bytes)`). It does not affect `option(uint8)` elements (`0x40 0x03 0x10` is valid) or standalone `uint8` values.
2. **`0x03 0x02`** — `option(any)` is invalid, at any nesting depth. Typed absence requires a concrete type; `None` of type `any` answers nothing. Options of concrete containers, such as `option(array(any))` (`0x03 0x40 0x02`), are valid.

Because the descriptor grammar is prefix-free, both restrictions are mechanical: a decoder can reject on the raw two-byte sequence without contextual analysis.

Decoders MUST reject descriptors violating either restriction.

---

## 6. Canonical Form

SEF has no separate canonical profile: the rules of Sections 3–5 and 7 admit exactly one byte sequence per (type, value) pair, and every conformant decoder enforces them. For reference, the encoding-uniqueness obligations are:

| Rule | Defined in |
|------|-----------|
| bool payload is `0x00`/`0x01` only | 4.1 |
| option presence byte is `0x00`/`0x01` only | 4.2 |
| negative zero prohibited; single canonical NaN per width | 4.5.1 |
| string payloads are well-formed UTF-8 | 4.7 |
| union name length is canonical VLQ; name is non-empty well-formed UTF-8; child is canonical | 4.10 |
| VLQ overlong forms unrepresentable; maximum 2³²−1 | 3.4 |
| map keys sorted by encoded bytes; no duplicates | 4.9.2 |
| no `uint8` array element descriptor; no `option(any)` | 5.3 |
| reserved type bytes never emitted | 3.5 |
| tag payload constraints (e.g. nanoseconds range) | 7.3 |
| exactly one value per message; no trailing bytes | 3.1 |

A decode of a valid message followed by an encode of the resulting data MUST reproduce the input byte-for-byte ([Section 9.4](#94-round-trip)).

---

## 7. Extension Types (Tags)

Tags attach semantic meaning to a fixed inner payload layout. The layout is fixed per tag number — a tag is not a generic wrapper around an arbitrary value.

### 7.1. Encoding

| Type byte     | Tag number |
|---------------|------------|
| `0xC0`–`0xCF` | 0–15       |

Type byte `0xC0` encodes tag 0, `0xC1` tag 1, …, `0xCF` tag 15. The payload immediately follows, with the layout defined by the tag's specification.

### 7.2. Closed Registry

The tag registry is closed: only revisions of this document define tags. There is no application-defined tag space. Tag payloads carry no length information, so a decoder can parse only tags it knows.

A conformant decoder implements every tag defined in the revision it targets and MUST reject an unrecognized tag type byte, exactly as it rejects reserved type bytes. An unrecognized tag means the message comes from a newer revision (or is corrupt); the two cases are indistinguishable by design, and both are rejected.

Consequences:

- Introducing a new tag is a reader-breaking change: decoders that understand it MUST be deployed before any encoder emits it.
- A value containing an unknown tag cannot be skipped, because its extent is unknown. This bounds unknown-key skipping in schema evolution ([Section 9.1](#91-unknown-keys)).

If the 16 inline tag numbers are exhausted, extended forms will be defined in a future revision using the reserved range `0xD0`–`0xFF`.

### 7.3. Defined Tags

#### 7.3.1. Tag 0 — Timestamp

An absolute point in time, UTC.

```
0xC0 [seconds: int64 LE] [nanoseconds: uint32 LE]
```

- `seconds`: signed seconds since the Unix epoch (1970-01-01T00:00:00Z), as defined by POSIX. Leap seconds are not representable; how a system maps real UTC clock readings across a leap second (e.g. smearing) is an application concern.
- `nanoseconds`: nanosecond offset within the second. MUST be in the range 0–999,999,999; decoders MUST reject values outside it. The offset is always non-negative, including for negative `seconds`.
- Inner payload: exactly 12 bytes.

#### 7.3.2. Tag 1 — Duration

A signed time span.

```
0xC1 [nanoseconds: int64 LE]
```

- Range: −2⁶³ through 2⁶³−1 nanoseconds (approximately ±292 years), the full `int64` range. All bit patterns are valid.
- Inner payload: exactly 8 bytes.
- Encoders converting from representations with a wider range or different granularity MUST reject values that do not fit exactly ([Section 8](#8-encoder-conformance), rule 2).

#### 7.3.3. Tag 2 — UUID

```
0xC2 [16 bytes]
```

- The 128-bit UUID as a byte sequence in RFC 9562 order — the order the canonical text form reads left to right. A UUID is a byte sequence, not an integer; the little-endian rule for fixed-width payloads does not apply.
- Inner payload: exactly 16 bytes, no length prefix. All bit patterns are valid; decoders do not validate version or variant bits.

No currently defined tag is permitted as a map key.

---

## 8. Encoder Conformance

An encoder MUST observe all of the following:

1. **No implicit widening or narrowing.** The target SEF type comes from the schema or an explicit annotation, never from inspecting the value's magnitude. `uint8(42)` and `uint32(42)` produce different bytes.
2. **Overflow is an error.** A value outside the range of the target type MUST raise an error, never truncate, wrap, or saturate.
3. **Float canonicalization at encode time.** Before applying the exactness rule below, the encoder canonicalizes the value for the target float width: `−0.0` becomes `+0.0`, and any NaN becomes that width's canonical NaN. Thus `−0.0` to `+0.0` is not a narrowing violation, and NaN always produces the single canonical target pattern.
4. **Exact float narrowing.** After canonicalization, encoding a non-NaN value as `float32` MUST fail unless it is exactly representable in binary32 — the binary64 bit pattern obtained by widening the encoded binary32 value MUST equal the original canonicalized binary64 bit pattern. For NaN, the preceding rule defines the canonical result. This subsumes overflow: a float64 too large for float32 is an error, not a silent infinity. Lossy narrowing MUST be opt-in through an explicitly named operation (e.g. `sef.f32(x)`), mirroring `as f32` in Rust.
5. **Well-formed strings.** Encoders MUST reject host-language string values that are not representable as well-formed UTF-8, such as invalid byte sequences or unpaired surrogates, rather than emitting an invalid string payload.
6. **Well-formed unions.** Encoders MUST emit a non-empty, well-formed UTF-8 variant name and exactly one complete self-describing child value.
7. **No untyped absence.** Every absent value is encoded as `option(T, None)` with `T` known from the schema. Values with no SEF mapping and no annotation (e.g. JavaScript `undefined`, an unannotated dynamic-language integer) MUST be rejected.
8. **Map keys sorted before writing.** The encoder emits entries in canonical order ([Section 4.9.2](#492-key-ordering)) and MUST reject duplicate keys.
9. **Cycle detection.** Encoders operating on graph-structured in-memory data MUST detect cycles and report an error rather than recurse indefinitely ([Section 10.3](#103-circular-references)), at every depth limit they can be configured with.
10. **Symmetric depth limits.** An encoder that enforces a nesting-depth limit MUST make it configurable and apply the rule of [Section 10.2.1](#1021-nesting-depth), counting a pre-encoded value it embeds from the depth where it is embedded, so that an encoder and a decoder configured with the same depth limit L agree on whether a value exceeds it. Other limits are enforced independently.

Language-specific mapping tables (which native types are ambiguous and require annotation, per language) are maintained separately from this document and are non-normative; the rules above are the normative substance.

## 8a. Decoder Conformance

A conformant decoder structurally validates everything it parses. The complete set of rejection conditions:

**Framing**

- Input is empty, truncated, or has trailing bytes after the value.

**Type bytes and descriptors**

- A reserved type byte, as a value type or inside a descriptor.
- `0x02` (`any`) as a value type byte.
- Descriptor sequence `0x40 0x10` (array of uint8) or `0x03 0x02` (option of any).
- An unrecognized tag type byte.

**VLQ**

- A truncated VLQ, a non-canonical VLQ representation, or a VLQ exceeding 2³² − 1.

**Payloads**

- bool payload other than `0x00`/`0x01`.
- option presence byte other than `0x00`/`0x01`.
- Negative-zero or non-canonical-NaN float bit pattern.
- Invalid UTF-8 in a string payload.
- Timestamp nanoseconds > 999,999,999.

**Maps**

- A key of a type not listed in [Section 4.9.1](#491-key-types), including a union (`0x42`).
- Keys out of canonical order, or duplicated.

**Unions**

- A truncated name length, a truncated name, or an empty name.
- Malformed UTF-8 in a variant name, including an overlong encoding, a surrogate code point, or a truncated sequence.
- A non-canonical name-length VLQ.
- A truncated or invalid child value.
- A union payload with trailing bytes beyond its single child value, where the enclosing payload boundary is known.

**Resource limits** ([Section 10](#10-limits))

- Value depth or value-head nesting ([Section 10.2.1](#1021-nesting-depth)), per-container element count, cumulative total-element count, or byte-length limits exceeded.

Rejection MUST be total for the message: a decoder MUST NOT return partially decoded data alongside an error, and MUST NOT expose values from a message it ultimately rejects.

---

## 9. Schema Evolution

The wire format is schema-free; these rules govern schema-aware codecs layered on it.

### 9.1. Unknown Keys

When a schema-aware decoder encounters a map key not present in the target schema, it acts per its configured mode:

- **Ignore** (default): skip the key and its value; continue with remaining fields.
- **Reject**: report an error; the message does not conform to the expected schema.

The mode is a property of the decoder, not the wire: both modes read identical bytes.

Ignore mode does not relax validation. Canonical key order and duplicate detection apply across all keys, known and unknown. Skipping a value requires structurally parsing it to find its end — an O(size) operation, since SEF carries no byte-length prefixes. All core types are structurally parseable; a value containing an unknown tag is not, and forces rejection of the message ([Section 7.2](#72-closed-registry)).

Canonical order makes ignore mode a linear merge: wire keys and schema keys are both sorted, so a wire key sorting before the next expected schema key is unknown (skip), and a schema key sorting before the next wire key is missing (error).

### 9.2. Missing Fields

A schema field absent from the wire map is an error. There are no implicit defaults, and absence is never synthesized as `option(T, None)`.

Encoders always write every schema field: an `option` field with no value is written as present-with-None. Absence therefore only occurs when the writer's schema predates the reader's, and it is always detected.

### 9.3. Compatibility Rules

- **Adding a field**: upgrade writers first. Readers in ignore mode skip the new key from upgraded writers; an upgraded reader rejects messages from old writers (missing field) until they are upgraded.
- **Removing a field**: upgrade readers first. Upgraded readers ignore the field as unknown; writers keep sending it until all readers are upgraded.
- **Changing a field's type**: breaking. Introduce a new field under a new key instead.
- **Adding a union variant**: writer-compatible only after every reader's typed schema recognizes the new variant name. Typed decoders reject unknown variant names; wire-level validation still accepts any well-formed name and child value.
- **Adding a tag or core type**: reader-breaking; deploy decoders first ([Sections 3.5](#35-type-byte-registry), [7.2](#72-closed-registry)).

### 9.4. Round-Trip

Raw (schema-free) decoding preserves full wire content: decode → re-encode MUST be byte-identical.

Schema-aware decoding in ignore mode drops unknown fields; re-encoding cannot reproduce the original bytes. Systems that read, modify, and re-emit messages (proxies, pipelines) MUST use raw decoding for pass-through — a schema codec would silently strip fields written by newer producers.

---

## 10. Limits

### 10.1. Specification Level

| Limit       | Value   | Scope                    |
|-------------|---------|--------------------------|
| Maximum VLQ | 2³² − 1 | every length and count   |

### 10.2. Recommended Limits

Implementations enforce resource limits with these RECOMMENDED defaults:

| Limit                  | Default    | Notes                                                              |
|------------------------|------------|--------------------------------------------------------------------|
| Nesting depth          | 32         | bounds value depth and value-head nesting separately ([Section 10.2.1](#1021-nesting-depth)) |
| Container elements     | 131,072    | per typed array or map                                             |
| Total elements         | 262,144    | cumulative across containers and unions                            |
| String/bytes/name length | 67,108,864 | 64 MiB per individual string, bytes value, or union name        |

The total-element budget is cumulative across the decoded message. Every typed array and map charges its element count plus one for the container itself; every union charges one for the union plus one for its child. Charges from nested values accumulate in the same budget. The default total-element limit is twice the default per-container element limit.

An unspecified limit uses its default. An explicitly configured non-positive limit is invalid, and implementations MUST reject that configuration rather than interpret it as unlimited. A language binding MAY use a language-specific zero-value idiom when omission cannot otherwise be represented; in Go, a zero-valued limit means "use default", and this exception MUST be documented by the implementation. Negative Go limits remain explicitly non-positive and invalid.

Implementations MAY use different positive limits and MUST document them if they differ.

#### 10.2.1. Nesting Depth

The nesting-depth limit L bounds two counts. A decoder MUST reject a message in which either exceeds L:

1. **Value depth.** The message starts at depth 0. Entering a map, a typed array, a union, or an option — Some or None, as a complete value or as a payload under a descriptor — adds one for the extent of its contents. Nothing else adds depth: union children, map keys and values, `any` elements, and option or array payloads count only through their own types.
2. **Value-head nesting.** For each complete value, the number of option (`0x03`) and array (`0x40`) bytes in its head: its type byte plus descriptor. This count is never added to the value depth.

Examples with L = 2: `40 40 11 00` (empty `array(array(uint16))`) is accepted, with depth 1 and head nesting 2. `03 03 03 10 00` is rejected for head nesting 3 although its depth is 1. `41 01 31 01 61 41 01 31 01 61 03 10 00` is rejected: two maps and a None reach depth 3.

### 10.3. Circular References

SEF represents trees, not graphs. Circular references cannot be expressed in well-formed SEF. Encoders operating on graph-structured data MUST detect cycles and report an error. The nesting depth limit is the decoder-side safety net against runaway recursion.

---

## 11. Security Considerations

### 11.1. Hostile Input

- **VLQ accumulator overflow.** A stream of continuation bytes overflows a 32-bit accumulator before the maximum-value check fires. Decoders MUST use a wider accumulator or bounds-check before each shift ([Section 3.4.2](#342-maximum-value)).
- **Count-based preallocation.** A container header may declare a count up to 2³² − 1 with no data behind it. Decoders MUST NOT allocate storage proportional to a declared count alone; they SHOULD bound allocation by the number of remaining input bytes divided by the minimum encoded element size, grow allocations incrementally, or both.
- **Deep nesting.** Both value structure and type descriptors recurse; the depth limit MUST be enforced on both, counted exactly as [Section 10.2.1](#1021-nesting-depth) defines, to bound stack use. Non-recursive decoder designs still MUST enforce the limit for interoperability: decoders configured with the same limit that count differently disagree on validity ([Section 11.2](#112-determinism-as-a-defense)).
- **Decompression-style asymmetry.** SEF has no compression, but skipping unknown keys is O(size); an attacker can pad messages with large ignorable values. The container and length limits bound this.

### 11.2. Determinism as a Defense

Because every value has one encoding and decoders enforce it, two classic vulnerability classes are structurally absent:

- **Malleability**: an attacker cannot produce a second byte sequence that decodes to the same value (no overlong lengths, no non-canonical floats, no reordered maps). Signatures and content hashes over SEF bytes therefore cover the value, not one of many representations of it.
- **Parser differentials**: two conformant decoders cannot disagree about a message's validity or content, because no conformance latitude exists. Any observed disagreement is an implementation bug, not a permitted interpretation.

These guarantees hold only if rejection is total ([Section 8a](#8a-decoder-conformance)); partial decoding would reintroduce differential behavior.

### 11.3. UTF-8 Validation

String validation is mandatory, not optional hardening. Decoders that skip UTF-8 validation are non-conformant and reintroduce the injection risks associated with ill-formed sequences in downstream consumers.

---

## Appendix A. Wire Examples

```
bool(false)                        → 01 00
bool(true)                         → 01 01
option(uint32, Some(42))           → 03 12 01 2A 00 00 00
option(uint32, None)               → 03 12 00
uint8(42)                          → 10 2A
uint32(1000)                       → 12 E8 03 00 00
int8(-1)                           → 18 FF
float64(3.14)                      → 21 1F 85 EB 51 B8 1E 09 40
string("hello")                    → 31 05 68 65 6C 6C 6F
bytes([DE AD BE])                  → 30 03 DE AD BE
array(uint16, [1, 2, 3])           → 40 11 03 01 00 02 00 03 00
array(string, ["hi", "bye"])       → 40 31 02 02 68 69 03 62 79 65
array(bool, [true, false])         → 40 01 02 01 00
array(any, [uint8(1), "x"])        → 40 02 02 10 01 31 01 78
map({"a": uint8(1)})               → 41 01 31 01 61 10 01
timestamp(1719100800, 0)           → C0 80 65 77 66 00 00 00 00 00 00 00 00
duration(1500000000)               → C1 00 2F 68 59 00 00 00 00
uuid(…)                            → C2 [16 bytes]
```

## Appendix B. References

- [RFC 2119] Bradner, S., "Key words for use in RFCs to Indicate Requirement Levels", BCP 14.
- [RFC 8174] Leiba, B., "Ambiguity of Uppercase vs Lowercase in RFC 2119 Key Words", BCP 14.
- [RFC 3629] Yergeau, F., "UTF-8, a transformation format of ISO 10646".
- [RFC 8949] Bormann, C. and P. Hoffman, "Concise Binary Object Representation (CBOR)".
- [RFC 9562] Davis, K., Peabody, B., and P. Leach, "Universally Unique IDentifiers (UUIDs)".
- [IEEE754] IEEE, "IEEE Standard for Floating-Point Arithmetic", IEEE 754-2019.
- Git VLQ: offset-carrying variable-length quantity encoding as used in Git packfiles.
