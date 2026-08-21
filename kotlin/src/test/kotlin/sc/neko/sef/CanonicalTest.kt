package sc.neko.sef

import org.junit.jupiter.api.Assertions.assertThrows
import org.junit.jupiter.api.Test

internal class CanonicalTest {
    @Test
    fun rejectsNoncanonicalFloatNaN() {
        assertInvalid("20 01 00 C0 7F")
    }

    @Test
    fun rejectsNegativeZero() {
        assertInvalid("21 00 00 00 00 00 00 00 80")
    }

    @Test
    fun rejectsBadUtf8() {
        assertInvalid("31 01 FF")
    }

    @Test
    fun rejectsTrailingByte() {
        assertInvalid("01 00 00")
    }

    @Test
    fun rejectsEmptyInput() {
        assertInvalid("")
    }

    @Test
    fun rejectsDepthBeyondLimit() {
        val descriptor = buildList {
            repeat(3) { add("40") }
            add("31")
            repeat(3) { add("00") }
        }.joinToString(" ")

        assertThrows(SefDecodingException::class.java) {
            Sef(SefConfiguration(maxDepth = 2)).validate(VectorModel.hex(descriptor))
        }
    }

    @Test
    fun rejectsUnknownTag() {
        assertInvalid("C3")
    }

    @Test
    fun rejectsArrayOfUint8Descriptor() {
        assertInvalid("40 10 00")
    }

    @Test
    fun rejectsOptionOfAnyDescriptor() {
        assertInvalid("03 02 00")
    }

    @Test
    fun rejectsOutOfOrderMapKeys() {
        assertInvalid("41 02 31 01 62 01 00 31 01 61 01 00")
    }

    @Test
    fun rejectsDuplicateMapKeys() {
        assertInvalid("41 02 31 01 61 01 00 31 01 61 01 01")
    }

    private fun assertInvalid(hex: String) {
        assertThrows(SefDecodingException::class.java) {
            Sef.Default.validate(VectorModel.hex(hex))
        }
    }
}

