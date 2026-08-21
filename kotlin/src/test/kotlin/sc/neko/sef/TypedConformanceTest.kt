package sc.neko.sef

import java.util.stream.Stream
import org.junit.jupiter.api.Assertions.assertArrayEquals
import org.junit.jupiter.api.Assertions.assertEquals
import org.junit.jupiter.api.Assertions.assertThrows
import org.junit.jupiter.api.DynamicTest
import org.junit.jupiter.api.Test
import org.junit.jupiter.api.TestFactory

internal class TypedConformanceTest {
    private val typedVectors: List<Pair<ValueVector, TypedVector>> by lazy {
        VectorModel.valid.mapNotNull { vector ->
            buildTypedVector(requireNotNull(vector.value))?.let { vector to it }
        }
    }

    @Test
    fun typedCoverageIsAtLeastNinetyPercent() {
        val coverage = typedVectors.size.toDouble() / VectorModel.valid.size
        assertEquals(71, typedVectors.size, "typed skip count changed")
        org.junit.jupiter.api.Assertions.assertTrue(
            coverage >= 0.9,
            "typed coverage ${typedVectors.size}/${VectorModel.valid.size} (${coverage * 100}%)",
        )
    }

    @TestFactory
    fun encodesValidVectors(): Stream<DynamicTest> =
        typedVectors.stream().map { (vector, typed) ->
            DynamicTest.dynamicTest(vector.name) {
                assertArrayEquals(vector.hex, encodeTyped(typed))
            }
        }

    @TestFactory
    fun decodesAndReencodesValidVectors(): Stream<DynamicTest> =
        typedVectors.stream().map { (vector, typed) ->
            DynamicTest.dynamicTest(vector.name) {
                val decoded = decodeTyped(typed, vector.hex)
                assertTypedEquals(typed.value, decoded)
                assertArrayEquals(
                    vector.hex,
                    Sef.Default.encodeToByteArray(typed.serializer, decoded),
                )
            }
        }

    @TestFactory
    fun rawRejectsInvalidVectors(): Stream<DynamicTest> =
        VectorModel.invalid.stream().map { vector ->
            DynamicTest.dynamicTest(vector.name) {
                assertThrows(SefDecodingException::class.java) {
                    SefRaw(vector.hex)
                }
            }
        }

    private fun assertTypedEquals(expected: Any?, actual: Any?) {
        when {
            expected is ByteArray && actual is ByteArray -> assertArrayEquals(expected, actual)
            expected is Float && actual is Float -> assertEquals(expected.toRawBits(), actual.toRawBits())
            expected is Double && actual is Double -> assertEquals(expected.toRawBits(), actual.toRawBits())
            expected is List<*> && actual is List<*> -> {
                assertEquals(expected.size, actual.size)
                expected.zip(actual).forEach { (expectedElement, actualElement) ->
                    assertTypedEquals(expectedElement, actualElement)
                }
            }
            expected is Map<*, *> && actual is Map<*, *> -> {
                assertEquals(expected.keys, actual.keys)
                for (key in expected.keys) assertTypedEquals(expected[key], actual[key])
            }
            else -> assertEquals(expected, actual)
        }
    }
}

