package sc.neko.sef

import sc.neko.sef.internal.BinaryInput
import sc.neko.sef.internal.BinaryOutput
import sc.neko.sef.internal.CodecPlan
import sc.neko.sef.internal.DecodingState
import sc.neko.sef.internal.EncodingState
import sc.neko.sef.internal.PlanBuilder
import sc.neko.sef.internal.ValueDecoder
import sc.neko.sef.internal.ValueEncoder
import sc.neko.sef.internal.skipValue
import java.util.concurrent.ConcurrentHashMap
import kotlinx.serialization.BinaryFormat
import kotlinx.serialization.DeserializationStrategy
import kotlinx.serialization.SerializationStrategy
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.modules.SerializersModule
import kotlinx.serialization.modules.overwriteWith

private const val DEFAULT_OUTPUT_CAPACITY: Int = 32
private const val MAXIMUM_OUTPUT_CAPACITY_HINT: Int = 1_048_576

public class Sef(
    public val configuration: SefConfiguration = SefConfiguration(),
    serializersModule: SerializersModule = DefaultSefSerializersModule,
) : BinaryFormat {
    override val serializersModule: SerializersModule =
        if (serializersModule === DefaultSefSerializersModule) {
            serializersModule
        } else {
            DefaultSefSerializersModule.overwriteWith(serializersModule)
        }

    private val plans = ConcurrentHashMap<DescriptorIdentity, CachedPlan>()

    override fun <T> encodeToByteArray(
        serializer: SerializationStrategy<T>,
        value: T,
    ): ByteArray {
        val cached = plan(serializer.descriptor)
        val output = BinaryOutput(cached.outputCapacity)
        serializer.serialize(
            ValueEncoder(
                output,
                cached.plan,
                true,
                EncodingState(configuration, serializersModule),
            ),
            value,
        )
        cached.outputCapacity = outputCapacityHint(output.size)
        return output.toByteArray()
    }

    override fun <T> decodeFromByteArray(
        deserializer: DeserializationStrategy<T>,
        bytes: ByteArray,
    ): T {
        val input = BinaryInput(bytes, configuration)
        if (input.remaining == 0) {
            throw SefDecodingException(input.offset, "empty input")
        }
        val value = deserializer.deserialize(
            ValueDecoder(
                input,
                plan(deserializer.descriptor).plan,
                true,
                DecodingState(configuration, serializersModule),
            ),
        )
        if (input.remaining != 0) {
            throw SefDecodingException(input.offset, "${input.remaining} trailing bytes after value")
        }
        return value
    }

    public fun validate(bytes: ByteArray) {
        val input = BinaryInput(bytes, configuration)
        if (input.remaining == 0) {
            throw SefDecodingException(input.offset, "empty input")
        }
        skipValue(input)
        if (input.remaining != 0) {
            throw SefDecodingException(input.offset, "${input.remaining} trailing bytes after value")
        }
    }

    private fun plan(descriptor: SerialDescriptor): CachedPlan =
        plans.computeIfAbsent(DescriptorIdentity(descriptor)) {
            CachedPlan(PlanBuilder(serializersModule, configuration.maxDepth).build(it.descriptor))
        }

    public companion object {
        public val Default: Sef = Sef()
    }
}

private class CachedPlan(
    val plan: CodecPlan,
) {
    @Volatile
    var outputCapacity: Int = DEFAULT_OUTPUT_CAPACITY
}

private class DescriptorIdentity(
    val descriptor: SerialDescriptor,
) {
    override fun equals(other: Any?): Boolean =
        this === other || (other is DescriptorIdentity && descriptor === other.descriptor)

    override fun hashCode(): Int = System.identityHashCode(descriptor)
}

internal fun outputCapacityHint(size: Int): Int = size.coerceAtMost(MAXIMUM_OUTPUT_CAPACITY_HINT)

