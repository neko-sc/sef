package sc.neko.sef.internal

internal sealed interface CodecPlan {
    val descriptorBytes: ByteArray?
    val allowedAsMapKey: Boolean
}

/** Option and array bytes in this plan's value head (RFC 10.2.1); 0 for headless plans. */
internal val CodecPlan.descriptorDepth: Int
    get() = (descriptorBytes?.size ?: 1) - 1

internal data class ScalarPlan(
    val typeCode: Int,
) : CodecPlan {
    override val descriptorBytes: ByteArray = byteArrayOf(typeCode.toByte())
    override val allowedAsMapKey: Boolean =
        typeCode == TypeCode.BOOL ||
            typeCode in TypeCode.UINT8..TypeCode.UINT64 ||
            typeCode in TypeCode.INT8..TypeCode.INT64 ||
            typeCode == TypeCode.STRING
}

internal class EnumPlan(
    val entryNames: List<String>,
    val entryBytes: List<ByteArray>,
    val encodedEntries: List<ByteArray>,
    val indexByName: Map<String, Int>,
) : CodecPlan {
    override val descriptorBytes: ByteArray = byteArrayOf(TypeCode.STRING.toByte())
    override val allowedAsMapKey: Boolean = true
}

internal data object BytesPlan : CodecPlan {
    override val descriptorBytes: ByteArray = byteArrayOf(TypeCode.BYTES.toByte())
    override val allowedAsMapKey: Boolean = false
}

internal data object ByteStringPlan : CodecPlan {
    override val descriptorBytes: ByteArray = byteArrayOf(TypeCode.BYTES.toByte())
    override val allowedAsMapKey: Boolean = true
}

internal enum class TagKind {
    TIMESTAMP,
    INSTANT,
    DURATION,
    UUID,
}

internal data class TagPlan(
    val kind: TagKind,
) : CodecPlan {
    override val descriptorBytes: ByteArray = byteArrayOf(
        when (kind) {
            TagKind.TIMESTAMP, TagKind.INSTANT -> TypeCode.TIMESTAMP
            TagKind.DURATION -> TypeCode.DURATION
            TagKind.UUID -> TypeCode.UUID
        }.toByte(),
    )
    override val allowedAsMapKey: Boolean = false
}

internal data object RawPlan : CodecPlan {
    override val descriptorBytes: ByteArray? = null
    override val allowedAsMapKey: Boolean = false
}

/**
 * Stands in for the rest of a value head past the depth limit. Its one byte
 * puts the head over the limit, so the head is rejected before it is written
 * or read, and this plan is never used.
 */
internal data object TruncatedHeadPlan : CodecPlan {
    override val descriptorBytes: ByteArray = byteArrayOf(TypeCode.ANY.toByte())
    override val allowedAsMapKey: Boolean = false
}

internal data class OptionPlan(
    val inner: CodecPlan,
) : CodecPlan {
    override val descriptorBytes: ByteArray =
        byteArrayOf(TypeCode.OPTION.toByte()) + requireNotNull(inner.descriptorBytes)
    override val allowedAsMapKey: Boolean = false
}

internal data class ArrayPlan(
    val element: CodecPlan,
) : CodecPlan {
    override val descriptorBytes: ByteArray =
        byteArrayOf(TypeCode.ARRAY.toByte()) +
            (element.descriptorBytes ?: byteArrayOf(TypeCode.ANY.toByte()))
    override val allowedAsMapKey: Boolean = false
}

internal class UnionPlan : CodecPlan {
    override val descriptorBytes: ByteArray = byteArrayOf(TypeCode.UNION.toByte())
    override val allowedAsMapKey: Boolean = false

    lateinit var variantsBySerialName: Map<String, CodecPlan>
    lateinit var encodedNamesBySerialName: Map<String, ByteArray>
    lateinit var descriptorsBySerialName: Map<String, kotlinx.serialization.descriptors.SerialDescriptor>
}

/** A map whose value plan, which starts its own value head, is built on first use. */
internal class MapPlan(
    val key: CodecPlan,
    value: Lazy<CodecPlan>,
) : CodecPlan {
    override val descriptorBytes: ByteArray = byteArrayOf(TypeCode.MAP.toByte())
    override val allowedAsMapKey: Boolean = false

    val value: CodecPlan by value
}

internal class ClassPlan : CodecPlan {
    override val descriptorBytes: ByteArray = byteArrayOf(TypeCode.MAP.toByte())
    override val allowedAsMapKey: Boolean = false

    lateinit var fields: List<ClassFieldPlan>
    lateinit var fieldsByDeclarationIndex: List<ClassFieldPlan>
    lateinit var fieldsByEncodedKey: Map<ByteArrayKey, ClassFieldPlan>
}

internal data class ClassFieldPlan(
    val name: String,
    val encodedKey: ByteArray,
    val plan: CodecPlan,
    val declarationIndex: Int,
)

internal class ByteArrayKey(bytes: ByteArray) {
    private val bytes: ByteArray = bytes.copyOf()

    override fun equals(other: Any?): Boolean =
        this === other || (other is ByteArrayKey && bytes.contentEquals(other.bytes))

    override fun hashCode(): Int = bytes.contentHashCode()
}

internal fun compareUnsigned(first: ByteArray, second: ByteArray): Int {
    val sharedLength = minOf(first.size, second.size)
    for (index in 0..<sharedLength) {
        val comparison = (first[index].toInt() and 0xFF) - (second[index].toInt() and 0xFF)
        if (comparison != 0) return comparison
    }
    return first.size - second.size
}

