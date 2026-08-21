package sc.neko.sef.internal

internal class BinaryOutput(initialCapacity: Int = 32) {
    private var bytes: ByteArray = ByteArray(initialCapacity.coerceAtLeast(1))
    internal var size: Int = 0
        private set

    internal fun writeByte(value: Int) {
        ensureCapacity(1)
        bytes[size++] = value.toByte()
    }

    internal fun writeShortLe(value: Short) {
        ensureCapacity(2)
        val bits = value.toInt()
        bytes[size] = bits.toByte()
        bytes[size + 1] = (bits ushr 8).toByte()
        size += 2
    }

    internal fun writeIntLe(value: Int) {
        ensureCapacity(4)
        bytes[size] = value.toByte()
        bytes[size + 1] = (value ushr 8).toByte()
        bytes[size + 2] = (value ushr 16).toByte()
        bytes[size + 3] = (value ushr 24).toByte()
        size += 4
    }

    internal fun writeLongLe(value: Long) {
        ensureCapacity(8)
        bytes[size] = value.toByte()
        bytes[size + 1] = (value ushr 8).toByte()
        bytes[size + 2] = (value ushr 16).toByte()
        bytes[size + 3] = (value ushr 24).toByte()
        bytes[size + 4] = (value ushr 32).toByte()
        bytes[size + 5] = (value ushr 40).toByte()
        bytes[size + 6] = (value ushr 48).toByte()
        bytes[size + 7] = (value ushr 56).toByte()
        size += 8
    }

    internal fun writeFloatLe(value: Float) {
        writeIntLe(value.toRawBits())
    }

    internal fun writeDoubleLe(value: Double) {
        writeLongLe(value.toRawBits())
    }

    internal fun writeBytes(value: ByteArray) {
        ensureCapacity(value.size)
        value.copyInto(bytes, destinationOffset = size)
        size += value.size
    }

    internal fun writeAscii(value: String) {
        ensureCapacity(value.length)
        for (character in value) {
            bytes[size++] = character.code.toByte()
        }
    }

    internal fun writeVlq(value: Int) {
        require(value >= 0) { "VLQ value must be non-negative" }
        if (value < 0x80) {
            writeByte(value)
            return
        }

        var remaining = value.toLong()
        var encoded = remaining and 0x7F
        var byteCount = 1
        remaining = remaining ushr 7
        while (remaining > 0) {
            remaining--
            encoded = encoded or ((0x80L or (remaining and 0x7F)) shl (byteCount * 8))
            byteCount++
            remaining = remaining ushr 7
        }
        ensureCapacity(byteCount)
        for (index in byteCount - 1 downTo 0) {
            bytes[size++] = (encoded ushr (index * 8)).toByte()
        }
    }

    internal fun compareUnsigned(
        firstStart: Int,
        firstEnd: Int,
        secondStart: Int,
        secondEnd: Int,
    ): Int {
        val sharedLength = minOf(firstEnd - firstStart, secondEnd - secondStart)
        for (index in 0..<sharedLength) {
            val comparison =
                (bytes[firstStart + index].toInt() and 0xFF) -
                    (bytes[secondStart + index].toInt() and 0xFF)
            if (comparison != 0) return comparison
        }
        return (firstEnd - firstStart) - (secondEnd - secondStart)
    }

    internal fun compareUnsigned(other: BinaryOutput): Int {
        val sharedLength = minOf(size, other.size)
        for (index in 0..<sharedLength) {
            val comparison =
                (bytes[index].toInt() and 0xFF) -
                    (other.bytes[index].toInt() and 0xFF)
            if (comparison != 0) return comparison
        }
        return size - other.size
    }

    internal fun writeTo(destination: BinaryOutput) {
        writeRangeTo(destination, 0, size)
    }

    internal fun writeRangeTo(destination: BinaryOutput, start: Int, end: Int) {
        require(start in 0..end && end <= size)
        destination.ensureCapacity(end - start)
        bytes.copyInto(destination.bytes, destination.size, start, end)
        destination.size += end - start
    }

    internal fun toByteArray(): ByteArray = bytes.copyOf(size)

    private fun ensureCapacity(additionalSize: Int) {
        val requiredSize = size + additionalSize
        if (requiredSize <= bytes.size) return

        var capacity = bytes.size
        while (capacity < requiredSize) {
            capacity = (capacity * 2).coerceAtLeast(requiredSize)
        }
        bytes = bytes.copyOf(capacity)
    }
}

