# SEF for Kotlin/JVM

[![Maven Central](https://img.shields.io/maven-central/v/sc.neko/sef)](https://central.sonatype.com/artifact/sc.neko/sef)

Kotlin/JVM implementation of SEF revision 1 (draft). The library requires JDK 21 and provides a `kotlinx.serialization.BinaryFormat` with strict structural validation.

## Setup

Apply Kotlin and the serialization plugin, then depend on the library:

```kotlin
plugins {
    kotlin("jvm") version "2.4.10"
    kotlin("plugin.serialization") version "2.4.10"
}

dependencies {
    implementation("sc.neko:sef:0.2.0")
}
```

## Usage

Encode and decode through `Sef.Default`:

```kotlin
@Serializable
data class Message(val id: UInt, val text: String)

val bytes = Sef.Default.encodeToByteArray(Message.serializer(), Message(1u, "hello"))
val message = Sef.Default.decodeFromByteArray(Message.serializer(), bytes)
```

## Type mapping

| Kotlin type | SEF type |
|---|---|
| `Boolean` | bool |
| `Byte`, `Short`, `Int`, `Long` | int8, int16, int32, int64 |
| `UByte`, `UShort`, `UInt`, `ULong` | uint8, uint16, uint32, uint64 |
| `Float`, `Double` | float32, float64 |
| `String` | string |
| `ByteArray`, `UByteArray` | bytes |
| nullable `T?` | option(T) |
| `@JvmInline` value class | its single underlying type |
| `List<T>` and arrays | array(T) |
| `Map<K, V>` | map |
| `@Serializable` classes and objects | map with canonical property keys; objects are empty maps |
| enums | entry serial-name string |
| sealed hierarchies | union; subtype `@SerialName` is the variant name |
| `SefTimestamp` | timestamp |
| contextual `java.time.Instant` | timestamp |
| contextual `java.time.Duration` | duration |
| contextual `java.util.UUID` | uuid |
| `SefByteString` | bytes, including content-equality map keys |
| `SefRaw` | one complete self-describing SEF value |
| `List<SefRaw>` | array(any) |

`SefTimestamp` preserves the complete signed 64-bit SEF seconds range. Converting it to `Instant` can fail because `Instant` has a narrower range.

SEF duration stores an exact signed 64-bit nanosecond count, so this implementation maps it to `java.time.Duration`.

`kotlin.time.Duration` and kotlinx-datetime types are not mapped to SEF duration or timestamp tags. When used with their default serializers, they serialize as SEF strings. Other SEF implementations therefore see strings rather than tag-typed duration or timestamp values; use the SEF serializers above when tag-level interoperability is required.

A serializable `@JvmInline` value class maps to its single non-null underlying type and has no wrapper representation on the wire. Inline classes over nullable underlying values are rejected.

Use `SefByteString` rather than `ByteArray` for bytes-valued map keys. `SefByteString` is immutable and compares by content, while `ByteArray` has reference equality.

`SefRaw` is the dynamic escape hatch. Its constructor validates that the supplied bytes contain exactly one complete SEF value and stores a defensive copy. A `List<SefRaw>` represents a heterogeneous `array(any)`.

Enums encode as their entry serial-name strings and may be used as map keys. Sealed hierarchies encode as unions; subtype `@SerialName` annotations control variant names, and sealed `object` variants encode their child as an empty map. Open polymorphism remains unsupported.

Class property keys use `@SerialName` for strings. Use `@SefKey(SefKeyType.UINT16, "1")` for a fixed-width integer key; all eight signed and unsigned widths are available, and mixed keys follow canonical encoded-byte ordering.

## Unsupported serialization features

Revision 1 intentionally rejects:

- open polymorphic serializers;
- nested options, including nullable values whose serializer is already nullable;
- `List<UByte>` (`ByteArray` or `UByteArray` is the unique bytes representation);
- nullable `SefRaw`, because `option(any)` is invalid;
- `Char` and `Unit`;
- schema-free decoding without a serializer. Use `SefRaw` when a typed dynamic value is required.

Map keys are limited to bool, signed and unsigned integers, strings, and `SefByteString`.

## Configuration

```kotlin
val sef = Sef(
    configuration = SefConfiguration(
        rejectUnknownKeys = false,
        maxDepth = 32,
        maxElements = 131_072,
        maxTotalElements = 262_144,
        maxByteLength = 67_108_864,
    ),
)
```

- `rejectUnknownKeys`: reject unknown class-map fields instead of validating and skipping them.
- `maxDepth`: maximum value nesting and value-head descriptor nesting. Maps, classes, lists, sealed unions, and nullable values (null or not) each add one level; a value head may hold at most `maxDepth` option/array descriptor bytes, limited separately from value nesting; an embedded `SefRaw` counts from the depth where it is embedded.
- `maxElements`: maximum entries in an individual array or map.
- `maxTotalElements`: cumulative element budget across containers; defaults to twice `maxElements`.
- `maxByteLength`: maximum bytes in an individual string or byte string.

These limits apply to both encoding and decoding with the same rule, so a value the encoder accepts under a configuration decodes under the same configuration. `SefEncodingException` and `SefDecodingException` are open for subclassing.

## Schema evolution

Class decoding always requires every declared field to appear on the wire, including fields with Kotlin default values. Encoding always emits default-valued fields. Unknown fields are structurally validated before being ignored. For compatible field additions, deploy writers first so old readers ignore the new field, then deploy readers after all writers emit it. For field removals, deploy readers first so they ignore the old field, then deploy writers that omit it.

## Thread safety and cache lifetime

`Sef` instances are thread-safe. Descriptor plans and output-capacity hints are cached concurrently for the lifetime of each instance; `Sef.Default` is process-wide. Applications that dynamically create serializers or descriptors, including hot-redeploy environments, should create scoped `Sef` instances so obsolete descriptor identities and plans can be collected.

## Conformance

Validate a message without materializing values:

```kotlin
Sef.Default.validate(bytes)
```

Run the full conformance and integration suite with JDK 21:

```sh
./gradlew check
```

The test task reads the language-neutral revision-1 vectors from `../tests/vectors.json`.
