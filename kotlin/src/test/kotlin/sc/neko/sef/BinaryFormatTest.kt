@file:OptIn(
    kotlinx.serialization.ExperimentalSerializationApi::class,
    kotlinx.serialization.InternalSerializationApi::class,
    kotlinx.serialization.SealedSerializationApi::class,
    kotlin.ExperimentalUnsignedTypes::class,
)

package sc.neko.sef

import java.time.Duration
import java.time.Instant
import java.util.UUID
import kotlinx.serialization.Contextual
import kotlinx.serialization.KSerializer
import kotlinx.serialization.PolymorphicSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ArraySerializer
import kotlinx.serialization.builtins.ByteArraySerializer
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.MapSerializer
import kotlinx.serialization.builtins.UByteArraySerializer
import kotlinx.serialization.builtins.nullable
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.builtins.serializer
import org.junit.jupiter.api.Assertions.assertArrayEquals
import org.junit.jupiter.api.Assertions.assertEquals
import org.junit.jupiter.api.Assertions.assertThrows
import org.junit.jupiter.api.Test

internal class BinaryFormatTest {
    @Test
    fun primitivesRoundTrip() {
        assertRoundTrip(Boolean.serializer(), true)
        assertRoundTrip(Byte.serializer(), Byte.MIN_VALUE)
        assertRoundTrip(Short.serializer(), Short.MIN_VALUE)
        assertRoundTrip(Int.serializer(), Int.MIN_VALUE)
        assertRoundTrip(Long.serializer(), Long.MIN_VALUE)
        assertRoundTrip(UByte.serializer(), UByte.MAX_VALUE)
        assertRoundTrip(UShort.serializer(), UShort.MAX_VALUE)
        assertRoundTrip(UInt.serializer(), UInt.MAX_VALUE)
        assertRoundTrip(ULong.serializer(), ULong.MAX_VALUE)
        assertRoundTrip(Float.serializer(), Float.NaN)
        assertRoundTrip(Double.serializer(), Double.POSITIVE_INFINITY)
        assertRoundTrip(String.serializer(), "世")
    }

    @Test
    fun classFieldsUseCanonicalKeyOrderAndEmitDefaults() {
        val value = Reordered(z = 1, renamed = "x")
        val expected = VectorModel.hex(
            "41 04 " +
                "31 01 61 31 01 78 " +
                "31 01 7A 1A 01 00 00 00 " +
                "31 08 6F 70 74 69 6F 6E 61 6C 03 1A 00 " +
                "31 09 64 65 66 61 75 6C 74 65 64 1A 07 00 00 00",
        )

        assertArrayEquals(expected, Sef.Default.encodeToByteArray(Reordered.serializer(), value))
        assertEquals(value, Sef.Default.decodeFromByteArray(Reordered.serializer(), expected))
    }

    @Test
    fun bytesAndUnsignedBytesUseBytesType() {
        val bytes = byteArrayOf(0, 127, -1)
        assertArrayEquals(
            VectorModel.hex("30 03 00 7F FF"),
            Sef.Default.encodeToByteArray(ByteArraySerializer(), bytes),
        )
        assertArrayEquals(
            bytes,
            Sef.Default.decodeFromByteArray(ByteArraySerializer(), VectorModel.hex("30 03 00 7F FF")),
        )

        val unsigned = ubyteArrayOf(0u, 127u, 255u)
        assertArrayEquals(
            VectorModel.hex("30 03 00 7F FF"),
            Sef.Default.encodeToByteArray(UByteArraySerializer(), unsigned),
        )
        assertEquals(
            unsigned.toList(),
            Sef.Default.decodeFromByteArray(UByteArraySerializer(), VectorModel.hex("30 03 00 7F FF")).toList(),
        )
    }

    @Test
    fun nullableRoundTripsSomeAndNone() {
        val serializer = Int.serializer().nullable
        assertArrayEquals(
            VectorModel.hex("03 1A 00"),
            Sef.Default.encodeToByteArray(serializer, null),
        )
        assertArrayEquals(
            VectorModel.hex("03 1A 01 2A 00 00 00"),
            Sef.Default.encodeToByteArray(serializer, 42),
        )
        assertEquals(null, Sef.Default.decodeFromByteArray(serializer, VectorModel.hex("03 1A 00")))
        assertEquals(42, Sef.Default.decodeFromByteArray(serializer, VectorModel.hex("03 1A 01 2A 00 00 00")))
    }

    @Test
    fun listAndMapRoundTrip() {
        assertRoundTrip(ListSerializer(String.serializer()), listOf("a", "bb"))
        assertRoundTrip(
            MapSerializer(UInt.serializer(), Boolean.serializer()),
            linkedMapOf(1u to true, 256u to false),
        )
        assertArrayEquals(
            VectorModel.hex("41 02 12 00 01 00 00 01 00 12 01 00 00 00 01 01"),
            Sef.Default.encodeToByteArray(
                MapSerializer(UInt.serializer(), Boolean.serializer()),
                linkedMapOf(1u to true, 256u to false),
            ),
        )
    }

    @Test
    fun byteStringMapKeysUseContentEquality() {
        val serializer = MapSerializer(SefByteStringSerializer, Int.serializer())
        val value = linkedMapOf(SefByteString(byteArrayOf(2)) to 2, SefByteString(byteArrayOf(1)) to 1)

        assertEquals(value, Sef.Default.decodeFromByteArray(serializer, Sef.Default.encodeToByteArray(serializer, value)))
    }

    @Test
    fun contextualTagsRoundTrip() {
        val value = ContextualTags(
            Instant.ofEpochSecond(1_719_100_800L, 123),
            Duration.ofNanos(Long.MIN_VALUE),
            UUID.fromString("00112233-4455-6677-8899-aabbccddeeff"),
        )

        assertRoundTrip(ContextualTags.serializer(), value)
    }

    @Test
    fun timestampPreservesSecondsOutsideInstantRange() {
        val value = SefTimestamp(Long.MAX_VALUE, 999_999_999)

        assertRoundTrip(SefTimestampSerializer, value)
        assertThrows(java.time.DateTimeException::class.java, value::toInstant)
    }

    @Test
    fun rawAndArrayAnyPreserveBytes() {
        val raw = SefRaw(VectorModel.hex("31 01 78"))
        assertArrayEquals(raw.toByteArray(), Sef.Default.encodeToByteArray(SefRawSerializer, raw))
        assertEquals(raw, Sef.Default.decodeFromByteArray(SefRawSerializer, raw.toByteArray()))

        val serializer = ListSerializer(SefRawSerializer)
        val values = listOf(SefRaw(VectorModel.hex("10 01")), raw)
        val encoded = Sef.Default.encodeToByteArray(serializer, values)
        assertArrayEquals(VectorModel.hex("40 02 02 10 01 31 01 78"), encoded)
        assertEquals(values, Sef.Default.decodeFromByteArray(serializer, encoded))
    }

    @Test
    fun recursiveClassRoundTrips() {
        val value = Node(1, Node(2, null))

        assertRoundTrip(Node.serializer(), value)
    }

    @Test
    fun unsignedFieldsPreserveBoundaryBits() {
        val value = UnsignedFields(
            UByte.MAX_VALUE,
            UShort.MAX_VALUE,
            UInt.MAX_VALUE,
            ULong.MAX_VALUE,
        )

        assertRoundTrip(UnsignedFields.serializer(), value)
    }

    @Test
    fun rawClassFieldPreservesExactValueBytes() {
        val raw = SefRaw(VectorModel.hex("40 02 02 10 01 31 01 78"))
        val value = RawHolder(raw)

        assertEquals(
            value,
            Sef.Default.decodeFromByteArray(
                RawHolder.serializer(),
                Sef.Default.encodeToByteArray(RawHolder.serializer(), value),
            ),
        )
    }

    @Test
    fun objectArrayRoundTrips() {
        val serializer = ArraySerializer(String.serializer())
        val value = arrayOf("a", "bb")
        assertArrayEquals(
            value,
            Sef.Default.decodeFromByteArray(
                serializer,
                Sef.Default.encodeToByteArray(serializer, value),
            ),
        )
    }

    @Test
    fun nestedNullableSerializerIsRejected() {
        assertThrows(SefEncodingException::class.java) {
            Sef.Default.encodeToByteArray(NestedNullableSerializer, null)
        }
    }

    @Test
    fun nullableRawIsRejected() {
        assertThrows(SefEncodingException::class.java) {
            Sef.Default.encodeToByteArray(SefRawSerializer.nullable, null)
        }
    }

    @Test
    fun rejectsUnsupportedSerializers() {
        assertThrows(SefEncodingException::class.java) {
            Sef.Default.encodeToByteArray(ListSerializer(UByte.serializer()), listOf(1u))
        }
        assertThrows(SefEncodingException::class.java) {
            Sef.Default.encodeToByteArray(PolymorphicSerializer(Polymorphic::class), Polymorphic.Value(1))
        }
    }

    @Test
    fun decoderRejectsTrailingBytes() {
        assertThrows(SefDecodingException::class.java) {
            Sef.Default.decodeFromByteArray(Boolean.serializer(), VectorModel.hex("01 01 00"))
        }
    }

    private fun <T> assertRoundTrip(serializer: kotlinx.serialization.KSerializer<T>, value: T) {
        val bytes = Sef.Default.encodeToByteArray(serializer, value)
        val decoded = Sef.Default.decodeFromByteArray(serializer, bytes)
        when {
            value is Float && decoded is Float -> assertEquals(value.toRawBits(), decoded.toRawBits())
            value is Double && decoded is Double -> assertEquals(value.toRawBits(), decoded.toRawBits())
            else -> assertEquals(value, decoded)
        }
    }

    private object NestedNullableSerializer : KSerializer<Any?> {
        override val descriptor: SerialDescriptor = object : SerialDescriptor by Int.serializer().descriptor {
            override val serialName: String = "kotlin.Int??"
            override val isNullable: Boolean = true
        }

        override fun serialize(encoder: Encoder, value: Any?) {
            encoder.encodeNull()
        }

        override fun deserialize(decoder: Decoder): Any? = decoder.decodeNull()
    }

    @Serializable
    private data class UnsignedFields(
        val uint8: UByte,
        val uint16: UShort,
        val uint32: UInt,
        val uint64: ULong,
    )

    @Serializable
    private data class RawHolder(val raw: SefRaw)

    @Serializable
    private data class Reordered(
        val z: Int,
        @SerialName("a") val renamed: String,
        val optional: Int? = null,
        val defaulted: Int = 7,
    )

    @Serializable
    private data class ContextualTags(
        @Contextual val instant: Instant,
        @Contextual val duration: Duration,
        @Contextual val uuid: UUID,
    )

    @Serializable
    private data class Node(
        val value: Int,
        val next: Node?,
    )

    @Serializable
    private enum class Status {
        READY,
    }

    @Serializable
    private sealed interface Polymorphic {
        @Serializable
        data class Value(val value: Int) : Polymorphic
    }
}

