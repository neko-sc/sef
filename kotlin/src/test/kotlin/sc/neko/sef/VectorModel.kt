package sc.neko.sef

import java.nio.file.Files
import java.nio.file.Path
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive

internal object VectorModel {
    private val root: JsonObject by lazy {
        Json.parseToJsonElement(
            Files.readString(Path.of(requireNotNull(System.getProperty("sef.vectors")))),
        ).jsonObject
    }

    val revision: Int
        get() = root.getValue("revision").jsonPrimitive.content.toInt()

    val valid: List<ValueVector>
        get() = root.getValue("valid").jsonArray.map(::valueVector)

    val invalid: List<ValueVector>
        get() = root.getValue("invalid").jsonArray.map(::valueVector)

    val limits: List<LimitVector>
        get() = root.getValue("limits").jsonArray.map(::limitVector)

    val vlqValid: List<VlqVector>
        get() = root.getValue("vlq").jsonObject.getValue("valid").jsonArray.map(::vlqVector)

    val vlqInvalid: List<VlqVector>
        get() = root.getValue("vlq").jsonObject.getValue("invalid").jsonArray.map(::vlqVector)

    fun hex(value: String): ByteArray =
        if (value.isEmpty()) {
            byteArrayOf()
        } else {
            value.split(' ').map { it.toInt(16).toByte() }.toByteArray()
        }

    private fun valueVector(element: JsonElement): ValueVector =
        element.jsonObject.let {
            ValueVector(
                name = it.getValue("name").jsonPrimitive.content,
                hex = hex(it.getValue("hex").jsonPrimitive.content),
                value = it["value"],
            )
        }

    private fun limitVector(element: JsonElement): LimitVector =
        element.jsonObject.let {
            LimitVector(
                name = it.getValue("name").jsonPrimitive.content,
                hex = hex(it.getValue("hex").jsonPrimitive.content),
                maxDepth = it.getValue("maxDepth").jsonPrimitive.content.toInt(),
                valid = it.getValue("valid").jsonPrimitive.content.toBooleanStrict(),
            )
        }

    private fun vlqVector(element: JsonElement): VlqVector =
        element.jsonObject.let {
            VlqVector(
                value = it["value"]?.jsonPrimitive?.content?.toLong(),
                hex = hex(it.getValue("hex").jsonPrimitive.content),
                description = it["description"]?.jsonPrimitive?.content,
            )
        }
}

internal data class ValueVector(
    val name: String,
    val hex: ByteArray,
    val value: JsonElement?,
)

internal data class LimitVector(
    val name: String,
    val hex: ByteArray,
    val maxDepth: Int,
    val valid: Boolean,
)

internal data class VlqVector(
    val value: Long?,
    val hex: ByteArray,
    val description: String?,
)

