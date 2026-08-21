package sc.neko.sef

import kotlinx.serialization.PolymorphicSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.nullable
import org.junit.jupiter.api.Assertions.assertArrayEquals
import org.junit.jupiter.api.Assertions.assertEquals
import org.junit.jupiter.api.Assertions.assertTrue
import org.junit.jupiter.api.Assertions.assertThrows
import org.junit.jupiter.api.Test

internal class UnionTest {
    @Test
    fun structuralUnionValuesValidate() {
        val valid = listOf(
            "42 01 61 10 07",
            "42 01 78 42 01 79 01 01",
            "03 42 00",
            "03 42 01 01 61 10 07",
            "40 42 02 01 61 10 07 01 62 31 01 78",
        )

        for (hex in valid) {
            val bytes = VectorModel.hex(hex)
            Sef.Default.validate(bytes)
            assertArrayEquals(bytes, SefRaw(bytes).toByteArray())
        }
    }

    @Test
    fun malformedStructuralUnionsAreRejected() {
        val invalid = listOf(
            "42",
            "42 02 61",
            "42 00 10 07",
            "42 01 FF 10 07",
            "42 81 00 61 10 07",
            "42 01 61",
            "42 01 61 04",
            "41 01 42 01 61 10 07 01 01",
            "42 01 61 10 07 00",
        )

        for (hex in invalid) {
            val bytes = VectorModel.hex(hex)
            assertThrows(SefDecodingException::class.java) { Sef.Default.validate(bytes) }
            assertThrows(SefDecodingException::class.java) { SefRaw(bytes) }
        }
    }

    @Test
    fun sealedValueHasExactWireEncodingAndRoundTrips() {
        val value: Media = Media.Text("hi")
        val expected = VectorModel.hex(
            "42 04 74 65 78 74 41 01 31 07 63 6F 6E 74 65 6E 74 31 02 68 69",
        )

        assertArrayEquals(expected, Sef.Default.encodeToByteArray(Media.serializer(), value))
        assertEquals(value, Sef.Default.decodeFromByteArray(Media.serializer(), expected))
    }

    @Test
    fun defaultSerialNamesAndObjectVariantsWork() {
        val unnamed: DefaultName = DefaultName.Value(7)
        val marker: Media = Media.Marker

        assertEquals(
            unnamed,
            Sef.Default.decodeFromByteArray(
                DefaultName.serializer(),
                Sef.Default.encodeToByteArray(DefaultName.serializer(), unnamed),
            ),
        )
        val markerBytes = Sef.Default.encodeToByteArray(Media.serializer(), marker)
        assertTrue(markerBytes.takeLast(2).toByteArray().contentEquals(VectorModel.hex("41 00")))
        assertEquals(marker, Sef.Default.decodeFromByteArray(Media.serializer(), markerBytes))
    }

    @Test
    fun recursiveSealedHierarchyRoundTrips() {
        val value: Node = Node.Group(
            listOf(Node.Text("hi"), Node.Group(listOf(Node.Text("yo")))),
        )
        val expected = VectorModel.hex(
            "42 05 67 72 6F 75 70 41 01 31 08 63 68 69 6C 64 72 65 6E 40 42 02 " +
                "04 74 65 78 74 41 01 31 07 63 6F 6E 74 65 6E 74 31 02 68 69 " +
                "05 67 72 6F 75 70 41 01 31 08 63 68 69 6C 64 72 65 6E 40 42 01 " +
                "04 74 65 78 74 41 01 31 07 63 6F 6E 74 65 6E 74 31 02 79 6F",
        )

        assertArrayEquals(expected, Sef.Default.encodeToByteArray(Node.serializer(), value))
        assertEquals(value, Sef.Default.decodeFromByteArray(Node.serializer(), expected))
    }

    @Test
    fun nullableAndListUnionValuesCompose() {
        val nullableSerializer = Node.serializer().nullable
        val listSerializer = ListSerializer(Node.serializer())
        val list = listOf<Node>(Node.Text("a"), Node.Group(emptyList()))

        assertEquals(
            null,
            Sef.Default.decodeFromByteArray(
                nullableSerializer,
                Sef.Default.encodeToByteArray(nullableSerializer, null),
            ),
        )
        assertEquals(
            list,
            Sef.Default.decodeFromByteArray(
                listSerializer,
                Sef.Default.encodeToByteArray(listSerializer, list),
            ),
        )
    }

    @Test
    fun typedDecodeRejectsUnknownVariantAndWrongChildDescriptor() {
        assertThrows(SefDecodingException::class.java) {
            Sef.Default.decodeFromByteArray(
                Media.serializer(),
                VectorModel.hex("42 07 75 6E 6B 6E 6F 77 6E 41 00"),
            )
        }
        assertThrows(SefDecodingException::class.java) {
            Sef.Default.decodeFromByteArray(
                Media.serializer(),
                VectorModel.hex("42 04 74 65 78 74 10 07"),
            )
        }
    }

    @Test
    fun openPolymorphismRetainsExplicitRejection() {
        val exception = assertThrows(SefEncodingException::class.java) {
            Sef.Default.encodeToByteArray(PolymorphicSerializer(OpenBase::class), OpenValue(1))
        }

        assertTrue(exception.message.orEmpty().contains("open polymorphism is not supported; use a sealed hierarchy"))
    }

    @Test
    fun unionHonorsNameDepthAndCumulativeLimits() {
        val text: Media = Media.Text("hi")
        val bytes = Sef.Default.encodeToByteArray(Media.serializer(), text)
        val byteLimited = Sef(SefConfiguration(maxByteLength = 3))
        assertThrows(SefEncodingException::class.java) {
            byteLimited.encodeToByteArray(Media.serializer(), text)
        }
        assertThrows(SefDecodingException::class.java) {
            byteLimited.decodeFromByteArray(Media.serializer(), bytes)
        }
        assertThrows(SefDecodingException::class.java) { byteLimited.validate(bytes) }

        val depthLimited = Sef(SefConfiguration(maxDepth = 1))
        assertThrows(SefEncodingException::class.java) {
            depthLimited.encodeToByteArray(Media.serializer(), text)
        }
        assertThrows(SefDecodingException::class.java) {
            depthLimited.decodeFromByteArray(Media.serializer(), bytes)
        }
        assertThrows(SefDecodingException::class.java) { depthLimited.validate(bytes) }

        val elementLimited = Sef(SefConfiguration(maxTotalElements = 3))
        assertThrows(SefEncodingException::class.java) {
            elementLimited.encodeToByteArray(Media.serializer(), text)
        }
        assertThrows(SefDecodingException::class.java) {
            elementLimited.decodeFromByteArray(Media.serializer(), bytes)
        }
        assertThrows(SefDecodingException::class.java) { elementLimited.validate(bytes) }
    }

    @Serializable
    private sealed interface Media {
        @Serializable
        @SerialName("text")
        data class Text(val content: String) : Media

        @Serializable
        @SerialName("image")
        data class Image(val url: String) : Media

        @Serializable
        @SerialName("marker")
        data object Marker : Media
    }

    @Serializable
    private sealed interface DefaultName {
        @Serializable
        data class Value(val number: Int) : DefaultName
    }

    @Serializable
    private sealed interface Node {
        @Serializable
        @SerialName("group")
        data class Group(val children: List<Node>) : Node

        @Serializable
        @SerialName("text")
        data class Text(val content: String) : Node
    }

    private interface OpenBase

    @Serializable
    private data class OpenValue(val number: Int) : OpenBase
}

