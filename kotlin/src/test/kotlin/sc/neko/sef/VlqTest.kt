package sc.neko.sef

import sc.neko.sef.internal.BinaryInput
import sc.neko.sef.internal.Vlq
import org.junit.jupiter.api.Assertions.assertArrayEquals
import org.junit.jupiter.api.Assertions.assertEquals
import org.junit.jupiter.api.Assertions.assertThrows
import org.junit.jupiter.api.Test

internal class VlqTest {
    @Test
    fun boundariesRoundTrip() {
        val values = listOf(0L, 127L, 128L, 16_511L, 16_512L, 0xFFFF_FFFFL)

        for (value in values) {
            val encoded = Vlq.encode(value)
            assertEquals(value, Vlq.decode(BinaryInput(encoded, SefConfiguration())))
            assertArrayEquals(encoded, Vlq.encode(value))
        }
    }

    @Test
    fun encodeRejectsTwoToTheThirtySecond() {
        assertThrows(IllegalArgumentException::class.java) {
            Vlq.encode(0x1_0000_0000L)
        }
    }

    @Test
    fun decodeRejectsTruncation() {
        assertThrows(SefDecodingException::class.java) {
            Vlq.decode(BinaryInput(byteArrayOf(0x80.toByte()), SefConfiguration()))
        }
    }

    @Test
    fun decodeRejectsHostileContinuations() {
        assertThrows(SefDecodingException::class.java) {
            Vlq.decode(
                BinaryInput(
                    ByteArray(64) { 0x80.toByte() },
                    SefConfiguration(),
                ),
            )
        }
    }
}

