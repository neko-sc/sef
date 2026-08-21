package sc.neko.sef

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.MapSerializer
import kotlinx.serialization.builtins.serializer
import org.junit.jupiter.api.Assertions.assertArrayEquals
import org.junit.jupiter.api.Assertions.assertEquals
import org.junit.jupiter.api.Assertions.assertThrows
import org.junit.jupiter.api.Test

internal class EnumTest {
    @Test
    fun enumRoundTripsAndUsesEntrySerialName() {
        assertEquals(State.READY, roundTrip(State.READY))
        assertArrayEquals(
            Sef.Default.encodeToByteArray(String.serializer(), "ready"),
            Sef.Default.encodeToByteArray(State.serializer(), State.READY),
        )
    }

    @Test
    fun unknownEntryNameFailsWithNameInReason() {
        val exception = assertThrows(SefDecodingException::class.java) {
            Sef.Default.decodeFromByteArray(State.serializer(), VectorModel.hex("31 07 75 6E 6B 6E 6F 77 6E"))
        }
        assertEquals(true, exception.reason.contains("unknown"))
    }

    @Test
    fun enumMapKeysRoundTripInCanonicalOrder() {
        val serializer = MapSerializer(State.serializer(), Int.serializer())
        val value = linkedMapOf(State.READY to 1, State.DONE to 2)
        val bytes = Sef.Default.encodeToByteArray(serializer, value)

        assertEquals(value, Sef.Default.decodeFromByteArray(serializer, bytes))
        assertArrayEquals(
            VectorModel.hex("41 02 31 04 64 6F 6E 65 1A 02 00 00 00 31 05 72 65 61 64 79 1A 01 00 00 00"),
            bytes,
        )
    }

    @Test
    fun enumWorksInsideClassAndList() {
        val holder = Holder(State.DONE)
        val list = listOf(State.READY, State.DONE)

        assertEquals(holder, roundTrip(holder))
        val serializer = ListSerializer(State.serializer())
        assertEquals(list, Sef.Default.decodeFromByteArray(serializer, Sef.Default.encodeToByteArray(serializer, list)))
    }

    private fun roundTrip(value: State): State =
        Sef.Default.decodeFromByteArray(State.serializer(), Sef.Default.encodeToByteArray(State.serializer(), value))

    private fun roundTrip(value: Holder): Holder =
        Sef.Default.decodeFromByteArray(Holder.serializer(), Sef.Default.encodeToByteArray(Holder.serializer(), value))

    @Serializable
    private enum class State {
        @SerialName("ready")
        READY,
        @SerialName("done")
        DONE,
    }

    @Serializable
    private data class Holder(val state: State)
}

