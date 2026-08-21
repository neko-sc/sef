package sc.neko.sef.internal

import sc.neko.sef.SefDecodingException

internal object Vlq {
    private const val MAX_VALUE: Long = 0xFFFF_FFFFL

    internal fun encode(value: Long): ByteArray {
        require(value in 0..MAX_VALUE) { "VLQ value must be in 0..2^32-1" }

        val bytes = ByteArray(5)
        var index = bytes.lastIndex
        var remaining = value
        bytes[index] = (remaining and 0x7F).toByte()
        remaining = remaining ushr 7
        while (remaining > 0) {
            remaining--
            bytes[--index] = (0x80 or (remaining and 0x7F).toInt()).toByte()
            remaining = remaining ushr 7
        }
        return bytes.copyOfRange(index, bytes.size)
    }

    internal fun decode(input: BinaryInput): Long {
        var value = 0L
        while (true) {
            val byte = input.readByte()
            val payload = (byte and 0x7F).toLong()
            if (value > (MAX_VALUE - payload) ushr 7) {
                throw SefDecodingException(input.offset, "VLQ value exceeds maximum 2^32-1")
            }
            value = (value shl 7) or payload
            if (byte and 0x80 == 0) return value
            if (value == MAX_VALUE) {
                throw SefDecodingException(input.offset, "VLQ value exceeds maximum 2^32-1")
            }
            value++
        }
    }
}

