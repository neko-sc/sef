package sc.neko.sef

import java.time.Instant
import kotlinx.serialization.Serializable

@Serializable(with = SefTimestampSerializer::class)
public data class SefTimestamp(
    public val seconds: Long,
    public val nanoseconds: Int,
) {
    init {
        require(nanoseconds in 0..999_999_999) {
            "nanoseconds must be in 0..999999999"
        }
    }

    public fun toInstant(): Instant = Instant.ofEpochSecond(seconds, nanoseconds.toLong())

    public companion object {
        public fun fromInstant(instant: Instant): SefTimestamp =
            SefTimestamp(instant.epochSecond, instant.nano)
    }
}

