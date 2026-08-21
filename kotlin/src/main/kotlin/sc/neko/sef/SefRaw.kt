package sc.neko.sef

import sc.neko.sef.internal.BinaryOutput
import kotlinx.serialization.Serializable

@Serializable(with = SefRawSerializer::class)
public class SefRaw private constructor(
    private val bytes: ByteArray,
    @Suppress("UNUSED_PARAMETER") trusted: Unit,
) {
    public constructor(bytes: ByteArray) : this(bytes.copyOf().also(Sef.Default::validate), Unit)

    public constructor(bytes: ByteArray, sef: Sef) : this(bytes.copyOf().also(sef::validate), Unit)

    public fun toByteArray(): ByteArray = bytes.copyOf()

    internal fun writeTo(output: BinaryOutput) {
        output.writeBytes(bytes)
    }

    override fun equals(other: Any?): Boolean =
        this === other || (other is SefRaw && bytes.contentEquals(other.bytes))

    override fun hashCode(): Int = bytes.contentHashCode()

    override fun toString(): String = "SefRaw(${bytes.size} bytes)"

    internal companion object {
        internal fun decoded(bytes: ByteArray): SefRaw = SefRaw(bytes, Unit)
    }
}

