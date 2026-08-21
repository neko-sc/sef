@file:OptIn(
    kotlinx.serialization.ExperimentalSerializationApi::class,
    kotlinx.serialization.InternalSerializationApi::class,
)

package sc.neko.sef

import java.time.Duration
import java.util.UUID
import kotlinx.serialization.KSerializer
import kotlinx.serialization.descriptors.PolymorphicKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.descriptors.buildClassSerialDescriptor
import kotlinx.serialization.descriptors.buildSerialDescriptor
import kotlinx.serialization.encoding.CompositeDecoder
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.builtins.ByteArraySerializer
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.MapSerializer
import kotlinx.serialization.builtins.nullable
import kotlinx.serialization.builtins.serializer
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive

internal data class TypedVector(
    val serializer: KSerializer<Any?>,
    val value: Any?,
)

private data class VectorUnion(
    val variant: String,
    val value: Any?,
)

private class VectorUnionSerializer(
    private val variants: Map<String, KSerializer<Any?>>,
) : KSerializer<VectorUnion> {
    override val descriptor: SerialDescriptor = buildSerialDescriptor(
        "sc.neko.sef.VectorUnion.${variants.keys.joinToString(".")}",
        PolymorphicKind.SEALED,
    ) {
        element("type", PrimitiveSerialDescriptor("type", PrimitiveKind.STRING))
        element(
            "value",
            buildClassSerialDescriptor("sc.neko.sef.VectorUnion.Variants.${variants.keys.joinToString(".")}") {
                for ((name, serializer) in variants) element(name, serializer.descriptor)
            },
        )
    }

    override fun serialize(encoder: Encoder, value: VectorUnion) {
        val childSerializer = variants.getValue(value.variant)
        encoder.beginStructure(descriptor).apply {
            encodeStringElement(descriptor, 0, value.variant)
            encodeSerializableElement(descriptor, 1, childSerializer, value.value)
            endStructure(descriptor)
        }
    }

    override fun deserialize(decoder: Decoder): VectorUnion {
        val composite = decoder.beginStructure(descriptor)
        check(composite.decodeElementIndex(descriptor) == 0)
        val variant = composite.decodeStringElement(descriptor, 0)
        check(composite.decodeElementIndex(descriptor) == 1)
        val value = composite.decodeSerializableElement(descriptor, 1, variants.getValue(variant))
        check(composite.decodeElementIndex(descriptor) == CompositeDecoder.DECODE_DONE)
        composite.endStructure(descriptor)
        return VectorUnion(variant, value)
    }
}

internal fun buildTypedVector(element: JsonElement): TypedVector? {
    val value = element.jsonObject
    return when (value.getValue("type").jsonPrimitive.content) {
        "bool" -> typed(Boolean.serializer(), value.getValue("value").jsonPrimitive.boolean)
        "uint8" -> typed(UByte.serializer(), value.getValue("value").jsonPrimitive.content.toUByte())
        "uint16" -> typed(UShort.serializer(), value.getValue("value").jsonPrimitive.content.toUShort())
        "uint32" -> typed(UInt.serializer(), value.getValue("value").jsonPrimitive.content.toUInt())
        "uint64" -> typed(ULong.serializer(), value.getValue("value").jsonPrimitive.content.toULong())
        "int8" -> typed(Byte.serializer(), value.getValue("value").jsonPrimitive.content.toByte())
        "int16" -> typed(Short.serializer(), value.getValue("value").jsonPrimitive.content.toShort())
        "int32" -> typed(Int.serializer(), value.getValue("value").jsonPrimitive.content.toInt())
        "int64" -> typed(Long.serializer(), value.getValue("value").jsonPrimitive.content.toLong())
        "float32" -> typed(
            Float.serializer(),
            Float.fromBits(value.getValue("bits").jsonPrimitive.content.toUInt(16).toInt()),
        )
        "float64" -> typed(
            Double.serializer(),
            Double.fromBits(value.getValue("bits").jsonPrimitive.content.toULong(16).toLong()),
        )
        "string" -> typed(String.serializer(), value.getValue("value").jsonPrimitive.content)
        "bytes" -> typed(
            ByteArraySerializer(),
            unspacedHex(value.getValue("value_hex").jsonPrimitive.content),
        )
        "option" -> buildOption(value)
        "array" -> buildArray(value)
        "map" -> buildMap(value)
        "union" -> buildUnion(value)
        "timestamp" -> typed(
            SefTimestampSerializer,
            SefTimestamp(
                value.getValue("seconds").jsonPrimitive.content.toLong(),
                value.getValue("nanoseconds").jsonPrimitive.int,
            ),
        )
        "duration" -> typed(
            SefDurationSerializer,
            Duration.ofNanos(value.getValue("nanoseconds").jsonPrimitive.content.toLong()),
        )
        "uuid" -> typed(
            SefUUIDSerializer,
            uuidFromHex(value.getValue("value_hex").jsonPrimitive.content),
        )
        "any" -> null
        else -> error("unknown vector type ${value.getValue("type")}")
    }
}

private fun buildVectorSerializer(element: JsonElement): KSerializer<Any?>? {
    val value = element.jsonObject
    return when (value.getValue("type").jsonPrimitive.content) {
        "bool" -> serializer(Boolean.serializer())
        "uint8" -> serializer(UByte.serializer())
        "uint16" -> serializer(UShort.serializer())
        "uint32" -> serializer(UInt.serializer())
        "uint64" -> serializer(ULong.serializer())
        "int8" -> serializer(Byte.serializer())
        "int16" -> serializer(Short.serializer())
        "int32" -> serializer(Int.serializer())
        "int64" -> serializer(Long.serializer())
        "float32" -> serializer(Float.serializer())
        "float64" -> serializer(Double.serializer())
        "string" -> serializer(String.serializer())
        "bytes" -> serializer(ByteArraySerializer())
        "timestamp" -> serializer(SefTimestampSerializer)
        "duration" -> serializer(SefDurationSerializer)
        "uuid" -> serializer(SefUUIDSerializer)
        "any" -> serializer(SefRawSerializer)
        "option" -> {
            val inner = buildVectorSerializer(value.getValue("inner_type")) ?: return null
            if (inner.descriptor.isNullable) return null
            @Suppress("UNCHECKED_CAST")
            serializer((inner as KSerializer<Any>).nullable)
        }
        "array" -> {
            val elementSerializer = buildVectorSerializer(value.getValue("element_type")) ?: return null
            serializer(ListSerializer(elementSerializer))
        }
        "map" -> null
        "union" -> serializer(VectorUnionSerializer(mapOf("value" to serializer(String.serializer()))))
        else -> error("unknown vector descriptor type ${value.getValue("type")}")
    }
}

private fun buildOption(value: JsonObject): TypedVector? {
    val encodedValue = value.getValue("value")
    if (encodedValue is JsonNull) {
        val inner = buildVectorSerializer(value.getValue("inner_type")) ?: return null
        if (inner.descriptor.isNullable) return null
        @Suppress("UNCHECKED_CAST")
        return typed((inner as KSerializer<Any>).nullable, null)
    }

    val inner = buildTypedVector(encodedValue) ?: return null
    if (inner.serializer.descriptor.isNullable) return null
    @Suppress("UNCHECKED_CAST")
    return typed((inner.serializer as KSerializer<Any>).nullable, inner.value)
}

private fun buildArray(value: JsonObject): TypedVector? {
    val elementType = value.getValue("element_type").jsonObject.getValue("type").jsonPrimitive.content
    val elements = value.getValue("elements").jsonArray
    if (elementType == "any") {
        return typed(
            ListSerializer(SefRawSerializer),
            elements.map { SefRaw(encodeVectorNode(it)) },
        )
    }
    if (elementType == "union") {
        val children = elements.map { requireNotNull(buildTypedVector(it.jsonObject.getValue("value"))) }
        val variants = elements.indices.associate { index ->
            elements[index].jsonObject.getValue("variant").jsonPrimitive.content to children[index].serializer
        }
        return typed(
            ListSerializer(VectorUnionSerializer(variants)),
            elements.indices.map { index ->
                VectorUnion(
                    elements[index].jsonObject.getValue("variant").jsonPrimitive.content,
                    children[index].value,
                )
            },
        )
    }

    val elementSerializer = buildVectorSerializer(value.getValue("element_type")) ?: return null
    val values = elements.map { element ->
        val typedElement = buildTypedVector(element) ?: return null
        typedElement.value
    }
    return typed(ListSerializer(elementSerializer), values)
}

private fun buildUnion(value: JsonObject): TypedVector? {
    val child = buildTypedVector(value.getValue("value")) ?: return null
    val variant = value.getValue("variant").jsonPrimitive.content
    return typed(VectorUnionSerializer(mapOf(variant to child.serializer)), VectorUnion(variant, child.value))
}

private fun buildMap(value: JsonObject): TypedVector? {
    val entries = value.getValue("entries").jsonArray.map(JsonElement::jsonObject)
    if (entries.isEmpty()) {
        return typed(MapSerializer(String.serializer(), SefRawSerializer), emptyMap())
    }

    val keys = entries.map { buildMapKey(it.getValue("key")) ?: return null }
    if (keys.map { it.serializer.descriptor.serialName }.distinct().size != 1) return null

    val values = entries.map { buildTypedVector(it.getValue("value")) ?: return null }
    val homogeneousValues = values.map { it.serializer.descriptor.serialName }.distinct().size == 1
    val valueSerializer = if (homogeneousValues) values.first().serializer else SefRawSerializer
    val map = LinkedHashMap<Any?, Any?>()
    for (index in entries.indices) {
        map[keys[index].value] =
            if (homogeneousValues) values[index].value else SefRaw(encodeVectorNode(entries[index].getValue("value")))
    }
    val serializer = MapSerializer(
        keys.first().serializer,
        valueSerializer,
    )
    @Suppress("UNCHECKED_CAST")
    return TypedVector(
        serializer as KSerializer<Any?>,
        map,
    )
}

private fun buildMapKey(element: JsonElement): TypedVector? {
    val value = element.jsonObject
    return if (value.getValue("type").jsonPrimitive.content == "bytes") {
        typed(
            SefByteStringSerializer,
            SefByteString(unspacedHex(value.getValue("value_hex").jsonPrimitive.content)),
        )
    } else {
        buildTypedVector(element)
    }
}

internal fun encodeVectorNode(element: JsonElement): ByteArray {
    val typed = requireNotNull(buildTypedVector(element)) { "vector node is not independently typed" }
    return encodeTyped(typed)
}

internal fun encodeTyped(vector: TypedVector): ByteArray =
    Sef.Default.encodeToByteArray(vector.serializer, vector.value)

internal fun decodeTyped(vector: TypedVector, bytes: ByteArray): Any? =
    Sef.Default.decodeFromByteArray(vector.serializer, bytes)

private fun <T> serializer(serializer: KSerializer<T>): KSerializer<Any?> {
    @Suppress("UNCHECKED_CAST")
    return serializer as KSerializer<Any?>
}

@Suppress("UNCHECKED_CAST")
private fun <T> typed(serializer: KSerializer<T>, value: T): TypedVector =
    TypedVector(serializer as KSerializer<Any?>, value)

private fun unspacedHex(hex: String): ByteArray =
    if (hex.isEmpty()) byteArrayOf() else hex.chunked(2).map { it.toInt(16).toByte() }.toByteArray()

private fun uuidFromHex(hex: String): UUID {
    val bytes = unspacedHex(hex)
    var most = 0L
    var least = 0L
    for (index in 0..<8) most = (most shl 8) or (bytes[index].toLong() and 0xFF)
    for (index in 8..<16) least = (least shl 8) or (bytes[index].toLong() and 0xFF)
    return UUID(most, least)
}

