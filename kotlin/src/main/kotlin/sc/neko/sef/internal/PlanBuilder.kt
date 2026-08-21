@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package sc.neko.sef.internal

import sc.neko.sef.SefEncodingException
import sc.neko.sef.SefKey
import sc.neko.sef.SefKeyType
import kotlinx.serialization.descriptors.PolymorphicKind
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.descriptors.SerialKind
import kotlinx.serialization.descriptors.StructureKind
import kotlinx.serialization.descriptors.getContextualDescriptor
import kotlinx.serialization.modules.SerializersModule
import java.util.IdentityHashMap

internal class PlanBuilder(
    private val serializersModule: SerializersModule,
    private val maxDepth: Int,
) {
    private val classes = IdentityHashMap<SerialDescriptor, ClassPlan>()
    private val unions = IdentityHashMap<SerialDescriptor, UnionPlan>()

    internal fun build(descriptor: SerialDescriptor): CodecPlan = build(descriptor, false, 0)

    private fun build(
        descriptor: SerialDescriptor,
        ignoreNullable: Boolean,
        descriptorDepth: Int,
    ): CodecPlan {
        if (descriptorDepth > maxDepth) {
            reject("descriptor nesting exceeds depth limit $maxDepth")
        }
        if (descriptor.isNullable && !ignoreNullable) {
            if (descriptor.serialName.removeSuffix("?").endsWith("?")) {
                reject("nested options are not supported")
            }
            val inner = build(descriptor, true, descriptorDepth + 1)
            if (inner is OptionPlan) reject("nested options are not supported")
            if (inner === RawPlan) reject("option(any) is not valid SEF")
            return OptionPlan(inner)
        }

        val serialName = descriptor.serialName.removeSuffix("?")
        recognizedPlan(serialName)?.let { return it }

        if (descriptor.isInline) {
            unsignedPlan(serialName)?.let { return it }
            if (descriptor.elementsCount != 1) {
                reject("inline type $serialName must have exactly one underlying element")
            }
            val underlying = descriptor.getElementDescriptor(0)
            if (underlying.isNullable) {
                reject("inline type $serialName over a nullable value is not supported")
            }
            return build(underlying, false, descriptorDepth + 1)
        }

        return when (val kind = descriptor.kind) {
            PrimitiveKind.BOOLEAN -> ScalarPlan(TypeCode.BOOL)
            PrimitiveKind.BYTE -> ScalarPlan(TypeCode.INT8)
            PrimitiveKind.SHORT -> ScalarPlan(TypeCode.INT16)
            PrimitiveKind.INT -> ScalarPlan(TypeCode.INT32)
            PrimitiveKind.LONG -> ScalarPlan(TypeCode.INT64)
            PrimitiveKind.FLOAT -> ScalarPlan(TypeCode.FLOAT32)
            PrimitiveKind.DOUBLE -> ScalarPlan(TypeCode.FLOAT64)
            PrimitiveKind.STRING -> ScalarPlan(TypeCode.STRING)
            PrimitiveKind.CHAR -> reject("Char is not supported by SEF revision 1")
            StructureKind.LIST -> buildArray(descriptor, descriptorDepth)
            StructureKind.MAP -> buildMap(descriptor, descriptorDepth)
            StructureKind.CLASS, StructureKind.OBJECT -> buildClass(descriptor, descriptorDepth)
            SerialKind.CONTEXTUAL -> {
                val resolved = serializersModule.getContextualDescriptor(descriptor)
                    ?: reject("unresolved contextual serializer ${descriptor.serialName}")
                build(resolved, false, descriptorDepth)
            }
            SerialKind.ENUM -> buildEnum(descriptor)
            PolymorphicKind.SEALED -> buildUnion(descriptor, descriptorDepth)
            PolymorphicKind.OPEN -> reject("open polymorphism is not supported; use a sealed hierarchy")
        }
    }

    private fun recognizedPlan(serialName: String): CodecPlan? =
        when (serialName) {
            "kotlin.ByteArray", "kotlin.UByteArray" -> BytesPlan
            "sc.neko.sef.SefTimestamp" -> TagPlan(TagKind.TIMESTAMP)
            "sc.neko.sef.Instant" -> TagPlan(TagKind.INSTANT)
            "sc.neko.sef.Duration" -> TagPlan(TagKind.DURATION)
            "sc.neko.sef.UUID" -> TagPlan(TagKind.UUID)
            "sc.neko.sef.Raw" -> RawPlan
            "sc.neko.sef.ByteString" -> ByteStringPlan
            else -> unsignedPlan(serialName)
        }

    private fun unsignedPlan(serialName: String): CodecPlan? =
        when (serialName) {
            "kotlin.UByte" -> ScalarPlan(TypeCode.UINT8)
            "kotlin.UShort" -> ScalarPlan(TypeCode.UINT16)
            "kotlin.UInt" -> ScalarPlan(TypeCode.UINT32)
            "kotlin.ULong" -> ScalarPlan(TypeCode.UINT64)
            else -> null
        }

    private fun buildArray(descriptor: SerialDescriptor, descriptorDepth: Int): CodecPlan {
        val element = build(descriptor.getElementDescriptor(0), false, descriptorDepth + 1)
        if (element == ScalarPlan(TypeCode.UINT8)) {
            reject("List<UByte> is invalid SEF; use UByteArray or ByteArray")
        }
        return ArrayPlan(element)
    }

    private fun buildMap(descriptor: SerialDescriptor, descriptorDepth: Int): CodecPlan {
        val key = build(descriptor.getElementDescriptor(0), false, descriptorDepth)
        if (!key.allowedAsMapKey) {
            reject("${descriptor.getElementDescriptor(0).serialName} is not a valid SEF map key")
        }
        return MapPlan(
            key,
            build(descriptor.getElementDescriptor(1), false, descriptorDepth),
        )
    }

    private fun buildEnum(descriptor: SerialDescriptor): CodecPlan {
        val entryNames = List(descriptor.elementsCount, descriptor::getElementName)
        val entryBytes = entryNames.map(::encodeUtf8)
        val encodedEntries = entryBytes.map {
            byteArrayOf(TypeCode.STRING.toByte()) + Vlq.encode(it.size.toLong()) + it
        }
        if (entryNames.toSet().size != entryNames.size) {
            reject("duplicate encoded enum entry name")
        }
        return EnumPlan(
            entryNames,
            entryBytes,
            encodedEntries,
            entryNames.withIndex().associate { it.value to it.index },
        )
    }

    private fun buildUnion(descriptor: SerialDescriptor, descriptorDepth: Int): CodecPlan {
        unions[descriptor]?.let { return it }
        if (descriptor.elementsCount != 2 || descriptor.getElementName(0) != "type") {
            reject("sealed serializer ${descriptor.serialName} has an invalid descriptor shape")
        }
        val nameDescriptor = descriptor.getElementDescriptor(0)
        if (nameDescriptor.kind != PrimitiveKind.STRING) {
            reject("sealed serializer ${descriptor.serialName} must use a string variant name")
        }

        val plan = UnionPlan()
        unions[descriptor] = plan
        val variantsDescriptor = descriptor.getElementDescriptor(1)
        val names = List(variantsDescriptor.elementsCount, variantsDescriptor::getElementName)
        if (names.any(String::isEmpty)) reject("union variant name must not be empty")
        if (names.toSet().size != names.size) reject("duplicate union variant serial name")
        val descriptors = List(variantsDescriptor.elementsCount, variantsDescriptor::getElementDescriptor)
        val nameBytes = names.map(::encodeUtf8)
        plan.variantsBySerialName = names.indices.associate { index ->
            names[index] to build(descriptors[index], false, descriptorDepth)
        }
        plan.encodedNamesBySerialName = names.indices.associate { index ->
            names[index] to (Vlq.encode(nameBytes[index].size.toLong()) + nameBytes[index])
        }
        plan.descriptorsBySerialName = names.indices.associate { index -> names[index] to descriptors[index] }
        return plan
    }

    private fun buildClass(descriptor: SerialDescriptor, descriptorDepth: Int): CodecPlan {
        classes[descriptor]?.let { return it }

        val plan = ClassPlan()
        classes[descriptor] = plan
        val fieldsByDeclarationIndex = List(descriptor.elementsCount) { index ->
            val name = descriptor.getElementName(index)
            val annotations = descriptor.getElementAnnotations(index).filterIsInstance<SefKey>()
            if (annotations.size > 1) reject("multiple @SefKey annotations on class field $name")
            ClassFieldPlan(
                name,
                annotations.singleOrNull()?.let { encodeIntegerKey(name, it) } ?: encodeStringKey(name),
                build(descriptor.getElementDescriptor(index), false, descriptorDepth),
                index,
            )
        }
        val fields = fieldsByDeclarationIndex.sortedWith { first, second ->
            compareUnsigned(first.encodedKey, second.encodedKey)
        }
        for (index in 1..<fields.size) {
            if (fields[index - 1].encodedKey.contentEquals(fields[index].encodedKey)) {
                reject("duplicate encoded class key ${fields[index].name}")
            }
        }
        plan.fields = fields
        plan.fieldsByDeclarationIndex = fieldsByDeclarationIndex
        plan.fieldsByEncodedKey = fields.associateBy { ByteArrayKey(it.encodedKey) }
        return plan
    }

    private fun encodeStringKey(name: String): ByteArray {
        val bytes = encodeUtf8(name)
        return byteArrayOf(TypeCode.STRING.toByte()) + Vlq.encode(bytes.size.toLong()) + bytes
    }

    private fun encodeIntegerKey(name: String, key: SefKey): ByteArray {
        val output = BinaryOutput(9)
        try {
            when (key.type) {
                SefKeyType.UINT8 -> {
                    output.writeByte(TypeCode.UINT8)
                    output.writeByte(key.value.toUByte().toInt())
                }
                SefKeyType.UINT16 -> {
                    output.writeByte(TypeCode.UINT16)
                    output.writeShortLe(key.value.toUShort().toShort())
                }
                SefKeyType.UINT32 -> {
                    output.writeByte(TypeCode.UINT32)
                    output.writeIntLe(key.value.toUInt().toInt())
                }
                SefKeyType.UINT64 -> {
                    output.writeByte(TypeCode.UINT64)
                    output.writeLongLe(key.value.toULong().toLong())
                }
                SefKeyType.INT8 -> {
                    output.writeByte(TypeCode.INT8)
                    output.writeByte(key.value.toByte().toInt())
                }
                SefKeyType.INT16 -> {
                    output.writeByte(TypeCode.INT16)
                    output.writeShortLe(key.value.toShort())
                }
                SefKeyType.INT32 -> {
                    output.writeByte(TypeCode.INT32)
                    output.writeIntLe(key.value.toInt())
                }
                SefKeyType.INT64 -> {
                    output.writeByte(TypeCode.INT64)
                    output.writeLongLe(key.value.toLong())
                }
            }
        } catch (exception: NumberFormatException) {
            throw SefEncodingException(
                "invalid @SefKey ${key.type} value ${key.value} on class field $name",
                exception,
            )
        }
        return output.toByteArray()
    }

    private fun reject(message: String): Nothing = throw SefEncodingException(message)
}

