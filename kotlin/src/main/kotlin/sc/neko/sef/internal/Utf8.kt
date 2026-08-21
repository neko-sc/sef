package sc.neko.sef.internal

import sc.neko.sef.SefDecodingException
import sc.neko.sef.SefEncodingException
import java.nio.ByteBuffer
import java.nio.CharBuffer
import java.nio.charset.CharacterCodingException
import java.nio.charset.CodingErrorAction
import java.nio.charset.StandardCharsets

private val utf8Decoder = ThreadLocal.withInitial {
    StandardCharsets.UTF_8
        .newDecoder()
        .onMalformedInput(CodingErrorAction.REPORT)
        .onUnmappableCharacter(CodingErrorAction.REPORT)
}

private val utf8Encoder = ThreadLocal.withInitial {
    StandardCharsets.UTF_8
        .newEncoder()
        .onMalformedInput(CodingErrorAction.REPORT)
        .onUnmappableCharacter(CodingErrorAction.REPORT)
}

internal fun decodeUtf8(bytes: ByteArray, start: Int, length: Int, offsetForError: Int): String {
    var index = start
    val end = start + length
    while (index < end && bytes[index] >= 0) index++
    if (index == end) {
        return String(bytes, start, length, Charsets.ISO_8859_1)
    }

    return try {
        utf8Decoder.get().reset().decode(ByteBuffer.wrap(bytes, start, length)).toString()
    } catch (exception: CharacterCodingException) {
        throw SefDecodingException(
            offsetForError,
            "string payload is not well-formed UTF-8",
            exception,
        )
    }
}

internal fun validateUtf8(bytes: ByteArray, offsetForError: Int) {
    decodeUtf8(bytes, 0, bytes.size, offsetForError)
}

internal fun writeUtf8(output: BinaryOutput, string: String, maximumByteLength: Int) {
    var ascii = true
    for (character in string) {
        if (character.code > 0x7F) {
            ascii = false
            break
        }
    }
    if (ascii) {
        if (string.length > maximumByteLength) {
            throw SefEncodingException(
                "byte length ${string.length} exceeds limit $maximumByteLength",
            )
        }
        output.writeVlq(string.length)
        output.writeAscii(string)
        return
    }

    val bytes = encodeUtf8(string)
    if (bytes.size > maximumByteLength) {
        throw SefEncodingException(
            "byte length ${bytes.size} exceeds limit $maximumByteLength",
        )
    }
    output.writeVlq(bytes.size)
    output.writeBytes(bytes)
}

internal fun encodeUtf8(string: String): ByteArray =
    try {
        val buffer = utf8Encoder.get().reset().encode(CharBuffer.wrap(string))
        ByteArray(buffer.remaining()).also(buffer::get)
    } catch (exception: CharacterCodingException) {
        throw SefEncodingException(
            "string contains an unpaired surrogate",
            exception,
        )
    }

