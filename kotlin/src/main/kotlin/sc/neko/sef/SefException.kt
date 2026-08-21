package sc.neko.sef

import kotlinx.serialization.SerializationException

public open class SefDecodingException(
    public val offset: Int,
    public val reason: String,
    cause: Throwable? = null,
) : SerializationException("sef: invalid input at offset $offset: $reason", cause)

public open class SefEncodingException(
    message: String,
    cause: Throwable? = null,
) : SerializationException("sef: $message", cause)

