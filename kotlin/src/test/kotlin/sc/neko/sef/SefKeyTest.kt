package sc.neko.sef

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import org.junit.jupiter.api.Assertions.assertArrayEquals
import org.junit.jupiter.api.Assertions.assertEquals
import org.junit.jupiter.api.Assertions.assertThrows
import org.junit.jupiter.api.Test

internal class SefKeyTest {
    @Test
    fun everyIntegerWidthAndBoundaryRoundTrips() {
        val value = AllKeys(1, 2, 3, 4, 5, 6, 7, 8)

        assertEquals(value, roundTrip(value))
        assertEquals(UnsignedMaximum(1), roundTrip(UnsignedMaximum(1)))
        assertEquals(SignedBoundaries(1, 2), roundTrip(SignedBoundaries(1, 2)))
    }

    @Test
    fun mixedIntegerAndStringKeysUseCanonicalByteOrder() {
        assertArrayEquals(
            VectorModel.hex("41 02 11 01 00 1A 01 00 00 00 31 01 62 1A 02 00 00 00"),
            Sef.Default.encodeToByteArray(Mixed.serializer(), Mixed(1, 2)),
        )
    }

    @Test
    fun malformedOutOfRangeAndDuplicateKeysFailDuringPlanBuild() {
        assertThrows(SefEncodingException::class.java) {
            Sef.Default.encodeToByteArray(Malformed.serializer(), Malformed(1))
        }
        assertThrows(SefEncodingException::class.java) {
            Sef.Default.encodeToByteArray(OutOfRange.serializer(), OutOfRange(1))
        }
        assertThrows(SefEncodingException::class.java) {
            Sef.Default.encodeToByteArray(Duplicate.serializer(), Duplicate(1, 2))
        }
    }

    @Test
    fun serialNameStillControlsStringKeys() {
        assertArrayEquals(
            VectorModel.hex("41 01 31 01 78 1A 01 00 00 00"),
            Sef.Default.encodeToByteArray(Renamed.serializer(), Renamed(1)),
        )
    }

    @Test
    fun unknownIntegerKeysFollowEvolutionConfiguration() {
        val bytes = VectorModel.hex("41 02 10 01 1A 02 00 00 00 31 01 61 1A 01 00 00 00")

        assertEquals(Evolving(1), Sef.Default.decodeFromByteArray(Evolving.serializer(), bytes))
        assertThrows(SefDecodingException::class.java) {
            Sef(SefConfiguration(rejectUnknownKeys = true)).decodeFromByteArray(Evolving.serializer(), bytes)
        }
    }

    private fun <T> roundTrip(value: T): T {
        @Suppress("UNCHECKED_CAST")
        val serializer = when (value) {
            is AllKeys -> AllKeys.serializer()
            is UnsignedMaximum -> UnsignedMaximum.serializer()
            is SignedBoundaries -> SignedBoundaries.serializer()
            else -> error("unsupported test value")
        } as kotlinx.serialization.KSerializer<T>
        return Sef.Default.decodeFromByteArray(serializer, Sef.Default.encodeToByteArray(serializer, value))
    }

    @Serializable
    private data class AllKeys(
        @SefKey(SefKeyType.UINT8, "255") val a: Int,
        @SefKey(SefKeyType.UINT16, "65535") val b: Int,
        @SefKey(SefKeyType.UINT32, "4294967295") val c: Int,
        @SefKey(SefKeyType.UINT64, "18446744073709551615") val d: Int,
        @SefKey(SefKeyType.INT8, "-1") val e: Int,
        @SefKey(SefKeyType.INT16, "-32768") val f: Int,
        @SefKey(SefKeyType.INT32, "-2147483648") val g: Int,
        @SefKey(SefKeyType.INT64, "9223372036854775807") val h: Int,
    )

    @Serializable
    private data class UnsignedMaximum(
        @SefKey(SefKeyType.UINT64, "18446744073709551615") val value: Int,
    )

    @Serializable
    private data class SignedBoundaries(
        @SefKey(SefKeyType.INT64, "-9223372036854775808") val minimum: Int,
        @SefKey(SefKeyType.INT8, "-1") val negativeOne: Int,
    )

    @Serializable
    private data class Mixed(
        @SefKey(SefKeyType.UINT16, "1") val a: Int,
        val b: Int,
    )

    @Serializable
    private data class Malformed(@SefKey(SefKeyType.UINT8, "x") val value: Int)

    @Serializable
    private data class OutOfRange(@SefKey(SefKeyType.UINT8, "256") val value: Int)

    @Serializable
    private data class Duplicate(
        @SefKey(SefKeyType.UINT8, "1") val first: Int,
        @SefKey(SefKeyType.UINT8, "1") val second: Int,
    )

    @Serializable
    private data class Renamed(@SerialName("x") val value: Int)

    @Serializable
    private data class Evolving(val a: Int)
}

