package sc.neko.sef.internal

import sc.neko.sef.SefConfiguration
import sc.neko.sef.SefDecodingException

internal class BinaryInput(
    internal val bytes: ByteArray,
    internal val configuration: SefConfiguration,
    private var depth: Int = 0,
    totalElements: Long = 0,
) {
    internal var offset: Int = 0
        private set

    internal val remaining: Int
        get() = bytes.size - offset

    internal var totalElements: Long = totalElements
        private set

    internal fun chargeElements(count: Int) {
        totalElements += count.toLong() + 1
        if (totalElements > configuration.maxTotalElements.toLong()) {
            throw SefDecodingException(
                offset,
                "total element count $totalElements exceeds limit ${configuration.maxTotalElements}",
            )
        }
    }

    internal fun readByte(): Int {
        requireAvailable(1)
        return bytes[offset++].toInt() and 0xFF
    }

    internal fun peekByte(): Int {
        requireAvailable(1)
        return bytes[offset].toInt() and 0xFF
    }

    internal fun readBytes(length: Int): ByteArray {
        requireAvailable(length)
        return bytes.copyOfRange(offset, offset + length).also { offset += length }
    }

    internal fun skip(length: Int) {
        requireAvailable(length)
        offset += length
    }

    internal fun readShortLe(): Short {
        requireAvailable(2)
        val value =
            (bytes[offset].toInt() and 0xFF) or
                ((bytes[offset + 1].toInt() and 0xFF) shl 8)
        offset += 2
        return value.toShort()
    }

    internal fun readIntLe(): Int {
        requireAvailable(4)
        val value =
            (bytes[offset].toInt() and 0xFF) or
                ((bytes[offset + 1].toInt() and 0xFF) shl 8) or
                ((bytes[offset + 2].toInt() and 0xFF) shl 16) or
                ((bytes[offset + 3].toInt() and 0xFF) shl 24)
        offset += 4
        return value
    }

    internal fun readLongLe(): Long {
        requireAvailable(8)
        val value =
            (bytes[offset].toLong() and 0xFF) or
                ((bytes[offset + 1].toLong() and 0xFF) shl 8) or
                ((bytes[offset + 2].toLong() and 0xFF) shl 16) or
                ((bytes[offset + 3].toLong() and 0xFF) shl 24) or
                ((bytes[offset + 4].toLong() and 0xFF) shl 32) or
                ((bytes[offset + 5].toLong() and 0xFF) shl 40) or
                ((bytes[offset + 6].toLong() and 0xFF) shl 48) or
                ((bytes[offset + 7].toLong() and 0xFF) shl 56)
        offset += 8
        return value
    }

    internal fun enter(levels: Int = 1) {
        depth += levels
        if (depth > configuration.maxDepth) {
            throw SefDecodingException(offset, "nesting exceeds depth limit ${configuration.maxDepth}")
        }
    }

    internal fun leave(levels: Int = 1) {
        depth -= levels
    }

    /** Value-head nesting is limited on its own, never added to value depth (RFC 10.2.1). */
    internal fun checkDescriptorDepth(descriptorDepth: Int) {
        if (descriptorDepth > configuration.maxDepth) {
            throw SefDecodingException(offset, "descriptor nesting exceeds depth limit ${configuration.maxDepth}")
        }
    }

    internal fun copyRange(start: Int, end: Int): ByteArray = bytes.copyOfRange(start, end)

    internal fun requireRemaining(length: Int, description: String) {
        if (length > remaining) {
            throw SefDecodingException(offset, "truncated $description payload")
        }
    }

    internal fun matchesRange(expected: ByteArray): Boolean {
        if (expected.size > remaining) return false
        for (index in expected.indices) {
            if (bytes[offset + index] != expected[index]) return false
        }
        offset += expected.size
        return true
    }

    internal fun compareRange(
        firstStart: Int,
        firstEnd: Int,
        secondStart: Int,
        secondEnd: Int,
    ): Int = compareUnsigned(firstStart, firstEnd, secondStart, secondEnd)

    internal fun compareRange(start: Int, end: Int, other: ByteArray): Int {
        val sharedLength = minOf(end - start, other.size)
        for (index in 0..<sharedLength) {
            val comparison =
                (bytes[start + index].toInt() and 0xFF) -
                    (other[index].toInt() and 0xFF)
            if (comparison != 0) return comparison
        }
        return end - start - other.size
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

    private fun requireAvailable(length: Int) {
        if (length < 0 || length > remaining) {
            throw SefDecodingException(
                offset,
                "truncated: need $length bytes, have $remaining",
            )
        }
    }
}

