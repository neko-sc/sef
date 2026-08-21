package sc.neko.sef

import java.time.Duration
import java.util.UUID
import kotlinx.serialization.encoding.Decoder

public interface SefDecoder : Decoder {
    public fun decodeTimestamp(): SefTimestamp

    public fun decodeDuration(): Duration

    public fun decodeUUID(): UUID

    public fun decodeRaw(): SefRaw

    public fun decodeByteString(): SefByteString
}

