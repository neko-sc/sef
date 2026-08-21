package sc.neko.sef.internal

internal object TypeCode {
    const val BOOL: Int = 0x01
    const val ANY: Int = 0x02
    const val OPTION: Int = 0x03

    const val UINT8: Int = 0x10
    const val UINT16: Int = 0x11
    const val UINT32: Int = 0x12
    const val UINT64: Int = 0x13

    const val INT8: Int = 0x18
    const val INT16: Int = 0x19
    const val INT32: Int = 0x1A
    const val INT64: Int = 0x1B

    const val FLOAT32: Int = 0x20
    const val FLOAT64: Int = 0x21

    const val BYTES: Int = 0x30
    const val STRING: Int = 0x31

    const val ARRAY: Int = 0x40
    const val MAP: Int = 0x41
    const val UNION: Int = 0x42

    const val TIMESTAMP: Int = 0xC0
    const val DURATION: Int = 0xC1
    const val UUID: Int = 0xC2

    fun isScalarDescriptor(type: Int): Boolean =
        type == BOOL ||
            type in UINT8..UINT64 ||
            type in INT8..INT64 ||
            type == FLOAT32 ||
            type == FLOAT64 ||
            type == BYTES ||
            type == STRING

    fun isValidMapKey(type: Int): Boolean =
        type == BOOL ||
            type in UINT8..UINT64 ||
            type in INT8..INT64 ||
            type == BYTES ||
            type == STRING

    fun isTag(type: Int): Boolean = type in 0xC0..0xCF
}

