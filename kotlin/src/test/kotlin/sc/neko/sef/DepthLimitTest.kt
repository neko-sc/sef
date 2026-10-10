@file:OptIn(
    kotlinx.serialization.ExperimentalSerializationApi::class,
    kotlinx.serialization.InternalSerializationApi::class,
    kotlinx.serialization.SealedSerializationApi::class,
)

package sc.neko.sef

import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.MapSerializer
import kotlinx.serialization.builtins.nullable
import kotlinx.serialization.builtins.serializer
import kotlinx.serialization.descriptors.PolymorphicKind
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.descriptors.SerialKind
import kotlinx.serialization.descriptors.StructureKind
import kotlinx.serialization.descriptors.buildClassSerialDescriptor
import kotlinx.serialization.descriptors.buildSerialDescriptor
import kotlinx.serialization.encoding.CompositeDecoder
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import org.junit.jupiter.api.Assertions.assertArrayEquals
import org.junit.jupiter.api.Assertions.assertEquals
import org.junit.jupiter.api.Assertions.assertThrows
import org.junit.jupiter.api.Assertions.assertTrue
import org.junit.jupiter.api.DynamicTest
import org.junit.jupiter.api.Test
import org.junit.jupiter.api.TestFactory

internal class DepthLimitTest {
    @Serializable
    private data class Leaf(val values: List<Int>, val name: String?)

    @Serializable
    private data class Tree(val children: List<Tree>, val leaf: Leaf?, val extra: SefRaw)

    @Serializable
    private data class DeepField(val field: List<List<List<List<Int>>>>)

    @Serializable
    private sealed interface Shape

    @Serializable
    @SerialName("box")
    private data class Box(val inner: Shape?, val sizes: List<Int>?) : Shape

    @Serializable
    @SerialName("dot")
    private data object Dot : Shape

    private class Case<T>(val name: String, val serializer: KSerializer<T>, val value: T)

    private val raw = SefRaw(VectorModel.hex("41 01 31 01 61 03 41 01 00"))

    private val cases: List<Case<*>> = listOf(
        Case("nullable in maps", MapSerializer(String.serializer(), MapSerializer(String.serializer(), Int.serializer().nullable)), mapOf("a" to mapOf("b" to null))),
        Case("nullable list", ListSerializer(Int.serializer()).nullable, listOf(1)),
        Case("list of nullable classes", ListSerializer(Leaf.serializer().nullable), listOf(null, Leaf(listOf(1), "x"))),
        Case("deep field head", DeepField.serializer(), DeepField(emptyList())),
        Case("map value head under an array head", ListSerializer(MapSerializer(String.serializer(), ListSerializer(ListSerializer(ListSerializer(ListSerializer(Int.serializer())))))), listOf(mapOf("a" to emptyList()))),
        Case("tree", Tree.serializer(), Tree(listOf(Tree(emptyList(), Leaf(emptyList(), null), raw)), null, raw)),
        Case("union chain", Shape.serializer(), Box(Box(Dot, listOf(1)), null)),
    )

    @TestFactory
    fun encodeAndDecodeAgreeAtEveryLimit() =
        cases.map { case ->
            DynamicTest.dynamicTest(case.name) { checkSymmetry(case) }
        }

    private fun <T> checkSymmetry(case: Case<T>) {
        val full = Sef(SefConfiguration(maxDepth = 64)).encodeToByteArray(case.serializer, case.value)
        for (maxDepth in 1..10) {
            val sef = Sef(SefConfiguration(maxDepth = maxDepth))
            val encoded = runCatching { sef.encodeToByteArray(case.serializer, case.value) }
            val validated = runCatching { sef.validate(full) }
            val decoded = runCatching { sef.decodeFromByteArray(case.serializer, full) }
            assertEquals(validated.isSuccess, encoded.isSuccess, "maxDepth $maxDepth encode: ${encoded.exceptionOrNull()}")
            assertEquals(validated.isSuccess, decoded.isSuccess, "maxDepth $maxDepth decode: ${decoded.exceptionOrNull()}")
            encoded.getOrNull()?.let { assertArrayEquals(full, it) }
        }
    }

    @Test
    fun nullCountsOneLevel() {
        val serializer = MapSerializer(String.serializer(), Int.serializer().nullable)
        val bytes = VectorModel.hex("41 01 31 01 61 03 1A 00")
        assertThrows(SefEncodingException::class.java) {
            Sef(SefConfiguration(maxDepth = 1)).encodeToByteArray(serializer, mapOf("a" to null))
        }
        assertArrayEquals(bytes, Sef(SefConfiguration(maxDepth = 2)).encodeToByteArray(serializer, mapOf("a" to null)))
        assertThrows(SefDecodingException::class.java) {
            Sef(SefConfiguration(maxDepth = 1)).decodeFromByteArray(serializer, bytes)
        }
        assertThrows(SefDecodingException::class.java) { Sef(SefConfiguration(maxDepth = 1)).validate(bytes) }
    }

    @Test
    fun rawCountsFromItsEmbeddedDepth() {
        val inner = SefRaw(VectorModel.hex("41 01 31 01 61 41 00"))
        val serializer = MapSerializer(String.serializer(), SefRawSerializer)
        assertThrows(SefDecodingException::class.java) {
            Sef(SefConfiguration(maxDepth = 2)).encodeToByteArray(serializer, mapOf("a" to inner))
        }
        Sef(SefConfiguration(maxDepth = 3)).encodeToByteArray(serializer, mapOf("a" to inner))
    }

    /** A list descriptor whose element descriptor is itself, so its value head never ends. */
    private object SelfNestedSerializer : KSerializer<Unit> {
        override val descriptor: SerialDescriptor = object : SerialDescriptor {
            override val serialName: String = "example.SelfNested"
            override val kind: SerialKind = StructureKind.LIST
            override val elementsCount: Int = 1
            override fun getElementName(index: Int): String = index.toString()
            override fun getElementIndex(name: String): Int = name.toInt()
            override fun getElementAnnotations(index: Int): List<Annotation> = emptyList()
            override fun getElementDescriptor(index: Int): SerialDescriptor = this
            override fun isElementOptional(index: Int): Boolean = false
        }

        override fun serialize(encoder: Encoder, value: Unit) = error("plan building must fail first")

        override fun deserialize(decoder: Decoder) = error("plan building must fail first")
    }

    @Test
    fun selfNestedDescriptorIsRejected() {
        val exception = assertThrows(SefEncodingException::class.java) {
            Sef(SefConfiguration(maxDepth = 1000)).encodeToByteArray(SelfNestedSerializer, Unit)
        }
        assertTrue("contains itself" in exception.message.orEmpty(), exception.message)
        assertThrows(SefEncodingException::class.java) {
            Sef(SefConfiguration(maxDepth = 1000)).decodeFromByteArray(SelfNestedSerializer, VectorModel.hex("40 40 10 00"))
        }
    }

    @Serializable
    private class Link(var next: Link? = null)

    @Serializable
    private class Fanout(val items: MutableList<Fanout> = mutableListOf())

    @Test
    fun cyclesAreRejectedAtEveryLimit() {
        val link = Link().also { it.next = it }
        val fanout = Fanout().also { it.items.add(it) }
        for (maxDepth in listOf(4, 64, 1_000_000)) {
            val sef = Sef(SefConfiguration(maxDepth = maxDepth))
            assertThrows(SefEncodingException::class.java) { sef.encodeToByteArray(Link.serializer(), link) }
            assertThrows(SefEncodingException::class.java) { sef.encodeToByteArray(Fanout.serializer(), fanout) }
        }
        val chain = (1..100).fold(Link()) { next, _ -> Link(next) }
        Sef(SefConfiguration(maxDepth = 1000)).encodeToByteArray(Link.serializer(), chain)
        val shapes = (1..100).fold<Int, Shape>(Dot) { inner, _ -> Box(inner, null) }
        Sef(SefConfiguration(maxDepth = 1000)).encodeToByteArray(Shape.serializer(), shapes)
    }

    private class Record(val id: Int)

    /** Encodes a record as its id alone, so a record can carry its own projection as a field. */
    private object ProjectionSerializer : KSerializer<Record> {
        override val descriptor: SerialDescriptor = PrimitiveSerialDescriptor("example.Projection", PrimitiveKind.INT)

        override fun serialize(encoder: Encoder, value: Record) = encoder.encodeInt(value.id)

        override fun deserialize(decoder: Decoder): Record = Record(decoder.decodeInt())
    }

    private object RecordSerializer : KSerializer<Record> {
        override val descriptor: SerialDescriptor = buildClassSerialDescriptor("example.Record") {
            element("projection", ProjectionSerializer.descriptor)
        }

        override fun serialize(encoder: Encoder, value: Record) {
            val output = encoder.beginStructure(descriptor)
            output.encodeSerializableElement(descriptor, 0, ProjectionSerializer, value)
            output.endStructure(descriptor)
        }

        override fun deserialize(decoder: Decoder): Record = error("encode only")
    }

    @Test
    fun sameValueThroughAnotherSerializerIsNotACycle() {
        @Suppress("UNCHECKED_CAST")
        val serializer = (1..33).fold(RecordSerializer as KSerializer<Any?>) { element, _ -> ListSerializer(element) as KSerializer<Any?> }
        val value = (1..33).fold<Int, Any?>(Record(7)) { element, _ -> listOf(element) }
        val sef = Sef(SefConfiguration(maxDepth = 64))
        sef.validate(sef.encodeToByteArray(serializer, value))
    }

    private class Chain(var next: Chain? = null)

    /** A sealed serializer whose "next" variant is this union again, so union frames nest with no class between them. */
    private object ChainSerializer : KSerializer<Chain> {
        private val variantNames: SerialDescriptor = buildClassSerialDescriptor("example.Chain.Variants") {
            element("next", Int.serializer().descriptor)
            element("end", Int.serializer().descriptor)
        }

        private val variants: SerialDescriptor = object : SerialDescriptor by variantNames {
            override fun getElementDescriptor(index: Int): SerialDescriptor =
                if (index == 0) ChainSerializer.descriptor else Int.serializer().descriptor
        }

        override val descriptor: SerialDescriptor = buildSerialDescriptor("example.Chain", PolymorphicKind.SEALED) {
            element("type", String.serializer().descriptor)
            element("value", variants)
        }

        override fun serialize(encoder: Encoder, value: Chain) {
            val output = encoder.beginStructure(descriptor)
            when (val next = value.next) {
                null -> {
                    output.encodeStringElement(descriptor, 0, "end")
                    output.encodeSerializableElement(descriptor, 1, Int.serializer(), 0)
                }
                else -> {
                    output.encodeStringElement(descriptor, 0, "next")
                    output.encodeSerializableElement(descriptor, 1, ChainSerializer, next)
                }
            }
            output.endStructure(descriptor)
        }

        override fun deserialize(decoder: Decoder): Chain = error("encode only")
    }

    @Test
    fun unionCyclesAreRejectedAtEveryLimit() {
        val chain = Chain().also { it.next = it }
        for (maxDepth in listOf(4, 64, 1_000_000)) {
            assertThrows(SefEncodingException::class.java) {
                Sef(SefConfiguration(maxDepth = maxDepth)).encodeToByteArray(ChainSerializer, chain)
            }
        }
        Sef(SefConfiguration(maxDepth = 1000)).encodeToByteArray(ChainSerializer, (1..100).fold(Chain()) { next, _ -> Chain(next) })
    }

    @Suppress("UNCHECKED_CAST")
    private val deepList = (1..10_000).fold(Int.serializer() as KSerializer<Any?>) { element, _ ->
        ListSerializer(element) as KSerializer<Any?>
    }

    @Test
    fun deepFiniteHeadIsRejectedWithoutOverflowingTheStack() {
        val encoded = assertThrows(SefEncodingException::class.java) { Sef.Default.encodeToByteArray(deepList, emptyList<Any?>()) }
        assertEquals("sef: descriptor nesting exceeds depth limit 32", encoded.message)
        val wire = ByteArray(10_000) { 0x40 } + VectorModel.hex("1A 00")
        val decoded = assertThrows(SefDecodingException::class.java) { Sef.Default.decodeFromByteArray(deepList, wire) }
        assertEquals("descriptor nesting exceeds depth limit 32", decoded.reason)
    }

    @Suppress("UNCHECKED_CAST")
    private val deepListOfMaps = (1..10_000).fold(Int.serializer() as KSerializer<Any?>) { inner, _ ->
        ListSerializer(MapSerializer(String.serializer(), inner)) as KSerializer<Any?>
    }

    @Test
    fun deepTypeThroughMapsBuildsOnlyTheHeadsItUses() {
        val bytes = VectorModel.hex("40 41 00")
        assertArrayEquals(bytes, Sef.Default.encodeToByteArray(deepListOfMaps, emptyList<Any?>()))
        assertEquals(emptyList<Any?>(), Sef.Default.decodeFromByteArray(deepListOfMaps, bytes))
    }

    @Serializable
    private class Letter(val value: Char)

    @Test
    fun failedMapValuePlanFailsAgainWhenRetried() {
        val sef = Sef()
        val serializer = MapSerializer(String.serializer(), Letter.serializer())
        repeat(2) {
            assertThrows(SefEncodingException::class.java) { sef.encodeToByteArray(serializer, mapOf("a" to Letter('x'))) }
        }
    }

    /** A class of [size] fields, each with its own Map<String, Int> descriptor, so each builds its own map value plan. */
    private class WideSerializer(size: Int) : KSerializer<List<Map<String, Int>>> {
        private val fields = List(size) { MapSerializer(String.serializer(), Int.serializer()) }

        override val descriptor: SerialDescriptor = buildClassSerialDescriptor("example.Wide") {
            fields.forEachIndexed { index, field -> element("f$index", field.descriptor) }
        }

        override fun serialize(encoder: Encoder, value: List<Map<String, Int>>) {
            val output = encoder.beginStructure(descriptor)
            value.forEachIndexed { index, map -> output.encodeSerializableElement(descriptor, index, fields[index], map) }
            output.endStructure(descriptor)
        }

        override fun deserialize(decoder: Decoder): List<Map<String, Int>> = error("encode only")
    }

    @Test
    fun mapValuePlansBuildInLinearMemory() {
        val size = 4_000
        val threads = java.lang.management.ManagementFactory.getThreadMXBean() as com.sun.management.ThreadMXBean
        val before = threads.currentThreadAllocatedBytes
        Sef().encodeToByteArray(WideSerializer(size), List(size) { mapOf("a" to 1) })
        val allocated = threads.currentThreadAllocatedBytes - before
        assertTrue(allocated < 64L * 1024 * 1024, "first encoding of $size map fields allocated $allocated bytes")
    }

    private data class Nested(val children: Map<String, Nested>)

    /** A map serializer whose value descriptor is itself; each value starts a new head, so the type is finite. */
    private object NestedSerializer : KSerializer<Nested> {
        private val children by lazy { MapSerializer(String.serializer(), NestedSerializer) }

        override val descriptor: SerialDescriptor = object : SerialDescriptor by MapSerializer(String.serializer(), Int.serializer()).descriptor {
            override val serialName: String = "example.Nested"
            override fun getElementDescriptor(index: Int): SerialDescriptor = if (index == 1) this else String.serializer().descriptor
        }

        override fun serialize(encoder: Encoder, value: Nested) = encoder.encodeSerializableValue(children, value.children)

        override fun deserialize(decoder: Decoder): Nested = Nested(decoder.decodeSerializableValue(children))
    }

    @Test
    fun mapRecursingThroughItsValueRoundTrips() {
        for ((value, hex) in listOf(
            Nested(emptyMap()) to "41 00",
            Nested(mapOf("a" to Nested(mapOf("b" to Nested(emptyMap()))), "c" to Nested(emptyMap()))) to
                "41 02 31 01 61 41 01 31 01 62 41 00 31 01 63 41 00",
        )) {
            val bytes = VectorModel.hex(hex)
            Sef.Default.validate(bytes)
            assertArrayEquals(bytes, Sef.Default.encodeToByteArray(NestedSerializer, value))
            assertEquals(value, Sef.Default.decodeFromByteArray(NestedSerializer, bytes))
        }
    }

    private class Branch(val children: List<Branch>)

    /** A list serializer whose element class refers back to this list descriptor. */
    private object BranchListSerializer : KSerializer<List<Branch>> {
        override val descriptor: SerialDescriptor = object : SerialDescriptor by ListSerializer(Int.serializer()).descriptor {
            override val serialName: String = "example.BranchList"
            override fun getElementDescriptor(index: Int): SerialDescriptor = BranchSerializer.descriptor
        }

        override fun serialize(encoder: Encoder, value: List<Branch>) {
            val output = encoder.beginCollection(descriptor, value.size)
            value.forEachIndexed { index, branch -> output.encodeSerializableElement(descriptor, index, BranchSerializer, branch) }
            output.endStructure(descriptor)
        }

        override fun deserialize(decoder: Decoder): List<Branch> {
            val input = decoder.beginStructure(descriptor)
            val result = mutableListOf<Branch>()
            while (true) {
                val index = input.decodeElementIndex(descriptor)
                if (index == CompositeDecoder.DECODE_DONE) break
                result.add(input.decodeSerializableElement(descriptor, index, BranchSerializer))
            }
            input.endStructure(descriptor)
            return result
        }
    }

    private object BranchSerializer : KSerializer<Branch> {
        override val descriptor: SerialDescriptor by lazy {
            buildClassSerialDescriptor("example.Branch") { element("children", BranchListSerializer.descriptor) }
        }

        override fun serialize(encoder: Encoder, value: Branch) {
            val output = encoder.beginStructure(descriptor)
            output.encodeSerializableElement(descriptor, 0, BranchListSerializer, value.children)
            output.endStructure(descriptor)
        }

        override fun deserialize(decoder: Decoder): Branch {
            val input = decoder.beginStructure(descriptor)
            var children = emptyList<Branch>()
            while (true) {
                val index = input.decodeElementIndex(descriptor)
                if (index == CompositeDecoder.DECODE_DONE) break
                children = input.decodeSerializableElement(descriptor, index, BranchListSerializer)
            }
            input.endStructure(descriptor)
            return Branch(children)
        }
    }

    @Test
    fun collectionRootRecursingThroughClassIsAccepted() {
        assertArrayEquals(VectorModel.hex("40 41 00"), Sef.Default.encodeToByteArray(BranchListSerializer, emptyList()))
        assertEquals(emptyList<Branch>(), Sef.Default.decodeFromByteArray(BranchListSerializer, VectorModel.hex("40 41 00")))
        val tree = listOf(Branch(listOf(Branch(emptyList()))))
        val decoded = Sef.Default.decodeFromByteArray(BranchListSerializer, Sef.Default.encodeToByteArray(BranchListSerializer, tree))
        assertTrue(decoded.single().children.single().children.isEmpty())
    }
}
