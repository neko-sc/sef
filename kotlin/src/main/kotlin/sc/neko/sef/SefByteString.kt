package sc.neko.sef

import sc.neko.sef.internal.BinaryOutput
import kotlinx.serialization.Serializable

@Serializable(with = SefByteStringSerializer::class)
public class SefByteString(bytes: ByteArray) {
    private val bytes: ByteArray = bytes.copyOf()

    public fun toByteArray(): ByteArray = bytes.copyOf()

    internal val size: Int
        get() = bytes.size

    internal fun writeTo(output: BinaryOutput) {
        output.writeBytes(bytes)
    }

    override fun equals(other: Any?): Boolean =
        this === other || (other is SefByteString && bytes.contentEquals(other.bytes))

    override fun hashCode(): Int = bytes.contentHashCode()

    override fun toString(): String = "SefByteString(${bytes.size} bytes)"
}

