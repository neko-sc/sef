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

