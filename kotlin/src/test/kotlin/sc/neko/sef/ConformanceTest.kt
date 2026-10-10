package sc.neko.sef

import sc.neko.sef.internal.BinaryInput
import sc.neko.sef.internal.Vlq
import java.util.stream.Stream
import org.junit.jupiter.api.Assertions.assertArrayEquals
import org.junit.jupiter.api.Assertions.assertEquals
import org.junit.jupiter.api.Assertions.assertThrows
import org.junit.jupiter.api.DynamicTest
import org.junit.jupiter.api.Test
import org.junit.jupiter.api.TestFactory

internal class ConformanceTest {
    @Test
    fun revisionIsOne() {
        assertEquals(1, VectorModel.revision)
    }

    @TestFactory
    fun validVectors(): Stream<DynamicTest> =
        VectorModel.valid.stream().map { vector ->
            DynamicTest.dynamicTest(vector.name) {
                Sef.Default.validate(vector.hex)
            }
        }

    @TestFactory
    fun invalidVectors(): Stream<DynamicTest> =
        VectorModel.invalid.stream().map { vector ->
            DynamicTest.dynamicTest(vector.name) {
                assertThrows(SefDecodingException::class.java) {
                    Sef.Default.validate(vector.hex)
                }
            }
        }

    @TestFactory
    fun limitVectors(): Stream<DynamicTest> =
        VectorModel.limits.stream().map { vector ->
            DynamicTest.dynamicTest(vector.name) {
                val limited = Sef(SefConfiguration(maxDepth = vector.maxDepth))
                val unlimited = SefRaw(vector.hex, Sef(SefConfiguration(maxDepth = 64)))
                if (vector.valid) {
                    limited.validate(vector.hex)
                    assertArrayEquals(vector.hex, limited.decodeFromByteArray(SefRawSerializer, vector.hex).toByteArray())
                    assertArrayEquals(vector.hex, limited.encodeToByteArray(SefRawSerializer, unlimited))
                } else {
                    assertThrows(SefDecodingException::class.java) { limited.validate(vector.hex) }
                    assertThrows(SefDecodingException::class.java) {
                        limited.decodeFromByteArray(SefRawSerializer, vector.hex)
                    }
                    assertThrows(SefDecodingException::class.java) {
                        limited.encodeToByteArray(SefRawSerializer, unlimited)
                    }
                }
            }
        }

    @TestFactory
    fun validVlqVectors(): Stream<DynamicTest> =
        VectorModel.vlqValid.stream().map { vector ->
            DynamicTest.dynamicTest(vector.value.toString()) {
                assertArrayEquals(vector.hex, Vlq.encode(requireNotNull(vector.value)))
                assertEquals(
                    vector.value,
                    Vlq.decode(BinaryInput(vector.hex, SefConfiguration())),
                )
            }
        }

    @TestFactory
    fun invalidVlqVectors(): Stream<DynamicTest> =
        VectorModel.vlqInvalid.mapIndexed { index, vector ->
            DynamicTest.dynamicTest(vector.description ?: "invalid-$index") {
                assertThrows(SefDecodingException::class.java) {
                    Vlq.decode(BinaryInput(vector.hex, SefConfiguration()))
                }
            }
        }.stream()
}

