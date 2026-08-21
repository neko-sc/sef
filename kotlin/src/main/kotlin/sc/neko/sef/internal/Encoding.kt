@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package sc.neko.sef.internal

import sc.neko.sef.SefByteString
import sc.neko.sef.SefConfiguration
import sc.neko.sef.SefEncoder
import sc.neko.sef.SefEncodingException
import sc.neko.sef.SefRaw
import sc.neko.sef.SefTimestamp
import java.math.BigInteger
import java.time.Duration
import java.util.UUID
import kotlinx.serialization.SerializationStrategy
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.AbstractEncoder
import kotlinx.serialization.encoding.CompositeEncoder
import kotlinx.serialization.encoding.Encoder
import kotlinx.serialization.modules.SerializersModule

internal class EncodingState(
    val configuration: SefConfiguration,
    val serializersModule: SerializersModule,
) {
    private var depth = 0
    private var totalElements = 0L

    fun chargeElements(count: Int) {
        totalElements += count.toLong() + 1
        if (totalElements > configuration.maxTotalElements.toLong()) {
            throw SefEncodingException(
                "total element count $totalElements exceeds limit ${configuration.maxTotalElements}",
            )
        }
    }

    fun enter() {
        depth++
        if (depth > configuration.maxDepth) {
            throw SefEncodingException("nesting exceeds depth limit ${configuration.maxDepth}")
        }
    }

    fun leave() {
        depth--
    }
}

internal class ValueEncoder(
    private val output: BinaryOutput,
    plan: CodecPlan,
    fullValue: Boolean,
    private val state: EncodingState,
) : AbstractEncoder(), SefEncoder {
    override val serializersModule: SerializersModule
        get() = state.serializersModule

    private var plan: CodecPlan = plan
    private var fullValue: Boolean = fullValue

    internal fun reset(plan: CodecPlan, fullValue: Boolean) {
        this.plan = plan
        this.fullValue = fullValue
    }

    override fun encodeNull() {
        val option = plan as? OptionPlan ?: reject("null requires an option plan")
        writeHeader(option)
        output.writeByte(0)
    }

    override fun encodeNotNullMark() {
        val option = plan as? OptionPlan ?: reject("non-null mark requires an option plan")
        writeHeader(option)
        output.writeByte(1)
        plan = option.inner
        fullValue = false
    }

    override fun encodeBoolean(value: Boolean) {
        expectScalar(TypeCode.BOOL)
        output.writeByte(if (value) 1 else 0)
    }

    override fun encodeByte(value: Byte) {
        when (expectScalar(TypeCode.INT8, TypeCode.UINT8)) {
            TypeCode.INT8, TypeCode.UINT8 -> output.writeByte(value.toInt())
        }
    }

    override fun encodeShort(value: Short) {
        when (expectScalar(TypeCode.INT16, TypeCode.UINT16)) {
            TypeCode.INT16, TypeCode.UINT16 -> output.writeShortLe(value)
        }
    }

    override fun encodeInt(value: Int) {
        when (expectScalar(TypeCode.INT32, TypeCode.UINT32)) {
            TypeCode.INT32, TypeCode.UINT32 -> output.writeIntLe(value)
        }
    }

    override fun encodeLong(value: Long) {
        when (expectScalar(TypeCode.INT64, TypeCode.UINT64)) {
            TypeCode.INT64, TypeCode.UINT64 -> output.writeLongLe(value)
        }
    }

    override fun encodeFloat(value: Float) {
        expectScalar(TypeCode.FLOAT32)
        output.writeIntLe(
            when {
                value.isNaN() -> 0x7FC0_0000
                value == 0.0f -> 0
                else -> value.toRawBits()
            },
        )
    }

    override fun encodeDouble(value: Double) {
        expectScalar(TypeCode.FLOAT64)
        output.writeLongLe(
            when {
                value.isNaN() -> 0x7FF8_0000_0000_0000L
                value == 0.0 -> 0L
                else -> value.toRawBits()
            },
        )
    }

    override fun encodeChar(value: Char): Unit = reject("Char is not supported by SEF revision 1")

    override fun encodeString(value: String) {
        expectScalar(TypeCode.STRING)
        writeUtf8(output, value, state.configuration.maxByteLength)
    }

    override fun encodeEnum(enumDescriptor: SerialDescriptor, index: Int) {
        val enum = plan as? EnumPlan ?: reject("current plan is not an enum")
        if (index !in enum.entryNames.indices) reject("invalid enum index $index")
        if (enum.entryBytes[index].size > state.configuration.maxByteLength) {
            reject("byte length ${enum.entryBytes[index].size} exceeds limit ${state.configuration.maxByteLength}")
        }
        writeHeader(enum)
        output.writeVlq(enum.entryBytes[index].size)
        output.writeBytes(enum.entryBytes[index])
    }

    override fun encodeInline(descriptor: SerialDescriptor): Encoder = this

    override fun beginStructure(descriptor: SerialDescriptor): CompositeEncoder =
        when (val current = plan) {
            is ClassPlan -> {
                if (current.fields.size > state.configuration.maxElements) {
                    reject("element count ${current.fields.size} exceeds limit ${state.configuration.maxElements}")
                }
                writeHeader(current)
                state.chargeElements(current.fields.size)
                state.enter()
                ClassEncoder(output, current, state)
            }
            is UnionPlan -> {
                writeHeader(current)
                state.chargeElements(1)
                state.enter()
                UnionEncoder(output, current, state)
            }
            is ArrayPlan -> reject("array serializers must call beginCollection")
            is MapPlan -> reject("map serializers must call beginCollection")
            BytesPlan -> reject("byte arrays must call beginCollection")
            else -> reject("${descriptor.serialName} is not a composite SEF value")
        }

    override fun beginCollection(descriptor: SerialDescriptor, collectionSize: Int): CompositeEncoder {
        if (collectionSize < 0) reject("collection size must be non-negative")
        return when (val current = plan) {
            is ArrayPlan -> {
                if (collectionSize > state.configuration.maxElements) {
                    reject("element count $collectionSize exceeds limit ${state.configuration.maxElements}")
                }
                writeHeader(current)
                state.chargeElements(collectionSize)
                writeLength(collectionSize)
                state.enter()
                ArrayEncoder(output, current, collectionSize, state)
            }
            is MapPlan -> {
                if (collectionSize > state.configuration.maxElements) {
                    reject("element count $collectionSize exceeds limit ${state.configuration.maxElements}")
                }
                writeHeader(current)
                state.chargeElements(collectionSize)
                state.enter()
                MapEncoder(output, current, collectionSize, state)
            }
            BytesPlan -> {
                if (collectionSize > state.configuration.maxByteLength) {
                    reject("byte length $collectionSize exceeds limit ${state.configuration.maxByteLength}")
                }
                writeHeader(current)
                writeLength(collectionSize)
                BytesEncoder(output, collectionSize, state)
            }
            else -> reject("${descriptor.serialName} is not a SEF collection")
        }
    }

    override fun encodeTimestamp(value: SefTimestamp) {
        expectTag(TagKind.TIMESTAMP, TagKind.INSTANT)
        output.writeLongLe(value.seconds)
        output.writeIntLe(value.nanoseconds)
    }

    override fun encodeDuration(value: Duration) {
        expectTag(TagKind.DURATION)
        val nanoseconds = try {
            BigInteger.valueOf(value.seconds)
                .multiply(BigInteger.valueOf(1_000_000_000L))
                .add(BigInteger.valueOf(value.nano.toLong()))
                .longValueExact()
        } catch (exception: ArithmeticException) {
            throw SefEncodingException(
                "duration does not fit in signed 64-bit nanoseconds",
                exception,
            )
        }
        output.writeLongLe(nanoseconds)
    }

    override fun encodeUUID(value: UUID) {
        expectTag(TagKind.UUID)
        writeLongBe(value.mostSignificantBits)
        writeLongBe(value.leastSignificantBits)
    }

    override fun encodeRaw(value: SefRaw) {
        if (plan !== RawPlan) reject("current plan is not SefRaw")
        val bytes = value.toByteArray()
        val input = BinaryInput(bytes, state.configuration)
        skipValue(input)
        output.writeBytes(bytes)
    }

    override fun encodeByteString(value: SefByteString) {
        if (plan !== ByteStringPlan) reject("current plan is not SefByteString")
        writeHeader(ByteStringPlan)
        val bytes = value.toByteArray()
        if (bytes.size > state.configuration.maxByteLength) {
            reject("byte length ${bytes.size} exceeds limit ${state.configuration.maxByteLength}")
        }
        writeLength(bytes.size)
        output.writeBytes(bytes)
    }

    private fun expectScalar(expected: Int): Int {
        val scalar = plan as? ScalarPlan ?: reject("current plan is not a scalar")
        if (scalar.typeCode != expected) {
            reject("expected type $expected but plan is ${scalar.typeCode}")
        }
        writeHeader(scalar)
        return scalar.typeCode
    }

    private fun expectScalar(first: Int, second: Int): Int {
        val scalar = plan as? ScalarPlan ?: reject("current plan is not a scalar")
        if (scalar.typeCode != first && scalar.typeCode != second) {
            reject("expected type $first or $second but plan is ${scalar.typeCode}")
        }
        writeHeader(scalar)
        return scalar.typeCode
    }

    private fun expectTag(first: TagKind, second: TagKind? = null) {
        val tag = plan as? TagPlan ?: reject("current plan is not a tag")
        if (tag.kind != first && tag.kind != second) reject("unexpected SEF tag ${tag.kind}")
        writeHeader(tag)
    }

    private fun writeHeader(plan: CodecPlan) {
        if (!fullValue) return
        output.writeBytes(requireNotNull(plan.descriptorBytes))
        fullValue = false
    }

    private fun writeLength(length: Int) {
        output.writeVlq(length)
    }

    private fun writeLongBe(value: Long) {
        for (shift in 56 downTo 0 step 8) {
            output.writeByte((value ushr shift).toInt())
        }
    }

    private fun reject(message: String): Nothing = throw SefEncodingException(message)
}

private abstract class DelegatingCompositeEncoder(
    protected val state: EncodingState,
) : AbstractEncoder(), SefEncoder {
    override val serializersModule: SerializersModule
        get() = state.serializersModule

    protected abstract val current: ValueEncoder

    override fun encodeBoolean(value: Boolean): Unit = current.encodeBoolean(value)
    override fun encodeByte(value: Byte): Unit = current.encodeByte(value)
    override fun encodeShort(value: Short): Unit = current.encodeShort(value)
    override fun encodeInt(value: Int): Unit = current.encodeInt(value)
    override fun encodeLong(value: Long): Unit = current.encodeLong(value)
    override fun encodeFloat(value: Float): Unit = current.encodeFloat(value)
    override fun encodeDouble(value: Double): Unit = current.encodeDouble(value)
    override fun encodeChar(value: Char): Unit = current.encodeChar(value)
    override fun encodeString(value: String): Unit = current.encodeString(value)
    override fun encodeNull(): Unit = current.encodeNull()
    override fun encodeNotNullMark(): Unit = current.encodeNotNullMark()
    override fun encodeEnum(enumDescriptor: SerialDescriptor, index: Int): Unit =
        current.encodeEnum(enumDescriptor, index)
    override fun encodeInline(descriptor: SerialDescriptor): Encoder = current.encodeInline(descriptor)
    override fun beginStructure(descriptor: SerialDescriptor): CompositeEncoder =
        current.beginStructure(descriptor)
    override fun beginCollection(descriptor: SerialDescriptor, collectionSize: Int): CompositeEncoder =
        current.beginCollection(descriptor, collectionSize)
    override fun encodeTimestamp(value: SefTimestamp): Unit = current.encodeTimestamp(value)
    override fun encodeDuration(value: Duration): Unit = current.encodeDuration(value)
    override fun encodeUUID(value: UUID): Unit = current.encodeUUID(value)
    override fun encodeRaw(value: SefRaw): Unit = current.encodeRaw(value)
    override fun encodeByteString(value: SefByteString): Unit = current.encodeByteString(value)

    override fun <T> encodeSerializableElement(
        descriptor: SerialDescriptor,
        index: Int,
        serializer: SerializationStrategy<T>,
        value: T,
    ) {
        encodeElement(descriptor, index)
        serializer.serialize(current, value)
    }

    override fun <T : Any> encodeNullableSerializableElement(
        descriptor: SerialDescriptor,
        index: Int,
        serializer: SerializationStrategy<T>,
        value: T?,
    ) {
        encodeElement(descriptor, index)
        current.encodeNullableSerializableValue(serializer, value)
    }

    override fun shouldEncodeElementDefault(descriptor: SerialDescriptor, index: Int): Boolean = true
}

private class UnionEncoder(
    private val output: BinaryOutput,
    private val plan: UnionPlan,
    state: EncodingState,
) : AbstractEncoder(), CompositeEncoder, SefEncoder {
    override val serializersModule: SerializersModule
        get() = state.serializersModule

    private val state = state
    private var variantName: String? = null
    private var valueWritten = false

    override fun encodeElement(descriptor: SerialDescriptor, index: Int): Boolean {
        if (index != 0 || variantName != null || valueWritten) reject("union variant name must be encoded first")
        return true
    }

    override fun encodeString(value: String) {
        val encodedName = plan.encodedNamesBySerialName[value]
            ?: reject("unknown union variant $value")
        if (encodeUtf8(value).size > state.configuration.maxByteLength) {
            reject("union variant name exceeds byte length limit ${state.configuration.maxByteLength}")
        }
        output.writeBytes(encodedName)
        variantName = value
    }

    override fun encodeTimestamp(value: SefTimestamp): Unit = reject("invalid union callback")
    override fun encodeDuration(value: Duration): Unit = reject("invalid union callback")
    override fun encodeUUID(value: UUID): Unit = reject("invalid union callback")
    override fun encodeRaw(value: SefRaw): Unit = reject("invalid union callback")
    override fun encodeByteString(value: SefByteString): Unit = reject("invalid union callback")

    override fun <T> encodeSerializableElement(
        descriptor: SerialDescriptor,
        index: Int,
        serializer: SerializationStrategy<T>,
        value: T,
    ) {
        if (index != 1 || valueWritten) reject("invalid union value callback")
        val name = variantName ?: reject("variant name must precede value")
        val expectedDescriptor = plan.descriptorsBySerialName.getValue(name)
        if (
            serializer.descriptor !== expectedDescriptor &&
            serializer.descriptor.serialName != expectedDescriptor.serialName
        ) {
            reject("serializer for ${serializer.descriptor.serialName} does not match union variant $name")
        }
        serializer.serialize(ValueEncoder(output, plan.variantsBySerialName.getValue(name), true, state), value)
        valueWritten = true
    }

    override fun endStructure(descriptor: SerialDescriptor) {
        if (variantName == null) reject("union variant name was not encoded")
        if (!valueWritten) reject("union variant value was not encoded")
        state.leave()
    }

    private fun reject(message: String): Nothing = throw SefEncodingException(message)
}

private class ClassEncoder(
    private val output: BinaryOutput,
    private val plan: ClassPlan,
    state: EncodingState,
) : DelegatingCompositeEncoder(state) {
    private val fieldOutput = BinaryOutput()
    private val fieldStarts = IntArray(plan.fields.size) { -1 }
    private val fieldEnds = IntArray(plan.fields.size)
    private var pendingIndex = -1
    private lateinit var pending: ValueEncoder
    override val current: ValueEncoder
        get() = pending

    override fun encodeElement(descriptor: SerialDescriptor, index: Int): Boolean {
        if (pendingIndex >= 0) fieldEnds[pendingIndex] = fieldOutput.size
        val field = plan.fieldsByDeclarationIndex[index]
        if (fieldStarts[index] >= 0) reject("class field ${field.name} encoded twice")
        fieldStarts[index] = fieldOutput.size
        pendingIndex = index
        if (::pending.isInitialized) {
            pending.reset(field.plan, true)
        } else {
            pending = ValueEncoder(fieldOutput, field.plan, true, state)
        }
        return true
    }

    override fun endStructure(descriptor: SerialDescriptor) {
        if (pendingIndex >= 0) fieldEnds[pendingIndex] = fieldOutput.size
        val missing = plan.fields.filter { fieldStarts[it.declarationIndex] < 0 }
        if (missing.isNotEmpty()) reject("missing encoded class fields: ${missing.joinToString { it.name }}")
        output.writeVlq(plan.fields.size)
        for (field in plan.fields) {
            output.writeBytes(field.encodedKey)
            fieldOutput.writeRangeTo(
                output,
                fieldStarts[field.declarationIndex],
                fieldEnds[field.declarationIndex],
            )
        }
        state.leave()
    }

    private fun reject(message: String): Nothing = throw SefEncodingException(message)
}

private class ArrayEncoder(
    private val output: BinaryOutput,
    private val plan: ArrayPlan,
    private val size: Int,
    state: EncodingState,
) : DelegatingCompositeEncoder(state) {
    private lateinit var pending: ValueEncoder
    private var encoded = 0
    override val current: ValueEncoder
        get() = pending

    override fun encodeElement(descriptor: SerialDescriptor, index: Int): Boolean {
        if (index != encoded || index >= size) reject("array elements must be encoded in order")
        if (::pending.isInitialized) {
            pending.reset(plan.element, plan.element === RawPlan)
        } else {
            pending = ValueEncoder(output, plan.element, plan.element === RawPlan, state)
        }
        encoded++
        return true
    }

    override fun <T> encodeSerializableElement(
        descriptor: SerialDescriptor,
        index: Int,
        serializer: SerializationStrategy<T>,
        value: T,
    ) {
        if (
            plan.element is ScalarPlan &&
            plan.element.typeCode == TypeCode.STRING &&
            value is String
        ) {
            if (index != encoded || index >= size) reject("array elements must be encoded in order")
            encoded++
            writeUtf8(output, value, state.configuration.maxByteLength)
            return
        }
        super.encodeSerializableElement(descriptor, index, serializer, value)
    }

    override fun endStructure(descriptor: SerialDescriptor) {
        if (encoded != size) reject("array expected $size elements but encoded $encoded")
        state.leave()
    }

    private fun reject(message: String): Nothing = throw SefEncodingException(message)
}

private class MapEncoder(
    private val output: BinaryOutput,
    private val plan: MapPlan,
    private val size: Int,
    state: EncodingState,
) : DelegatingCompositeEncoder(state) {
    private val elementOutput = BinaryOutput(size.coerceAtMost(1024) * 16)
    private val starts = IntArray(size * 2) { -1 }
    private val ends = IntArray(size * 2)
    private var pendingIndex = -1
    private lateinit var pending: ValueEncoder
    override val current: ValueEncoder
        get() = pending

    override fun encodeElement(descriptor: SerialDescriptor, index: Int): Boolean {
        startElement(index)
        val elementPlan = if (index % 2 == 0) plan.key else plan.value
        if (::pending.isInitialized) {
            pending.reset(elementPlan, true)
        } else {
            pending = ValueEncoder(elementOutput, elementPlan, true, state)
        }
        return true
    }

    override fun <T> encodeSerializableElement(
        descriptor: SerialDescriptor,
        index: Int,
        serializer: SerializationStrategy<T>,
        value: T,
    ) {
        if (
            index % 2 == 0 &&
            plan.key is ScalarPlan &&
            plan.key.typeCode == TypeCode.STRING &&
            value is String
        ) {
            startElement(index)
            elementOutput.writeByte(TypeCode.STRING)
            writeUtf8(elementOutput, value, state.configuration.maxByteLength)
            finishElement()
            return
        }
        if (
            index % 2 == 1 &&
            plan.value is ScalarPlan &&
            plan.value.typeCode == TypeCode.UINT32 &&
            value is UInt
        ) {
            startElement(index)
            elementOutput.writeByte(TypeCode.UINT32)
            elementOutput.writeIntLe(value.toInt())
            finishElement()
            return
        }
        super.encodeSerializableElement(descriptor, index, serializer, value)
    }

    override fun endStructure(descriptor: SerialDescriptor) {
        finishElement()
        if (starts.any { it < 0 }) reject("map did not encode all $size entries")
        val entries = Array(size) { it }
        entries.sortWith(::compareKeys)
        for (index in 1..<entries.size) {
            if (compareKeys(entries[index - 1], entries[index]) == 0) {
                reject("duplicate map key")
            }
        }
        output.writeVlq(size)
        for (entry in entries) {
            elementOutput.writeRangeTo(output, starts[entry * 2], ends[entry * 2])
            elementOutput.writeRangeTo(output, starts[entry * 2 + 1], ends[entry * 2 + 1])
        }
        state.leave()
    }

    private fun startElement(index: Int) {
        if (index !in starts.indices || starts[index] >= 0) reject("invalid map element index $index")
        finishElement()
        starts[index] = elementOutput.size
        pendingIndex = index
    }

    private fun finishElement() {
        if (pendingIndex < 0) return
        ends[pendingIndex] = elementOutput.size
        pendingIndex = -1
    }

    private fun compareKeys(first: Int, second: Int): Int =
        elementOutput.compareUnsigned(
            starts[first * 2],
            ends[first * 2],
            starts[second * 2],
            ends[second * 2],
        )

    private fun reject(message: String): Nothing = throw SefEncodingException(message)
}

private class BytesEncoder(
    private val output: BinaryOutput,
    private val size: Int,
    private val state: EncodingState,
) : AbstractEncoder() {
    override val serializersModule: SerializersModule
        get() = state.serializersModule

    private var encoded = 0

    override fun encodeElement(descriptor: SerialDescriptor, index: Int): Boolean {
        if (index != encoded || index >= size) reject("byte array elements must be encoded in order")
        encoded++
        return true
    }

    override fun encodeByte(value: Byte) {
        output.writeByte(value.toInt())
    }

    override fun encodeInline(descriptor: SerialDescriptor): Encoder = this

    override fun endStructure(descriptor: SerialDescriptor) {
        if (encoded != size) reject("byte array expected $size elements but encoded $encoded")
    }

    private fun reject(message: String): Nothing = throw SefEncodingException(message)
}

