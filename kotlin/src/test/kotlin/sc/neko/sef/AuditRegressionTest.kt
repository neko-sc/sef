@file:OptIn(
    kotlin.ExperimentalUnsignedTypes::class,
    kotlinx.serialization.ExperimentalSerializationApi::class,
    kotlinx.serialization.InternalSerializationApi::class,
    kotlinx.serialization.SealedSerializationApi::class,
)

package sc.neko.sef

import sc.neko.sef.internal.Vlq
import java.time.Instant
import kotlin.random.Random
import kotlinx.serialization.Contextual
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.builtins.BooleanArraySerializer
import kotlinx.serialization.builtins.ByteArraySerializer
import kotlinx.serialization.builtins.CharArraySerializer
import kotlinx.serialization.builtins.DoubleArraySerializer
import kotlinx.serialization.builtins.FloatArraySerializer
import kotlinx.serialization.builtins.IntArraySerializer
import kotlinx.serialization.builtins.LongArraySerializer
import kotlinx.serialization.builtins.ShortArraySerializer
import kotlinx.serialization.builtins.UByteArraySerializer
import kotlinx.serialization.builtins.UIntArraySerializer
import kotlinx.serialization.builtins.ULongArraySerializer
import kotlinx.serialization.builtins.UShortArraySerializer
import kotlinx.serialization.builtins.serializer
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.descriptors.buildClassSerialDescriptor
import kotlinx.serialization.descriptors.element
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.modules.SerializersModule
import kotlinx.serialization.modules.contextual
import org.junit.jupiter.api.Assertions.assertArrayEquals
import org.junit.jupiter.api.Assertions.assertEquals
import org.junit.jupiter.api.Assertions.assertFalse
import org.junit.jupiter.api.Assertions.assertThrows
import org.junit.jupiter.api.Assertions.assertTrue
import org.junit.jupiter.api.Test

internal class AuditRegressionTest {
    @Test
    fun primitiveArraysRoundTripWithMultipleElements() {
        assertArrayEquals(
            booleanArrayOf(false, true, false),
            roundTrip(BooleanArraySerializer(), booleanArrayOf(false, true, false)),
        )
        assertArrayEquals(
            byteArrayOf(Byte.MIN_VALUE, 0, Byte.MAX_VALUE),
            roundTrip(ByteArraySerializer(), byteArrayOf(Byte.MIN_VALUE, 0, Byte.MAX_VALUE)),
        )
        assertArrayEquals(
            shortArrayOf(Short.MIN_VALUE, 0, Short.MAX_VALUE),
            roundTrip(ShortArraySerializer(), shortArrayOf(Short.MIN_VALUE, 0, Short.MAX_VALUE)),
        )
        assertArrayEquals(
            intArrayOf(Int.MIN_VALUE, 0, Int.MAX_VALUE),
            roundTrip(IntArraySerializer(), intArrayOf(Int.MIN_VALUE, 0, Int.MAX_VALUE)),
        )
        assertArrayEquals(
            longArrayOf(Long.MIN_VALUE, 0, Long.MAX_VALUE),
            roundTrip(LongArraySerializer(), longArrayOf(Long.MIN_VALUE, 0, Long.MAX_VALUE)),
        )
        assertArrayEquals(
            floatArrayOf(Float.NEGATIVE_INFINITY, 0.0f, Float.POSITIVE_INFINITY),
            roundTrip(FloatArraySerializer(), floatArrayOf(Float.NEGATIVE_INFINITY, 0.0f, Float.POSITIVE_INFINITY)),
        )
        assertArrayEquals(
            doubleArrayOf(Double.NEGATIVE_INFINITY, 0.0, Double.POSITIVE_INFINITY),
            roundTrip(DoubleArraySerializer(), doubleArrayOf(Double.NEGATIVE_INFINITY, 0.0, Double.POSITIVE_INFINITY)),
        )
        assertEquals(
            ubyteArrayOf(0u, 127u, 255u).toList(),
            roundTrip(UByteArraySerializer(), ubyteArrayOf(0u, 127u, 255u)).toList(),
        )
        assertEquals(
            ushortArrayOf(0u, 32_768u, UShort.MAX_VALUE).toList(),
            roundTrip(UShortArraySerializer(), ushortArrayOf(0u, 32_768u, UShort.MAX_VALUE)).toList(),
        )
        assertEquals(
            uintArrayOf(0u, 2_147_483_648u, UInt.MAX_VALUE).toList(),
            roundTrip(UIntArraySerializer(), uintArrayOf(0u, 2_147_483_648u, UInt.MAX_VALUE)).toList(),
        )
        assertEquals(
            ulongArrayOf(0u, 9_223_372_036_854_775_808u, ULong.MAX_VALUE).toList(),
            roundTrip(ULongArraySerializer(), ulongArrayOf(0u, 9_223_372_036_854_775_808u, ULong.MAX_VALUE)).toList(),
        )
    }

    @Test
    fun unsupportedCharArrayFailsWithSerializationException() {
        val exception = assertThrows(SerializationException::class.java) {
            Sef.Default.encodeToByteArray(CharArraySerializer(), charArrayOf('a', 'b', 'c'))
        }

        assertTrue(exception.message.orEmpty().contains("Char is not supported"))
    }

    @Test
    fun descriptorCacheUsesIdentityRatherThanStructuralEquality() {
        val sef = Sef()
        val first = FirstName(1)
        val second = SecondName(2)

        assertArrayEquals(
            VectorModel.hex("41 01 31 01 61 1A 01 00 00 00"),
            sef.encodeToByteArray(FirstName.serializer(), first),
        )
        assertArrayEquals(
            VectorModel.hex("41 01 31 01 62 1A 02 00 00 00"),
            sef.encodeToByteArray(SecondName.serializer(), second),
        )
        assertEquals(second, sef.decodeFromByteArray(SecondName.serializer(), VectorModel.hex("41 01 31 01 62 1A 02 00 00 00")))
    }

    @Test
    fun truncatedDeclaredBytesLengthFailsBeforeAllocation() {
        val declaredLength = 64 * 1_048_576
        val exception = assertThrows(SefDecodingException::class.java) {
            Sef.Default.decodeFromByteArray(
                ByteArraySerializer(),
                byteArrayOf(0x30) + Vlq.encode(declaredLength.toLong()),
            )
        }

        assertTrue(exception.reason.contains("truncated bytes payload"))
    }

    @Test
    fun valueClassesEncodeAsUnderlyingTypes() {
        val long = UserID(42)
        val string = Slug("article")
        val nested = ValueClassHolder(long, string)

        assertArrayEquals(
            Sef.Default.encodeToByteArray(Long.serializer(), long.value),
            Sef.Default.encodeToByteArray(UserID.serializer(), long),
        )
        assertArrayEquals(
            Sef.Default.encodeToByteArray(String.serializer(), string.value),
            Sef.Default.encodeToByteArray(Slug.serializer(), string),
        )
        assertEquals(long, roundTrip(UserID.serializer(), long))
        assertEquals(string, roundTrip(Slug.serializer(), string))
        assertEquals(nested, roundTrip(ValueClassHolder.serializer(), nested))
    }

    @Test
    fun inlineClassOverNullableValueIsRejectedClearly() {
        val exception = assertThrows(SefEncodingException::class.java) {
            Sef.Default.encodeToByteArray(NullableInlineSerializer, null)
        }

        assertTrue(exception.message.orEmpty().contains("inline type example.NullableInline over a nullable value"))
    }

    @Test
    fun asciiStringHonorsMaximumByteLength() {
        assertThrows(SefEncodingException::class.java) {
            Sef(SefConfiguration(maxByteLength = 1)).encodeToByteArray(String.serializer(), "aa")
        }
    }

    @Test
    fun truncatedStringThrowsSefDecodingException() {
        assertThrows(SefDecodingException::class.java) {
            Sef.Default.decodeFromByteArray(String.serializer(), VectorModel.hex("31 01"))
        }
    }

    @Test
    fun malformedInputsOnlyEscapeAsSerializationExceptions() {
        val serializers = listOf<KSerializer<*>>(
            String.serializer(),
            ByteArraySerializer(),
            LongArraySerializer(),
            FuzzRecord.serializer(),
        )
        val random = Random(20260720)
        val inputs = buildList {
            add(byteArrayOf())
            add(VectorModel.hex("31 01"))
            add(VectorModel.hex("30 83 FE FF 7F"))
            repeat(500) {
                add(ByteArray(random.nextInt(0, 24)).also(random::nextBytes))
            }
        }

        for (serializer in serializers) {
            for (input in inputs) {
                try {
                    decodeUnchecked(serializer, input)
                } catch (exception: Throwable) {
                    assertTrue(
                        exception is SerializationException,
                        "${serializer.descriptor.serialName} leaked ${exception::class.qualifiedName} for ${input.toHex()}",
                    )
                }
            }
        }
    }

    @Test
    fun customSerializersModuleRetainsDefaultContextualSerializers() {
        val module = SerializersModule {
            contextual(CustomContextual::class, CustomContextualSerializer)
        }
        val value = ModuleHolder(Instant.ofEpochSecond(123, 456), CustomContextual("custom"))

        assertEquals(value, roundTrip(ModuleHolder.serializer(), value, Sef(serializersModule = module)))
    }

    @Test
    fun customSerializersModuleOverridesDefaultContextualSerializers() {
        val sef = Sef(
            serializersModule = SerializersModule {
                contextual(Instant::class, StringInstantSerializer)
            },
        )
        val value = InstantHolder(Instant.ofEpochSecond(123))

        assertEquals(value, roundTrip(InstantHolder.serializer(), value, sef))
        assertTrue(sef.encodeToByteArray(InstantHolder.serializer(), value).contains(0x31))
    }

    @Test
    fun rawCanUseCustomLimitsAndDecodedRawUsesItsSefConfiguration() {
        val bytes =
            ByteArray(33) { 0x40 } +
                byteArrayOf(0x01) +
                ByteArray(33) { 0x01 } +
                byteArrayOf(0x01)
        val permissive = Sef(SefConfiguration(maxDepth = 64))

        assertThrows(SefDecodingException::class.java) { SefRaw(bytes) }
        assertArrayEquals(bytes, SefRaw(bytes, permissive).toByteArray())
        assertArrayEquals(
            bytes,
            permissive.decodeFromByteArray(SefRawSerializer, bytes).toByteArray(),
        )
    }

    @Test
    fun outputCapacityHintsAreCapped() {
        assertEquals(32, outputCapacityHint(32))
        assertEquals(1_048_576, outputCapacityHint(64 * 1_048_576))
    }

    @Test
    fun configurationLimitsMustBePositive() {
        assertThrows(IllegalArgumentException::class.java) { SefConfiguration(maxDepth = 0) }
        assertThrows(IllegalArgumentException::class.java) { SefConfiguration(maxElements = -1) }
        assertThrows(IllegalArgumentException::class.java) { SefConfiguration(maxByteLength = 0) }
    }

    private fun <T> roundTrip(serializer: KSerializer<T>, value: T, sef: Sef = Sef.Default): T =
        sef.decodeFromByteArray(serializer, sef.encodeToByteArray(serializer, value))

    private fun decodeUnchecked(serializer: KSerializer<*>, bytes: ByteArray) {
        @Suppress("UNCHECKED_CAST")
        Sef.Default.decodeFromByteArray(serializer as KSerializer<Any?>, bytes)
    }

    private fun ByteArray.toHex(): String = joinToString(" ") { "%02X".format(it) }

    @Serializable
    @SerialName("same.Type")
    private data class FirstName(val a: Int)

    @Serializable
    @SerialName("same.Type")
    private data class SecondName(val b: Int)

    @JvmInline
    @Serializable
    private value class UserID(val value: Long)

    @JvmInline
    @Serializable
    private value class Slug(val value: String)

    @Serializable
    private data class ValueClassHolder(val userID: UserID, val slug: Slug)

    private object NullableInlineSerializer : KSerializer<String?> {
        override val descriptor: SerialDescriptor = buildClassSerialDescriptor("example.NullableInline") {
            element<String?>("value")
        }.let { descriptor ->
            object : SerialDescriptor by descriptor {
                override val isInline: Boolean = true
            }
        }

        override fun serialize(encoder: Encoder, value: String?) {
            encoder.encodeInline(descriptor).encodeNullableSerializableValue(String.serializer(), value)
        }

        override fun deserialize(decoder: Decoder): String? =
            decoder.decodeInline(descriptor).decodeNullableSerializableValue(String.serializer())
    }

    @Serializable
    private data class FuzzRecord(val value: Long, val name: String)

    private data class CustomContextual(val value: String)

    private object CustomContextualSerializer : KSerializer<CustomContextual> {
        override val descriptor: SerialDescriptor = String.serializer().descriptor

        override fun serialize(encoder: Encoder, value: CustomContextual) {
            encoder.encodeString(value.value)
        }

        override fun deserialize(decoder: Decoder): CustomContextual = CustomContextual(decoder.decodeString())
    }

    private object StringInstantSerializer : KSerializer<Instant> {
        override val descriptor: SerialDescriptor = String.serializer().descriptor

        override fun serialize(encoder: Encoder, value: Instant) {
            encoder.encodeString(value.toString())
        }

        override fun deserialize(decoder: Decoder): Instant = Instant.parse(decoder.decodeString())
    }

    @Serializable
    private data class InstantHolder(@Contextual val instant: Instant)

    @Serializable
    private data class ModuleHolder(
        @Contextual val instant: Instant,
        @Contextual val custom: CustomContextual,
    )
}

