package sc.neko.sef

import java.time.DateTimeException
import java.time.Duration
import java.util.UUID
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerializationException
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.modules.SerializersModule
import kotlinx.serialization.modules.contextual

public object SefTimestampSerializer : KSerializer<SefTimestamp> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("sc.neko.sef.SefTimestamp", PrimitiveKind.LONG)

    override fun serialize(encoder: Encoder, value: SefTimestamp) {
        (encoder as? SefEncoder ?: unsupportedEncoder()).encodeTimestamp(value)
    }

    override fun deserialize(decoder: Decoder): SefTimestamp =
        (decoder as? SefDecoder ?: unsupportedDecoder()).decodeTimestamp()
}

public object SefInstantSerializer : KSerializer<java.time.Instant> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("sc.neko.sef.Instant", PrimitiveKind.LONG)

    override fun serialize(encoder: Encoder, value: java.time.Instant) {
        (encoder as? SefEncoder ?: unsupportedEncoder()).encodeTimestamp(SefTimestamp.fromInstant(value))
    }

    override fun deserialize(decoder: Decoder): java.time.Instant =
        try {
            (decoder as? SefDecoder ?: unsupportedDecoder()).decodeTimestamp().toInstant()
        } catch (exception: DateTimeException) {
            throw SerializationException("SEF timestamp is outside java.time.Instant range", exception)
        }
}

public object SefDurationSerializer : KSerializer<Duration> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("sc.neko.sef.Duration", PrimitiveKind.LONG)

    override fun serialize(encoder: Encoder, value: Duration) {
        (encoder as? SefEncoder ?: unsupportedEncoder()).encodeDuration(value)
    }

    override fun deserialize(decoder: Decoder): Duration =
        (decoder as? SefDecoder ?: unsupportedDecoder()).decodeDuration()
}

public object SefUUIDSerializer : KSerializer<UUID> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("sc.neko.sef.UUID", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: UUID) {
        (encoder as? SefEncoder ?: unsupportedEncoder()).encodeUUID(value)
    }

    override fun deserialize(decoder: Decoder): UUID =
        (decoder as? SefDecoder ?: unsupportedDecoder()).decodeUUID()
}

public object SefRawSerializer : KSerializer<SefRaw> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("sc.neko.sef.Raw", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: SefRaw) {
        (encoder as? SefEncoder ?: unsupportedEncoder()).encodeRaw(value)
    }

    override fun deserialize(decoder: Decoder): SefRaw =
        (decoder as? SefDecoder ?: unsupportedDecoder()).decodeRaw()
}

public object SefByteStringSerializer : KSerializer<SefByteString> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("sc.neko.sef.ByteString", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: SefByteString) {
        (encoder as? SefEncoder ?: unsupportedEncoder()).encodeByteString(value)
    }

    override fun deserialize(decoder: Decoder): SefByteString =
        (decoder as? SefDecoder ?: unsupportedDecoder()).decodeByteString()
}

public val DefaultSefSerializersModule: SerializersModule = SerializersModule {
    contextual(java.time.Instant::class, SefInstantSerializer)
    contextual(Duration::class, SefDurationSerializer)
    contextual(UUID::class, SefUUIDSerializer)
}

private fun unsupportedEncoder(): Nothing =
    throw SerializationException("SEF serializers require a SefEncoder")

private fun unsupportedDecoder(): Nothing =
    throw SerializationException("SEF serializers require a SefDecoder")

