package sc.neko.sef

import java.time.Duration
import java.util.UUID
import kotlinx.serialization.encoding.Encoder

public interface SefEncoder : Encoder {
    public fun encodeTimestamp(value: SefTimestamp)

    public fun encodeDuration(value: Duration)

    public fun encodeUUID(value: UUID)

    public fun encodeRaw(value: SefRaw)

    public fun encodeByteString(value: SefByteString)
}

