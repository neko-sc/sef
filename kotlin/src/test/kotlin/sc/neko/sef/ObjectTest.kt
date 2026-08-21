package sc.neko.sef

import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import org.junit.jupiter.api.Assertions.assertArrayEquals
import org.junit.jupiter.api.Assertions.assertEquals
import org.junit.jupiter.api.Test

internal class ObjectTest {
    @Test
    fun objectRoundTripsAsEmptyMap() {
        val bytes = Sef.Default.encodeToByteArray(Marker.serializer(), Marker)

        assertArrayEquals(VectorModel.hex("41 00"), bytes)
        assertEquals(Marker, Sef.Default.decodeFromByteArray(Marker.serializer(), bytes))
    }

    @Test
    fun objectWorksInsideClassAndList() {
        val holder = Holder(Marker)
        val list = listOf(Marker, Marker)

        assertEquals(
            holder,
            Sef.Default.decodeFromByteArray(
                Holder.serializer(),
                Sef.Default.encodeToByteArray(Holder.serializer(), holder),
            ),
        )
        val serializer = ListSerializer(Marker.serializer())
        assertEquals(
            list,
            Sef.Default.decodeFromByteArray(serializer, Sef.Default.encodeToByteArray(serializer, list)),
        )
    }

    @Serializable
    private data object Marker

    @Serializable
    private data class Holder(val marker: Marker)
}

