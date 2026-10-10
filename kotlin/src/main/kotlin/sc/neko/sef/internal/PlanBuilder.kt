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
import java.util.Collections
import java.util.IdentityHashMap

internal class PlanBuilder(
    private val serializersModule: SerializersModule,
    private val maxDepth: Int,
) {
    // Class, union and map plans are cached before their elements are built,
    // so recursion through them terminates, and a value head ends at them.
    // Other descriptors are expanded inline; one that reaches itself again
    // before a class, union or map would describe an infinite value head.
    private val plans = IdentityHashMap<SerialDescriptor, CodecPlan>()

    // The descriptors of the plans, in the order they were cached, so a failed
    // deferred build removes exactly the plans it cached.
    private val cachedDescriptors = ArrayList<SerialDescriptor>()

    private var expanding = newExpandingSet()

    // Option and array bytes above the position being built in its value head.
    // A head with more than maxDepth of them is rejected wherever it is written
    // or read (RFC 10.2.1), so its expansion stops one byte past the limit.
    private var headDepth = 0

    internal fun build(descriptor: SerialDescriptor): CodecPlan = build(descriptor, false)

    private fun build(
        descriptor: SerialDescriptor,
        ignoreNullable: Boolean,
    ): CodecPlan {
        if (headDepth > maxDepth) return TruncatedHeadPlan
        if (descriptor.isNullable && !ignoreNullable) {
            if (descriptor.serialName.removeSuffix("?").endsWith("?")) {
                reject("nested options are not supported")
            }
            val inner = insideHead { build(descriptor, true) }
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
            return expand(descriptor) { build(underlying, false) }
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
            StructureKind.LIST -> expand(descriptor) { buildArray(descriptor) }
            StructureKind.MAP -> expand(descriptor) { buildMap(descriptor) }
            StructureKind.CLASS, StructureKind.OBJECT -> buildClass(descriptor)
            SerialKind.CONTEXTUAL -> {
                val resolved = serializersModule.getContextualDescriptor(descriptor)
                    ?: reject("unresolved contextual serializer ${descriptor.serialName}")
                expand(descriptor) { build(resolved, false) }
            }
            SerialKind.ENUM -> buildEnum(descriptor)
            PolymorphicKind.SEALED -> buildUnion(descriptor)
            PolymorphicKind.OPEN -> reject("open polymorphism is not supported; use a sealed hierarchy")
        }
    }

    private inline fun expand(descriptor: SerialDescriptor, plan: () -> CodecPlan): CodecPlan {
        if (!expanding.add(descriptor)) {
            reject("descriptor ${descriptor.serialName} contains itself outside a class, map or sealed hierarchy")
        }
        return plan().also { expanding.remove(descriptor) }
    }

    /** Builds the element of an option or array byte, which continues its value head. */
    private inline fun insideHead(element: () -> CodecPlan): CodecPlan {
        headDepth++
        return element().also { headDepth-- }
    }

    /** Builds elements whose own value heads start afresh. */
    private inline fun <T> startingHeads(elements: () -> T): T {
        val outer = headDepth
        headDepth = 0
        return elements().also { headDepth = outer }
    }

    /** Builds the elements of a class or union, whose own value heads start afresh. */
    private inline fun <T> insideHeadBoundary(elements: () -> T): T {
        val outer = expanding
        expanding = newExpandingSet()
        return startingHeads(elements).also { expanding = outer }
    }

    private fun newExpandingSet(): MutableSet<SerialDescriptor> =
        Collections.newSetFromMap(IdentityHashMap<SerialDescriptor, Boolean>())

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

    private fun buildArray(descriptor: SerialDescriptor): CodecPlan {
        val element = insideHead { build(descriptor.getElementDescriptor(0), false) }
        if (element == ScalarPlan(TypeCode.UINT8)) {
            reject("List<UByte> is invalid SEF; use UByteArray or ByteArray")
        }
        return ArrayPlan(element)
    }

    private fun buildMap(descriptor: SerialDescriptor): CodecPlan {
        plans[descriptor]?.let { return it }
        val key = startingHeads { build(descriptor.getElementDescriptor(0), false) }
        if (!key.allowedAsMapKey) {
            reject("${descriptor.getElementDescriptor(0).serialName} is not a valid SEF map key")
        }
        // Built on first use, so a type nesting maps without end builds only
        // the value heads its values reach. The builder is the lock, as its
        // state is shared by every deferred build.
        return MapPlan(key, lazy(this) { buildDeferred(descriptor.getElementDescriptor(1)) })
            .also { cache(descriptor, it) }
    }

    /** Builds a map value plan; a failed build caches nothing, so a retry fails the same way. */
    private fun buildDeferred(descriptor: SerialDescriptor): CodecPlan {
        val cachedBefore = cachedDescriptors.size
        expanding = newExpandingSet()
        headDepth = 0
        return try {
            build(descriptor, false)
        } catch (exception: Throwable) {
            val failed = cachedDescriptors.subList(cachedBefore, cachedDescriptors.size)
            failed.forEach(plans::remove)
            failed.clear()
            throw exception
        }
    }

    private fun cache(descriptor: SerialDescriptor, plan: CodecPlan) {
        plans[descriptor] = plan
        cachedDescriptors.add(descriptor)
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

    private fun buildUnion(descriptor: SerialDescriptor): CodecPlan {
        plans[descriptor]?.let { return it }
        if (descriptor.elementsCount != 2 || descriptor.getElementName(0) != "type") {
            reject("sealed serializer ${descriptor.serialName} has an invalid descriptor shape")
        }
        val nameDescriptor = descriptor.getElementDescriptor(0)
        if (nameDescriptor.kind != PrimitiveKind.STRING) {
            reject("sealed serializer ${descriptor.serialName} must use a string variant name")
        }

        val plan = UnionPlan()
        cache(descriptor, plan)
        val variantsDescriptor = descriptor.getElementDescriptor(1)
        val names = List(variantsDescriptor.elementsCount, variantsDescriptor::getElementName)
        if (names.any(String::isEmpty)) reject("union variant name must not be empty")
        if (names.toSet().size != names.size) reject("duplicate union variant serial name")
        val descriptors = List(variantsDescriptor.elementsCount, variantsDescriptor::getElementDescriptor)
        val nameBytes = names.map(::encodeUtf8)
        plan.variantsBySerialName = insideHeadBoundary {
            names.indices.associate { index -> names[index] to build(descriptors[index], false) }
        }
        plan.encodedNamesBySerialName = names.indices.associate { index ->
            names[index] to (Vlq.encode(nameBytes[index].size.toLong()) + nameBytes[index])
        }
        plan.descriptorsBySerialName = names.indices.associate { index -> names[index] to descriptors[index] }
        return plan
    }

    private fun buildClass(descriptor: SerialDescriptor): CodecPlan {
        plans[descriptor]?.let { return it }

        val plan = ClassPlan()
        cache(descriptor, plan)
        val fieldsByDeclarationIndex = insideHeadBoundary {
            List(descriptor.elementsCount) { index ->
                val name = descriptor.getElementName(index)
                val annotations = descriptor.getElementAnnotations(index).filterIsInstance<SefKey>()
                if (annotations.size > 1) reject("multiple @SefKey annotations on class field $name")
                ClassFieldPlan(
                    name,
                    annotations.singleOrNull()?.let { encodeIntegerKey(name, it) } ?: encodeStringKey(name),
                    build(descriptor.getElementDescriptor(index), false),
                    index,
                )
            }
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

