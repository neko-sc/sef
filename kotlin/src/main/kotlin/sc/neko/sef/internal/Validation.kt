package sc.neko.sef.internal

import sc.neko.sef.SefDecodingException

private const val NEGATIVE_ZERO_FLOAT_BITS: Int = Int.MIN_VALUE
private const val FLOAT_EXPONENT_MASK: Int = 0x7F80_0000
private const val FLOAT_SIGNIFICAND_MASK: Int = 0x007F_FFFF
private const val CANONICAL_FLOAT_NAN_BITS: Int = 0x7FC0_0000

private const val NEGATIVE_ZERO_DOUBLE_BITS: Long = Long.MIN_VALUE
private const val DOUBLE_EXPONENT_MASK: Long = 0x7FF0_0000_0000_0000L
private const val DOUBLE_SIGNIFICAND_MASK: Long = 0x000F_FFFF_FFFF_FFFFL
private const val CANONICAL_DOUBLE_NAN_BITS: Long = 0x7FF8_0000_0000_0000L
private const val MAX_TIMESTAMP_NANOSECONDS: Long = 999_999_999L

internal fun skipValue(input: BinaryInput) {
    val descriptor = DescriptorParser.parse(input)
    if (descriptor == SefDescriptor.Any) {
        throw SefDecodingException(input.offset, "0x02 (any) is not a value type byte")
    }
    skipPayload(input, descriptor)
}

internal fun skipPayload(input: BinaryInput, descriptor: SefDescriptor) {
    when (descriptor) {
        is SefDescriptor.Scalar -> skipScalarPayload(input, descriptor.typeCode)
        SefDescriptor.Any -> skipValue(input)
        is SefDescriptor.Option -> {
            input.enter()
            when (val presence = input.readByte()) {
                0 -> Unit
                1 -> skipPayload(input, descriptor.inner)
                else -> throw SefDecodingException(
                    input.offset,
                    "invalid option presence byte 0x${presence.hexByte()}",
                )
            }
            input.leave()
        }
        is SefDescriptor.Array -> {
            val count = readLength(input, input.configuration.maxElements, "element count")
            input.chargeElements(count)
            input.enter()
            try {
                repeat(count) {
                    skipPayload(input, descriptor.element)
                }
            } finally {
                input.leave()
            }
        }
        SefDescriptor.Map -> skipMapPayload(input)
        SefDescriptor.Union -> {
            readUnionName(input)
            input.chargeElements(1)
            input.enter()
            try {
                skipValue(input)
            } finally {
                input.leave()
            }
        }
        is SefDescriptor.Tag -> skipTagPayload(input, descriptor.typeCode)
    }
}

private fun skipScalarPayload(input: BinaryInput, typeCode: Int) {
    when (typeCode) {
        TypeCode.BOOL -> {
            val payload = input.readByte()
            if (payload !in 0..1) {
                throw SefDecodingException(
                    input.offset,
                    "invalid bool payload 0x${payload.hexByte()}",
                )
            }
        }
        TypeCode.UINT8,
        TypeCode.INT8,
        -> input.skip(1)
        TypeCode.UINT16,
        TypeCode.INT16,
        -> input.skip(2)
        TypeCode.UINT32,
        TypeCode.INT32,
        -> input.skip(4)
        TypeCode.UINT64,
        TypeCode.INT64,
        -> input.skip(8)
        TypeCode.FLOAT32 -> validateFloat32(input)
        TypeCode.FLOAT64 -> validateFloat64(input)
        TypeCode.BYTES -> input.skip(
            readLength(input, input.configuration.maxByteLength, "byte length"),
        )
        TypeCode.STRING -> {
            val length = readLength(input, input.configuration.maxByteLength, "byte length")
            val stringOffset = input.offset
            validateUtf8(input.readBytes(length), stringOffset)
        }
        else -> throw SefDecodingException(input.offset, "invalid scalar descriptor")
    }
}

private fun validateFloat32(input: BinaryInput) {
    val bits = input.readIntLe()
    if (bits == NEGATIVE_ZERO_FLOAT_BITS) {
        throw SefDecodingException(input.offset, "negative zero float32 is not canonical")
    }
    if (
        bits and FLOAT_EXPONENT_MASK == FLOAT_EXPONENT_MASK &&
        bits and FLOAT_SIGNIFICAND_MASK != 0 &&
        bits != CANONICAL_FLOAT_NAN_BITS
    ) {
        throw SefDecodingException(input.offset, "non-canonical float32 NaN")
    }
}

private fun validateFloat64(input: BinaryInput) {
    val bits = input.readLongLe()
    if (bits == NEGATIVE_ZERO_DOUBLE_BITS) {
        throw SefDecodingException(input.offset, "negative zero float64 is not canonical")
    }
    if (
        bits and DOUBLE_EXPONENT_MASK == DOUBLE_EXPONENT_MASK &&
        bits and DOUBLE_SIGNIFICAND_MASK != 0L &&
        bits != CANONICAL_DOUBLE_NAN_BITS
    ) {
        throw SefDecodingException(input.offset, "non-canonical float64 NaN")
    }
}

private fun skipTagPayload(input: BinaryInput, typeCode: Int) {
    when (typeCode) {
        TypeCode.TIMESTAMP -> {
            input.skip(8)
            val nanoseconds = input.readIntLe().toLong() and 0xFFFF_FFFFL
            if (nanoseconds > MAX_TIMESTAMP_NANOSECONDS) {
                throw SefDecodingException(
                    input.offset,
                    "timestamp nanoseconds $nanoseconds out of range 0..999999999",
                )
            }
        }
        TypeCode.DURATION -> input.skip(8)
        TypeCode.UUID -> input.skip(16)
        else -> throw SefDecodingException(input.offset, "unknown tag ${typeCode - 0xC0}")
    }
}

private fun skipMapPayload(input: BinaryInput) {
    val count = readLength(input, input.configuration.maxElements, "element count")
    input.chargeElements(count)
    input.enter()
    try {
        var previousStart = -1
        var previousEnd = -1
        repeat(count) {
            val keyStart = input.offset
            val keyType = input.peekByte()
            if (!TypeCode.isValidMapKey(keyType)) {
                throw SefDecodingException(
                    input.offset,
                    "type 0x${keyType.hexByte()} is not a valid map key type",
                )
            }
            skipValue(input)
            val keyEnd = input.offset
            if (previousStart >= 0) {
                when (input.compareUnsigned(previousStart, previousEnd, keyStart, keyEnd)) {
                    0 -> throw SefDecodingException(input.offset, "duplicate map key")
                    in 1..Int.MAX_VALUE ->
                        throw SefDecodingException(input.offset, "map keys out of canonical order")
                }
            }
            previousStart = keyStart
            previousEnd = keyEnd
            skipValue(input)
        }
    } finally {
        input.leave()
    }
}

internal fun readUnionName(input: BinaryInput): String {
    val nameOffset = input.offset
    val length = readLength(input, input.configuration.maxByteLength, "union name byte length")
    if (length == 0) {
        throw SefDecodingException(input.offset, "union variant name must not be empty")
    }
    input.requireRemaining(length, "union name")
    val name = decodeUtf8(input.bytes, input.offset, length, nameOffset)
    input.skip(length)
    return name
}

internal fun readLength(input: BinaryInput, limit: Int, description: String): Int {
    val value = Vlq.decode(input)
    if (value > limit.toLong()) {
        throw SefDecodingException(
            input.offset,
            "$description $value exceeds limit $limit",
        )
    }
    return value.toInt()
}

private fun Int.hexByte(): String = toString(16).uppercase().padStart(2, '0')

