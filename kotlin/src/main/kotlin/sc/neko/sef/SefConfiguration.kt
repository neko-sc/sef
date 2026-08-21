package sc.neko.sef

public data class SefConfiguration(
    public val rejectUnknownKeys: Boolean = false,
    public val maxDepth: Int = 32,
    public val maxElements: Int = 131_072,
    public val maxTotalElements: Int = (maxElements.toLong() * 2).coerceAtMost(Int.MAX_VALUE.toLong()).toInt(),
    public val maxByteLength: Int = 67_108_864,
) {
    init {
        require(maxDepth > 0) { "maxDepth must be positive" }
        require(maxElements > 0) { "maxElements must be positive" }
        require(maxTotalElements > 0) { "maxTotalElements must be positive" }
        require(maxByteLength > 0) { "maxByteLength must be positive" }
    }
}

