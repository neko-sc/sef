package sc.neko.sef

import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.serializer
import org.junit.jupiter.api.Assertions.assertArrayEquals
import org.junit.jupiter.api.Assertions.assertEquals
import org.junit.jupiter.api.Assertions.assertThrows
import org.junit.jupiter.api.Test

internal class ElementLimitTest {
    @Test
    fun cumulativeElementLimitAppliesToValidationTypedDecodeAndEncode() {
        val serializer = ListSerializer(ListSerializer(Int.serializer()))
        val value = listOf(listOf(1, 2), listOf(3, 4))
        val bytes = Sef.Default.encodeToByteArray(serializer, value)
        val limited = Sef(SefConfiguration(maxElements = 3, maxTotalElements = 5))

        assertThrows(SefDecodingException::class.java) { limited.validate(bytes) }
        assertThrows(SefDecodingException::class.java) {
            limited.decodeFromByteArray(serializer, bytes)
        }
        assertThrows(SefEncodingException::class.java) {
            limited.encodeToByteArray(serializer, value)
        }
    }

    @Test
    fun embeddedRawElementsCountTowardTheEncodeTotal() {
        val serializer = ListSerializer(SefRawSerializer)
        val raw = SefRaw(VectorModel.hex("40 1A 00"))
        val limited = Sef(SefConfiguration(maxTotalElements = 4))

        assertThrows(SefDecodingException::class.java) {
            limited.decodeFromByteArray(serializer, VectorModel.hex("40 02 02 40 1A 00 40 1A 00"))
        }
        assertThrows(SefDecodingException::class.java) { limited.encodeToByteArray(serializer, listOf(raw, raw)) }
        assertArrayEquals(VectorModel.hex("40 02 01 40 1A 00"), limited.encodeToByteArray(serializer, listOf(raw)))
    }

    @Test
    fun cumulativeElementLimitDefaultsToTwiceElementLimitWithSaturation() {
        assertEquals(20, SefConfiguration(maxElements = 10).maxTotalElements)
        assertEquals(Int.MAX_VALUE, SefConfiguration(maxElements = Int.MAX_VALUE).maxTotalElements)
    }

    @Test
    fun cumulativeElementLimitMustBePositive() {
        assertThrows(IllegalArgumentException::class.java) {
            SefConfiguration(maxTotalElements = 0)
        }
    }

    @Test
    fun sefExceptionsCanBeSubclassedAndCaughtAsBaseTypes() {
        assertThrows(SefDecodingException::class.java) { throw TestDecodingException() }
        assertThrows(SefEncodingException::class.java) { throw TestEncodingException() }
    }

    private class TestDecodingException : SefDecodingException(0, "test")

    private class TestEncodingException : SefEncodingException("test")
}

