package sc.neko.sef

import java.time.Instant
import kotlinx.serialization.Serializable
import org.junit.jupiter.api.Assertions.assertEquals
import org.junit.jupiter.api.Assertions.assertThrows
import org.junit.jupiter.api.Test

internal class EvolutionTest {
    @Test
    fun ignoresUnknownKeysByDefault() {
        assertEquals(
            Evolving(1),
            Sef.Default.decodeFromByteArray(
                Evolving.serializer(),
                VectorModel.hex("41 02 31 01 61 1A 01 00 00 00 31 01 62 31 01 78"),
            ),
        )
    }

    @Test
    fun rejectsUnknownKeysWhenConfigured() {
        assertThrows(SefDecodingException::class.java) {
            Sef(SefConfiguration(rejectUnknownKeys = true)).decodeFromByteArray(
                Evolving.serializer(),
                VectorModel.hex("41 02 31 01 61 1A 01 00 00 00 31 01 62 31 01 78"),
            )
        }
    }

    @Test
    fun missingDefaultValuedFieldIsStillAnError() {
        assertThrows(SefDecodingException::class.java) {
            Sef.Default.decodeFromByteArray(Evolving.serializer(), VectorModel.hex("41 00"))
        }
    }

    @Test
    fun instantRangeIsNarrowerThanSefTimestamp() {
        val encoded = Sef.Default.encodeToByteArray(
            SefTimestampSerializer,
            SefTimestamp(Long.MAX_VALUE, 0),
        )

        assertEquals(
            SefTimestamp(Long.MAX_VALUE, 0),
            Sef.Default.decodeFromByteArray(SefTimestampSerializer, encoded),
        )
        assertThrows(kotlinx.serialization.SerializationException::class.java) {
            Sef.Default.decodeFromByteArray(SefInstantSerializer, encoded)
        }
    }

    @Test
    fun durationOverflowIsRejected() {
        assertThrows(SefEncodingException::class.java) {
            Sef.Default.encodeToByteArray(
                SefDurationSerializer,
                java.time.Duration.ofSeconds(Long.MAX_VALUE),
            )
        }
    }

    @Test
    fun encoderRejectsCyclesAtDepthLimit() {
        val value = MutableNode()
        value.next = value

        assertThrows(SefEncodingException::class.java) {
            Sef(SefConfiguration(maxDepth = 4)).encodeToByteArray(MutableNode.serializer(), value)
        }
    }

    @Serializable
    private data class Evolving(val a: Int = 7)

    @Serializable
    private class MutableNode(var next: MutableNode? = null)
}

