package sc.neko.sef.internal

import sc.neko.sef.SefDecodingException

internal sealed interface SefDescriptor {
    data class Scalar(val typeCode: Int) : SefDescriptor

    data object Any : SefDescriptor

    data class Option(val inner: SefDescriptor) : SefDescriptor

    data class Array(val element: SefDescriptor) : SefDescriptor

    data object Map : SefDescriptor

    data object Union : SefDescriptor

    data class Tag(val typeCode: Int) : SefDescriptor
}

internal object DescriptorParser {
    internal fun parse(input: BinaryInput): SefDescriptor {
        val typeCode = input.readByte()
        if (TypeCode.isScalarDescriptor(typeCode)) {
            return SefDescriptor.Scalar(typeCode)
        }
        return when (typeCode) {
            TypeCode.ANY -> SefDescriptor.Any
            TypeCode.OPTION -> {
                input.enter()
                val inner = try {
                    parse(input)
                } finally {
                    input.leave()
                }
                if (inner == SefDescriptor.Any) {
                    throw SefDecodingException(
                        input.offset,
                        "descriptor sequence 03 02: option(any) is invalid",
                    )
                }
                SefDescriptor.Option(inner)
            }
            TypeCode.ARRAY -> {
                input.enter()
                val element = try {
                    parse(input)
                } finally {
                    input.leave()
                }
                if (element == SefDescriptor.Scalar(TypeCode.UINT8)) {
                    throw SefDecodingException(
                        input.offset,
                        "descriptor sequence 40 10: array(uint8) is invalid",
                    )
                }
                SefDescriptor.Array(element)
            }
            TypeCode.MAP -> SefDescriptor.Map
            TypeCode.UNION -> SefDescriptor.Union
            TypeCode.TIMESTAMP,
            TypeCode.DURATION,
            TypeCode.UUID,
            -> SefDescriptor.Tag(typeCode)
            in 0xC0..0xCF -> throw SefDecodingException(
                input.offset,
                "unknown tag ${typeCode - 0xC0}",
            )
            else -> throw SefDecodingException(
                input.offset,
                "reserved type byte 0x${typeCode.toString(16).uppercase().padStart(2, '0')}",
            )
        }
    }
}

