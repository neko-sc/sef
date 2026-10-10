@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package sc.neko.sef.internal

import sc.neko.sef.SefByteString
import sc.neko.sef.SefConfiguration
import sc.neko.sef.SefDecoder
import sc.neko.sef.SefDecodingException
import sc.neko.sef.SefRaw
import sc.neko.sef.SefTimestamp
import java.time.Duration
import java.util.UUID
import kotlinx.serialization.DeserializationStrategy
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.AbstractDecoder
import kotlinx.serialization.encoding.CompositeDecoder
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.modules.SerializersModule

internal class DecodingState(
    val configuration: SefConfiguration,
    val serializersModule: SerializersModule,
)

internal class ValueDecoder(
    private val input: BinaryInput,
    plan: CodecPlan,
    fullValue: Boolean,
    private val state: DecodingState,
) : AbstractDecoder(), SefDecoder {
    override val serializersModule: SerializersModule
        get() = state.serializersModule

    private var plan: CodecPlan = plan
    private var fullValue: Boolean = fullValue

    // Levels the next composite enters: its own, plus one for an enclosing
    // option. An option adds one level, Some or None (RFC 10.2.1), but its
    // payload has no completion callback, so a composite payload enters the
    // option's level together with its own and leaves both in endStructure.
    private var levels: Int = 1

    internal fun reset(plan: CodecPlan, fullValue: Boolean) {
        this.plan = plan
        this.fullValue = fullValue
        levels = 1
    }

    override fun decodeNotNullMark(): Boolean {
        val option = plan as? OptionPlan ?: reject("nullable value requires an option plan")
        matchHeader(option)
        input.enter()
        input.leave()
        return when (val presence = input.readByte()) {
            0 -> false
            1 -> {
                plan = option.inner
                fullValue = false
                levels = 2
                true
            }
            else -> reject("invalid option presence byte 0x${presence.toString(16).uppercase()}")
        }
    }

    override fun decodeNull(): Nothing? = null

    override fun decodeBoolean(): Boolean {
        expectScalar(TypeCode.BOOL)
        return when (val value = input.readByte()) {
            0 -> false
            1 -> true
            else -> reject("invalid bool payload 0x${value.toString(16).uppercase()}")
        }
    }

    override fun decodeByte(): Byte {
        expectScalar(TypeCode.INT8, TypeCode.UINT8)
        return input.readByte().toByte()
    }

    override fun decodeShort(): Short {
        expectScalar(TypeCode.INT16, TypeCode.UINT16)
        return input.readShortLe()
    }

    override fun decodeInt(): Int {
        expectScalar(TypeCode.INT32, TypeCode.UINT32)
        return input.readIntLe()
    }

    override fun decodeLong(): Long {
        expectScalar(TypeCode.INT64, TypeCode.UINT64)
        return input.readLongLe()
    }

    internal fun decodeArrayLong(): Long = input.readLongLe()

    internal fun decodeArrayDouble(): Double = decodeDoublePayload()

    override fun decodeFloat(): Float {
        expectScalar(TypeCode.FLOAT32)
        val bits = input.readIntLe()
        if (bits == Int.MIN_VALUE) reject("negative zero float32 is not canonical")
        if (
            bits and 0x7F80_0000 == 0x7F80_0000 &&
            bits and 0x007F_FFFF != 0 &&
            bits != 0x7FC0_0000
        ) {
            reject("non-canonical float32 NaN")
        }
        return Float.fromBits(bits)
    }

    override fun decodeDouble(): Double {
        expectScalar(TypeCode.FLOAT64)
        return decodeDoublePayload()
    }

    private fun decodeDoublePayload(): Double {
        val bits = input.readLongLe()
        if (bits == Long.MIN_VALUE) reject("negative zero float64 is not canonical")
        if (
            bits and 0x7FF0_0000_0000_0000L == 0x7FF0_0000_0000_0000L &&
            bits and 0x000F_FFFF_FFFF_FFFFL != 0L &&
            bits != 0x7FF8_0000_0000_0000L
        ) {
            reject("non-canonical float64 NaN")
        }
        return Double.fromBits(bits)
    }

    override fun decodeChar(): Char = reject("Char is not supported by SEF revision 1")

    override fun decodeString(): String {
        expectScalar(TypeCode.STRING)
        val offset = input.offset
        val length = readLength(input, state.configuration.maxByteLength, "byte length")
        input.requireRemaining(length, "string")
        val value = decodeUtf8(input.bytes, input.offset, length, offset)
        input.skip(length)
        return value
    }

    override fun decodeEnum(enumDescriptor: SerialDescriptor): Int {
        val enum = plan as? EnumPlan ?: reject("current plan is not an enum")
        matchHeader(enum)
        val offset = input.offset
        val length = readLength(input, state.configuration.maxByteLength, "byte length")
        input.requireRemaining(length, "string")
        val name = decodeUtf8(input.bytes, input.offset, length, offset)
        input.skip(length)
        return enum.indexByName[name] ?: reject("unknown enum entry $name")
    }

    override fun decodeInline(descriptor: SerialDescriptor): Decoder = this

    override fun decodeElementIndex(descriptor: SerialDescriptor): Int =
        reject("${descriptor.serialName} is not being decoded as a composite value")

    override fun beginStructure(descriptor: SerialDescriptor): CompositeDecoder =
        when (val current = plan) {
            is ClassPlan -> {
                matchHeader(current)
                val size = readLength(input, state.configuration.maxElements, "element count")
                input.chargeElements(size)
                if (size > input.remaining / 2) reject("truncated class payload")
                input.enter(levels)
                ClassDecoder(input, current, size, levels, state)
            }
            is UnionPlan -> {
                matchHeader(current)
                input.chargeElements(1)
                input.enter(levels)
                UnionDecoder(input, current, levels, state)
            }
            is ArrayPlan -> {
                matchHeader(current)
                val size = readLength(input, state.configuration.maxElements, "element count")
                input.chargeElements(size)
                if (size > input.remaining) reject("truncated array payload")
                input.enter(levels)
                ArrayDecoder(input, current, size, levels, state)
            }
            is MapPlan -> {
                matchHeader(current)
                val size = readLength(input, state.configuration.maxElements, "element count")
                input.chargeElements(size)
                if (size > input.remaining / 2) reject("truncated map payload")
                input.enter(levels)
                MapDecoder(input, current, size, levels, state)
            }
            BytesPlan -> {
                matchHeader(current)
                val size = readLength(input, state.configuration.maxByteLength, "byte length")
                input.requireRemaining(size, "bytes")
                BytesDecoder(input, size, state)
            }
            else -> reject("${descriptor.serialName} is not a composite SEF value")
        }

    override fun decodeTimestamp(): SefTimestamp {
        expectTag(TagKind.TIMESTAMP, TagKind.INSTANT)
        val seconds = input.readLongLe()
        val nanoseconds = input.readIntLe().toLong() and 0xFFFF_FFFFL
        if (nanoseconds > 999_999_999L) reject("timestamp nanoseconds $nanoseconds out of range")
        return SefTimestamp(seconds, nanoseconds.toInt())
    }

    override fun decodeDuration(): Duration {
        expectTag(TagKind.DURATION)
        return Duration.ofNanos(input.readLongLe())
    }

    override fun decodeUUID(): UUID {
        expectTag(TagKind.UUID)
        return UUID(readLongBe(), readLongBe())
    }

    override fun decodeRaw(): SefRaw {
        if (plan !== RawPlan) reject("current plan is not SefRaw")
        val start = input.offset
        skipValue(input)
        return SefRaw.decoded(input.copyRange(start, input.offset))
    }

    override fun decodeByteString(): SefByteString {
        if (plan !== ByteStringPlan) reject("current plan is not SefByteString")
        matchHeader(ByteStringPlan)
        return SefByteString(
            input.readBytes(
                readLength(input, state.configuration.maxByteLength, "byte length"),
            ),
        )
    }

    private fun expectScalar(expected: Int) {
        val scalar = plan as? ScalarPlan ?: reject("current plan is not a scalar")
        if (scalar.typeCode != expected) reject("unexpected scalar type ${scalar.typeCode}")
        matchHeader(scalar)
    }

    private fun expectScalar(first: Int, second: Int) {
        val scalar = plan as? ScalarPlan ?: reject("current plan is not a scalar")
        if (scalar.typeCode != first && scalar.typeCode != second) {
            reject("unexpected scalar type ${scalar.typeCode}")
        }
        matchHeader(scalar)
    }

    private fun expectTag(first: TagKind, second: TagKind? = null) {
        val tag = plan as? TagPlan ?: reject("current plan is not a tag")
        if (tag.kind != first && tag.kind != second) reject("unexpected SEF tag ${tag.kind}")
        matchHeader(tag)
    }

    private fun matchHeader(expected: CodecPlan) {
        if (!fullValue) return
        input.checkDescriptorDepth(expected.descriptorDepth)
        val descriptor = requireNotNull(expected.descriptorBytes)
        if (!input.matchesRange(descriptor)) {
            reject("type descriptor mismatch")
        }
        fullValue = false
    }

    private fun readLongBe(): Long {
        var value = 0L
        repeat(8) {
            value = (value shl 8) or input.readByte().toLong()
        }
        return value
    }

    private fun reject(message: String): Nothing = throw SefDecodingException(input.offset, message)
}

private abstract class DelegatingCompositeDecoder(
    protected val input: BinaryInput,
    protected val state: DecodingState,
) : AbstractDecoder(), SefDecoder {
    override val serializersModule: SerializersModule
        get() = state.serializersModule

    protected abstract fun decoderFor(index: Int): ValueDecoder
    protected abstract fun nextPrimitiveDecoder(): ValueDecoder

    private var activeDecoder: ValueDecoder? = null

    private fun takeDecoder(): ValueDecoder =
        activeDecoder?.also { activeDecoder = null } ?: nextPrimitiveDecoder()

    override fun decodeBoolean(): Boolean = takeDecoder().decodeBoolean()
    override fun decodeByte(): Byte = takeDecoder().decodeByte()
    override fun decodeShort(): Short = takeDecoder().decodeShort()
    override fun decodeInt(): Int = takeDecoder().decodeInt()
    override fun decodeLong(): Long = takeDecoder().decodeLong()
    override fun decodeFloat(): Float = takeDecoder().decodeFloat()
    override fun decodeDouble(): Double = takeDecoder().decodeDouble()
    override fun decodeChar(): Char = takeDecoder().decodeChar()
    override fun decodeString(): String = takeDecoder().decodeString()
    override fun decodeNotNullMark(): Boolean {
        val decoder = nextPrimitiveDecoder()
        return decoder.decodeNotNullMark().also { notNull ->
            if (notNull) activeDecoder = decoder
        }
    }
    override fun decodeNull(): Nothing? = null
    override fun decodeEnum(enumDescriptor: SerialDescriptor): Int =
        takeDecoder().decodeEnum(enumDescriptor)
    override fun decodeInline(descriptor: SerialDescriptor): Decoder = takeDecoder().decodeInline(descriptor)
    override fun beginStructure(descriptor: SerialDescriptor): CompositeDecoder =
        takeDecoder().beginStructure(descriptor)
    override fun decodeTimestamp(): SefTimestamp = takeDecoder().decodeTimestamp()
    override fun decodeDuration(): Duration = takeDecoder().decodeDuration()
    override fun decodeUUID(): UUID = takeDecoder().decodeUUID()
    override fun decodeRaw(): SefRaw = takeDecoder().decodeRaw()
    override fun decodeByteString(): SefByteString = takeDecoder().decodeByteString()

    override fun <T> decodeSerializableElement(
        descriptor: SerialDescriptor,
        index: Int,
        deserializer: DeserializationStrategy<T>,
        previousValue: T?,
    ): T = deserializer.deserialize(decoderFor(index))

    override fun decodeInlineElement(descriptor: SerialDescriptor, index: Int): Decoder =
        decoderFor(index)
}

private class UnionDecoder(
    private val input: BinaryInput,
    private val plan: UnionPlan,
    private val levels: Int,
    private val state: DecodingState,
) : AbstractDecoder(), CompositeDecoder, SefDecoder {
    override val serializersModule: SerializersModule
        get() = state.serializersModule

    private var nextIndex = 0
    private var variantName: String? = null
    private var valueConsumed = false

    override fun decodeSequentially(): Boolean = false

    override fun decodeElementIndex(descriptor: SerialDescriptor): Int =
        when (nextIndex) {
            0, 1 -> nextIndex++
            else -> CompositeDecoder.DECODE_DONE
        }

    override fun decodeString(): String {
        if (variantName != null) reject("invalid union variant name callback")
        val offset = input.offset
        val name = readUnionName(input)
        if (name !in plan.variantsBySerialName) {
            throw SefDecodingException(offset, "unknown union variant $name")
        }
        variantName = name
        return name
    }

    override fun decodeTimestamp(): SefTimestamp = reject("invalid union callback")
    override fun decodeDuration(): Duration = reject("invalid union callback")
    override fun decodeUUID(): UUID = reject("invalid union callback")
    override fun decodeRaw(): SefRaw = reject("invalid union callback")
    override fun decodeByteString(): SefByteString = reject("invalid union callback")

    override fun <T> decodeSerializableElement(
        descriptor: SerialDescriptor,
        index: Int,
        deserializer: DeserializationStrategy<T>,
        previousValue: T?,
    ): T {
        if (index != 1 || valueConsumed) reject("invalid union value callback")
        val name = variantName ?: reject("variant name must precede value")
        val expectedDescriptor = plan.descriptorsBySerialName.getValue(name)
        if (
            deserializer.descriptor !== expectedDescriptor &&
            deserializer.descriptor.serialName != expectedDescriptor.serialName
        ) {
            reject("deserializer for ${deserializer.descriptor.serialName} does not match union variant $name")
        }
        val value = deserializer.deserialize(
            ValueDecoder(input, plan.variantsBySerialName.getValue(name), true, state),
        )
        valueConsumed = true
        return value
    }

    override fun endStructure(descriptor: SerialDescriptor) {
        if (variantName == null) reject("union variant name was not decoded")
        if (!valueConsumed) reject("union variant value was not decoded")
        input.leave(levels)
    }

    private fun reject(message: String): Nothing = throw SefDecodingException(input.offset, message)
}

private class ArrayDecoder(
    input: BinaryInput,
    private val plan: ArrayPlan,
    private val size: Int,
    private val levels: Int,
    state: DecodingState,
) : DelegatingCompositeDecoder(input, state) {
    private var index = 0
    private val pending = ValueDecoder(input, plan, false, state)

    override fun decodeSequentially(): Boolean = true
    override fun decodeCollectionSize(descriptor: SerialDescriptor): Int = size
    override fun decodeElementIndex(descriptor: SerialDescriptor): Int =
        if (index < size) index else CompositeDecoder.DECODE_DONE

    override fun decodeLong(): Long {
        if (index++ >= size) reject("too many array elements")
        return pending.decodeArrayLong()
    }

    override fun decodeDouble(): Double {
        if (index++ >= size) reject("too many array elements")
        return pending.decodeArrayDouble()
    }

    override fun decoderFor(index: Int): ValueDecoder {
        if (index != this.index || index >= size) reject("array elements decoded out of order")
        this.index++
        pending.reset(plan.element, plan.element === RawPlan)
        return pending
    }

    override fun nextPrimitiveDecoder(): ValueDecoder = decoderFor(index)
    override fun endStructure(descriptor: SerialDescriptor) {
        if (index != size) reject("array expected $size elements but decoded $index")
        input.leave(levels)
    }

    private fun reject(message: String): Nothing = throw SefDecodingException(input.offset, message)
}

private class BytesDecoder(
    input: BinaryInput,
    private val size: Int,
    state: DecodingState,
) : DelegatingCompositeDecoder(input, state) {
    private var index = 0

    override fun decodeSequentially(): Boolean = true
    override fun decodeCollectionSize(descriptor: SerialDescriptor): Int = size
    override fun decodeElementIndex(descriptor: SerialDescriptor): Int =
        if (index < size) index else CompositeDecoder.DECODE_DONE

    override fun decoderFor(index: Int): ValueDecoder = reject("byte array elements decode directly")
    override fun nextPrimitiveDecoder(): ValueDecoder = reject("byte array elements decode directly")

    override fun decodeByte(): Byte {
        if (index++ >= size) reject("too many byte array elements")
        return input.readByte().toByte()
    }

    override fun decodeInlineElement(descriptor: SerialDescriptor, index: Int): Decoder = this
    override fun decodeInline(descriptor: SerialDescriptor): Decoder = this

    override fun endStructure(descriptor: SerialDescriptor) {
        if (index != size) reject("byte array expected $size elements but decoded $index")
    }

    private fun reject(message: String): Nothing = throw SefDecodingException(input.offset, message)
}

private class MapDecoder(
    input: BinaryInput,
    private val plan: MapPlan,
    private val size: Int,
    private val levels: Int,
    state: DecodingState,
) : DelegatingCompositeDecoder(input, state) {
    private var index = 0
    private var keyStart = -1
    private var previousKeyStart = -1
    private var previousKeyEnd = -1
    private val pending = ValueDecoder(input, plan.key, true, state)

    override fun decodeSequentially(): Boolean = true
    override fun decodeCollectionSize(descriptor: SerialDescriptor): Int = size
    override fun decodeElementIndex(descriptor: SerialDescriptor): Int =
        if (index < size * 2) index else CompositeDecoder.DECODE_DONE

    override fun decoderFor(index: Int): ValueDecoder {
        if (index != this.index || index >= size * 2) reject("map elements decoded out of order")
        if (index % 2 == 0) keyStart = input.offset
        this.index++
        pending.reset(if (index % 2 == 0) plan.key else plan.value, true)
        return pending
    }

    override fun <T> decodeSerializableElement(
        descriptor: SerialDescriptor,
        index: Int,
        deserializer: DeserializationStrategy<T>,
        previousValue: T?,
    ): T {
        val result = deserializer.deserialize(decoderFor(index))
        if (index % 2 == 0) validateKey()
        return result
    }

    override fun decodeInlineElement(descriptor: SerialDescriptor, index: Int): Decoder {
        val decoder = decoderFor(index)
        return if (index % 2 == 0) {
            KeyAwareInlineDecoder(decoder, ::validateKey)
        } else {
            decoder
        }
    }

    override fun nextPrimitiveDecoder(): ValueDecoder = decoderFor(index)
    override fun endStructure(descriptor: SerialDescriptor) {
        if (index != size * 2) reject("map expected $size entries but decoded ${index / 2}")
        input.leave(levels)
    }

    private fun validateKey() {
        if (previousKeyStart >= 0) {
            when (input.compareRange(previousKeyStart, previousKeyEnd, keyStart, input.offset)) {
                0 -> reject("duplicate map key")
                in 1..Int.MAX_VALUE -> reject("map keys out of canonical order")
            }
        }
        previousKeyStart = keyStart
        previousKeyEnd = input.offset
    }

    private fun reject(message: String): Nothing = throw SefDecodingException(input.offset, message)
}

private class KeyAwareInlineDecoder(
    private val delegate: ValueDecoder,
    private val after: () -> Unit,
) : Decoder by delegate {
    private var completed = false

    private fun complete() {
        if (!completed) {
            completed = true
            after()
        }
    }

    override fun decodeByte(): Byte = delegate.decodeByte().also { complete() }
    override fun decodeShort(): Short = delegate.decodeShort().also { complete() }
    override fun decodeInt(): Int = delegate.decodeInt().also { complete() }
    override fun decodeLong(): Long = delegate.decodeLong().also { complete() }
}

private class ClassDecoder(
    input: BinaryInput,
    private val plan: ClassPlan,
    private val size: Int,
    private val levels: Int,
    state: DecodingState,
) : DelegatingCompositeDecoder(input, state) {
    private var entries = 0
    private var pendingIndex = -1
    private var expectedFieldIndex = 0
    private var previousKeyStart = -1
    private var previousKeyEnd = -1
    private var canonicalFields = true
    private val seen = BooleanArray(plan.fields.size)
    private val pending = ValueDecoder(input, plan, false, state)

    override fun decodeElementIndex(descriptor: SerialDescriptor): Int {
        while (entries < size) {
            val keyStart = input.offset
            if (
                canonicalFields &&
                expectedFieldIndex < plan.fields.size &&
                input.matchesRange(plan.fields[expectedFieldIndex].encodedKey)
            ) {
                val field = plan.fields[expectedFieldIndex++]
                entries++
                seen[field.declarationIndex] = true
                previousKeyStart = keyStart
                previousKeyEnd = input.offset
                pendingIndex = field.declarationIndex
                return pendingIndex
            }

            canonicalFields = false
            val keyType = input.peekByte()
            if (!TypeCode.isValidMapKey(keyType)) reject("type 0x${keyType.toString(16)} is not a valid map key")
            skipValue(input)
            if (previousKeyStart >= 0) {
                when (input.compareRange(previousKeyStart, previousKeyEnd, keyStart, input.offset)) {
                    0 -> reject("duplicate map key")
                    in 1..Int.MAX_VALUE -> reject("map keys out of canonical order")
                }
            }
            previousKeyStart = keyStart
            previousKeyEnd = input.offset
            entries++

            val field = plan.fields.firstOrNull {
                input.compareRange(keyStart, input.offset, it.encodedKey) == 0
            }
            if (field == null) {
                if (state.configuration.rejectUnknownKeys) reject("unknown class key")
                skipValue(input)
                continue
            }
            if (seen[field.declarationIndex]) reject("duplicate class field ${field.name}")
            seen[field.declarationIndex] = true
            pendingIndex = field.declarationIndex
            return pendingIndex
        }
        if (seen.any { !it }) {
            val missing = plan.fields.filter { !seen[it.declarationIndex] }
            reject("missing class fields: ${missing.joinToString { it.name }}")
        }
        return CompositeDecoder.DECODE_DONE
    }

    override fun decoderFor(index: Int): ValueDecoder {
        if (index != pendingIndex) reject("unexpected class field index $index")
        pendingIndex = -1
        pending.reset(plan.fieldsByDeclarationIndex[index].plan, true)
        return pending
    }

    override fun nextPrimitiveDecoder(): ValueDecoder = decoderFor(pendingIndex)
    override fun endStructure(descriptor: SerialDescriptor) {
        if (entries != size || pendingIndex != -1) reject("class decode ended before all fields")
        input.leave(levels)
    }

    private fun reject(message: String): Nothing = throw SefDecodingException(input.offset, message)
}

