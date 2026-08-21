@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package sc.neko.sef

import kotlinx.benchmark.Benchmark
import kotlinx.benchmark.Scope
import kotlinx.benchmark.State
import kotlinx.serialization.KSerializer
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.MapSerializer
import kotlinx.serialization.builtins.serializer
import kotlinx.serialization.json.Json

@Serializable
private data class BenchmarkStruct(
    val id: ULong,
    val name: String,
    val email: String?,
    val active: Boolean,
    val balance: Double,
    val tags: List<String>,
    val meta: Map<String, String>,
    val joinedEpochSeconds: Long,
)

@Serializable
private data class BenchmarkFlatStruct(
    val id: ULong,
    val name: String,
    val email: String?,
    val active: Boolean,
    val balance: Double,
    val tags: List<String>,
    val joinedEpochSeconds: Long,
)

@State(Scope.Benchmark)
class CodecBenchmark {
    private val nestedStruct = BenchmarkStruct(
        id = 982451653uL,
        name = "benchmark subject",
        email = "subject@example.com",
        active = true,
        balance = 1234.5625,
        tags = listOf("alpha", "beta", "gamma", "delta"),
        meta = mapOf("region" to "ap-northeast-2", "tier" to "gold", "ref" to "d34db33f"),
        joinedEpochSeconds = 1719100800,
    )
    private val flatStruct = BenchmarkFlatStruct(
        id = nestedStruct.id,
        name = nestedStruct.name,
        email = nestedStruct.email,
        active = nestedStruct.active,
        balance = nestedStruct.balance,
        tags = nestedStruct.tags,
        joinedEpochSeconds = nestedStruct.joinedEpochSeconds,
    )
    private val uintArray = List(4096) { index -> index.toULong() * 2654435761uL }
    private val floatArray = List(4096) { index -> index.toDouble() * 1.618033988749 }
    private val stringArray = List(512) { index ->
        "payload-item-with-some-length-${'a' + index % 26}"
    }
    private val map = buildMap {
        repeat(64) { index ->
            put(
                "key-${'a' + index % 26}${'a' + index / 26 % 26}${'0' + index % 10}",
                index.toUInt() * 7u,
            )
        }
    }

    private val uintArraySerializer = ListSerializer(ULong.serializer())
    private val floatArraySerializer = ListSerializer(Double.serializer())
    private val stringArraySerializer = ListSerializer(String.serializer())
    private val mapSerializer = MapSerializer(String.serializer(), UInt.serializer())

    private val sefNestedStructBytes = sefEncode(BenchmarkStruct.serializer(), nestedStruct)
    private val sefFlatStructBytes = sefEncode(BenchmarkFlatStruct.serializer(), flatStruct)
    private val sefUintArrayBytes = sefEncode(uintArraySerializer, uintArray)
    private val sefFloatArrayBytes = sefEncode(floatArraySerializer, floatArray)
    private val sefStringArrayBytes = sefEncode(stringArraySerializer, stringArray)
    private val sefMapBytes = sefEncode(mapSerializer, map)

    private val jsonNestedStructBytes = jsonEncode(BenchmarkStruct.serializer(), nestedStruct)
    private val jsonFlatStructBytes = jsonEncode(BenchmarkFlatStruct.serializer(), flatStruct)
    private val jsonUintArrayBytes = jsonEncode(uintArraySerializer, uintArray)
    private val jsonFloatArrayBytes = jsonEncode(floatArraySerializer, floatArray)
    private val jsonStringArrayBytes = jsonEncode(stringArraySerializer, stringArray)
    private val jsonMapBytes = jsonEncode(mapSerializer, map)

    @Benchmark
    fun sefEncodeNestedStruct(): ByteArray = sefEncode(BenchmarkStruct.serializer(), nestedStruct)

    @Benchmark
    fun sefDecodeNestedStruct(): Any = sefDecode(BenchmarkStruct.serializer(), sefNestedStructBytes)

    @Benchmark
    fun jsonEncodeNestedStruct(): String = jsonEncode(BenchmarkStruct.serializer(), nestedStruct)

    @Benchmark
    fun jsonDecodeNestedStruct(): Any = jsonDecode(BenchmarkStruct.serializer(), jsonNestedStructBytes)

    @Benchmark
    fun sefEncodeFlatStruct(): ByteArray = sefEncode(BenchmarkFlatStruct.serializer(), flatStruct)

    @Benchmark
    fun sefDecodeFlatStruct(): Any = sefDecode(BenchmarkFlatStruct.serializer(), sefFlatStructBytes)

    @Benchmark
    fun jsonEncodeFlatStruct(): String = jsonEncode(BenchmarkFlatStruct.serializer(), flatStruct)

    @Benchmark
    fun jsonDecodeFlatStruct(): Any = jsonDecode(BenchmarkFlatStruct.serializer(), jsonFlatStructBytes)

    @Benchmark
    fun sefEncodeUintArray(): ByteArray = sefEncode(uintArraySerializer, uintArray)

    @Benchmark
    fun sefDecodeUintArray(): List<ULong> = sefDecode(uintArraySerializer, sefUintArrayBytes)

    @Benchmark
    fun jsonEncodeUintArray(): String = jsonEncode(uintArraySerializer, uintArray)

    @Benchmark
    fun jsonDecodeUintArray(): List<ULong> = jsonDecode(uintArraySerializer, jsonUintArrayBytes)

    @Benchmark
    fun sefEncodeFloatArray(): ByteArray = sefEncode(floatArraySerializer, floatArray)

    @Benchmark
    fun sefDecodeFloatArray(): List<Double> = sefDecode(floatArraySerializer, sefFloatArrayBytes)

    @Benchmark
    fun jsonEncodeFloatArray(): String = jsonEncode(floatArraySerializer, floatArray)

    @Benchmark
    fun jsonDecodeFloatArray(): List<Double> = jsonDecode(floatArraySerializer, jsonFloatArrayBytes)

    @Benchmark
    fun sefEncodeStringArray(): ByteArray = sefEncode(stringArraySerializer, stringArray)

    @Benchmark
    fun sefDecodeStringArray(): List<String> = sefDecode(stringArraySerializer, sefStringArrayBytes)

    @Benchmark
    fun jsonEncodeStringArray(): String = jsonEncode(stringArraySerializer, stringArray)

    @Benchmark
    fun jsonDecodeStringArray(): List<String> = jsonDecode(stringArraySerializer, jsonStringArrayBytes)

    @Benchmark
    fun sefEncodeMap(): ByteArray = sefEncode(mapSerializer, map)

    @Benchmark
    fun sefDecodeMap(): Map<String, UInt> = sefDecode(mapSerializer, sefMapBytes)

    @Benchmark
    fun jsonEncodeMap(): String = jsonEncode(mapSerializer, map)

    @Benchmark
    fun jsonDecodeMap(): Map<String, UInt> = jsonDecode(mapSerializer, jsonMapBytes)

    private fun <T> sefEncode(serializer: KSerializer<T>, value: T): ByteArray =
        Sef.Default.encodeToByteArray(serializer, value)

    private fun <T> sefDecode(serializer: KSerializer<T>, bytes: ByteArray): T =
        Sef.Default.decodeFromByteArray(serializer, bytes)

    private fun <T> jsonEncode(serializer: KSerializer<T>, value: T): String =
        Json.Default.encodeToString(serializer, value)

    private fun <T> jsonDecode(serializer: KSerializer<T>, string: String): T =
        Json.Default.decodeFromString(serializer, string)
}

