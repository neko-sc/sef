@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package sc.neko.sef

import kotlinx.serialization.SerialInfo

@SerialInfo
@Target(AnnotationTarget.PROPERTY)
public annotation class SefKey(public val type: SefKeyType, public val value: String)

public enum class SefKeyType {
    UINT8,
    UINT16,
    UINT32,
    UINT64,
    INT8,
    INT16,
    INT32,
    INT64,
}

