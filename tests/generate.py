#!/usr/bin/env python3
"""Generates vectors.json.

The encoder below is a straight transcription of RFC.md and is the source of
truth for the `hex` field of valid vectors (a bug here is a bug in the vectors).
Invalid vectors are hand-authored raw byte sequences; the generator does not
validate them beyond hex syntax.

Regenerate with:  python3 generate.py
"""

import json
from pathlib import Path

TYPE_BYTES = {
    "bool": 0x01, "any": 0x02, "option": 0x03,
    "uint8": 0x10, "uint16": 0x11, "uint32": 0x12, "uint64": 0x13,
    "int8": 0x18, "int16": 0x19, "int32": 0x1A, "int64": 0x1B,
    "float32": 0x20, "float64": 0x21,
    "bytes": 0x30, "string": 0x31,
    "array": 0x40, "map": 0x41, "union": 0x42,
    "timestamp": 0xC0, "duration": 0xC1, "uuid": 0xC2,
}

UNSIGNED_WIDTHS = {"uint8": 1, "uint16": 2, "uint32": 4, "uint64": 8}
SIGNED_WIDTHS = {"int8": 1, "int16": 2, "int32": 4, "int64": 8}


def vlq(n: int) -> bytes:
    assert 0 <= n <= 0xFFFFFFFF
    buf = bytearray([n & 0x7F])
    n >>= 7
    while n > 0:
        n -= 1
        buf.insert(0, 0x80 | (n & 0x7F))
        n >>= 7
    return bytes(buf)


def descriptor(t: dict) -> bytes:
    kind = t["type"]
    if kind == "option":
        inner = t["inner_type"]
        assert inner["type"] != "any", "option(any) is invalid (RFC 5.3)"
        return bytes([0x03]) + descriptor(inner)
    if kind == "array":
        element = t["element_type"]
        assert element["type"] != "uint8", "array(uint8) is invalid (RFC 5.3)"
        return bytes([0x40]) + descriptor(element)
    return bytes([TYPE_BYTES[kind]])


def payload(v: dict) -> bytes:
    """Payload as it appears under a descriptor: contains no descriptor bytes
    at any depth (RFC 5.1) — nested option/array structure was already stated
    by the outer descriptor."""
    t = v["type"]
    if t == "bool":
        return b"\x01" if v["value"] else b"\x00"
    if t in UNSIGNED_WIDTHS:
        return int(v["value"]).to_bytes(UNSIGNED_WIDTHS[t], "little")
    if t in SIGNED_WIDTHS:
        return int(v["value"]).to_bytes(SIGNED_WIDTHS[t], "little", signed=True)
    if t in ("float32", "float64"):
        pattern = bytes.fromhex(v["bits"])
        assert len(pattern) == (4 if t == "float32" else 8)
        return pattern[::-1]  # bits are written big-endian; wire is little-endian
    if t == "string":
        data = v["value"].encode("utf-8")
        return vlq(len(data)) + data
    if t == "bytes":
        data = bytes.fromhex(v["value_hex"])
        return vlq(len(data)) + data
    if t == "option":
        if v["value"] is None:
            return b"\x00"
        return b"\x01" + payload(v["value"])
    if t == "array":
        element_type = v["element_type"]
        out = vlq(len(v["elements"]))
        for element in v["elements"]:
            out += encode(element) if element_type["type"] == "any" else payload(element)
        return out
    if t == "map":
        out = vlq(len(v["entries"]))
        previous_key = None
        for entry in v["entries"]:
            key = encode(entry["key"])
            assert previous_key is None or previous_key < key, "map keys not in canonical order"
            previous_key = key
            out += key + encode(entry["value"])
        return out
    if t == "union":
        name = v["variant"].encode("utf-8")
        assert name, "union variant name must not be empty"
        return vlq(len(name)) + name + encode(v["value"])
    if t == "timestamp":
        nanoseconds = v["nanoseconds"]
        assert 0 <= nanoseconds <= 999_999_999
        return int(v["seconds"]).to_bytes(8, "little", signed=True) + nanoseconds.to_bytes(4, "little")
    if t == "duration":
        return int(v["nanoseconds"]).to_bytes(8, "little", signed=True)
    if t == "uuid":
        data = bytes.fromhex(v["value_hex"])
        assert len(data) == 16
        return data
    raise ValueError(f"unknown type {t}")


def encode(v: dict) -> bytes:
    t = v["type"]
    if t == "option":
        return bytes([0x03]) + descriptor(v["inner_type"]) + payload(v)
    if t == "array":
        return bytes([0x40]) + descriptor(v["element_type"]) + payload(v)
    return bytes([TYPE_BYTES[t]]) + payload(v)


def spaced(data: bytes) -> str:
    return " ".join(f"{b:02X}" for b in data)


# ---------------------------------------------------------------------------
# Valid vectors: (name, description, value node). hex is generated.
# ---------------------------------------------------------------------------

T = lambda name, **kw: {"type": name, **kw}  # noqa: E731 — type-node shorthand

VALID = [
    ("bool-false", "bool false", T("bool", value=False)),
    ("bool-true", "bool true", T("bool", value=True)),

    ("uint8-zero", "uint8 0", T("uint8", value="0")),
    ("uint8-max", "uint8 255", T("uint8", value="255")),
    ("uint16-4660", "uint16 0x1234 — little-endian payload", T("uint16", value="4660")),
    ("uint32-1000", "uint32 1000", T("uint32", value="1000")),
    ("uint64-max", "uint64 2^64-1", T("uint64", value="18446744073709551615")),

    ("int8-neg1", "int8 -1", T("int8", value="-1")),
    ("int32-neg2", "int32 -2 — two's complement, little-endian", T("int32", value="-2")),
    ("int64-min", "int64 minimum", T("int64", value="-9223372036854775808")),

    ("float32-1.5", "float32 1.5", T("float32", bits="3FC00000")),
    ("float32-pos-inf", "float32 +Inf", T("float32", bits="7F800000")),
    ("float32-neg-inf", "float32 -Inf", T("float32", bits="FF800000")),
    ("float32-nan", "float32 canonical NaN", T("float32", bits="7FC00000")),
    ("float64-3.14", "float64 3.14", T("float64", bits="40091EB851EB851F")),
    ("float64-zero", "float64 +0 (the only encodable zero)", T("float64", bits="0000000000000000")),
    ("float64-nan", "float64 canonical NaN", T("float64", bits="7FF8000000000000")),

    ("string-empty", "empty string", T("string", value="")),
    ("string-hello", 'string "hello"', T("string", value="hello")),
    ("string-multibyte", 'string "世" — 3-byte UTF-8 sequence, length counts octets',
     T("string", value="世")),
    ("string-length-127", "string of 127 bytes — largest 1-byte VLQ length",
     T("string", value="a" * 127)),
    ("string-length-128", "string of 128 bytes — smallest 2-byte VLQ length",
     T("string", value="a" * 128)),
    ("string-leading-bom", 'string "\\uFEFFa" — a leading U+FEFF is content, not a byte order mark',
     T("string", value="\uFEFFa")),

    ("bytes-empty", "empty bytes", T("bytes", value_hex="")),
    ("bytes-deadbe", "bytes DE AD BE", T("bytes", value_hex="DEADBE")),

    ("option-uint32-some", "option(uint32, Some(42))",
     T("option", inner_type=T("uint32"), value=T("uint32", value="42"))),
    ("option-uint32-none", "option(uint32, None)",
     T("option", inner_type=T("uint32"), value=None)),
    ("option-nested-some-some", "option(option(uint32), Some(Some(42)))",
     T("option", inner_type=T("option", inner_type=T("uint32")),
       value=T("option", inner_type=T("uint32"), value=T("uint32", value="42")))),
    ("option-nested-some-none", "option(option(uint32), Some(None))",
     T("option", inner_type=T("option", inner_type=T("uint32")),
       value=T("option", inner_type=T("uint32"), value=None))),
    ("option-nested-none", "option(option(uint32), None)",
     T("option", inner_type=T("option", inner_type=T("uint32")), value=None)),
    ("option-uuid-none", "option(uuid, None) — tag type byte as inner descriptor",
     T("option", inner_type=T("uuid"), value=None)),

    ("array-uint32-empty", "array(uint32, []) — descriptor present, count 0",
     T("array", element_type=T("uint32"), elements=[])),
    ("array-uint32", "array(uint32, [1, 2, 3])",
     T("array", element_type=T("uint32"),
       elements=[T("uint32", value="1"), T("uint32", value="2"), T("uint32", value="3")])),
    ("array-option-uint32", "array(option(uint32), [Some(42), None, Some(7)])",
     T("array", element_type=T("option", inner_type=T("uint32")),
       elements=[T("option", inner_type=T("uint32"), value=T("uint32", value="42")),
                 T("option", inner_type=T("uint32"), value=None),
                 T("option", inner_type=T("uint32"), value=T("uint32", value="7"))])),
    ("array-option-uint8", "array(option(uint8), [Some(42), None]) — option(uint8) elements are "
     "valid; only a bare uint8 element descriptor is prohibited",
     T("array", element_type=T("option", inner_type=T("uint8")),
       elements=[T("option", inner_type=T("uint8"), value=T("uint8", value="42")),
                 T("option", inner_type=T("uint8"), value=None)])),
    ("array-string", 'array(string, ["hi", "bye"])',
     T("array", element_type=T("string"),
       elements=[T("string", value="hi"), T("string", value="bye")])),
    ("array-bytes", "array(bytes, [[01 02], [03]])",
     T("array", element_type=T("bytes"),
       elements=[T("bytes", value_hex="0102"), T("bytes", value_hex="03")])),
    ("array-bool", "array(bool, [true, false])",
     T("array", element_type=T("bool"),
       elements=[T("bool", value=True), T("bool", value=False)])),
    ("array-any", 'array(any, [uint8(1), "x"]) — elements are full self-describing values',
     T("array", element_type=T("any"),
       elements=[T("uint8", value="1"), T("string", value="x")])),
    ("array-any-empty", "array(any, []) — valid; array(any) and array(T) are distinct declared "
     "types even when element types would coincide",
     T("array", element_type=T("any"), elements=[])),
    ("array-any-homogeneous", "array(any, [uint8(1), uint8(2)]) — elements sharing one type are "
     "valid in an any array (RFC 5.2)",
     T("array", element_type=T("any"),
       elements=[T("uint8", value="1"), T("uint8", value="2")])),
    ("array-nested", "array(array(uint16), [[1], [2, 3]])",
     T("array", element_type=T("array", element_type=T("uint16")),
       elements=[T("array", element_type=T("uint16"), elements=[T("uint16", value="1")]),
                 T("array", element_type=T("uint16"),
                   elements=[T("uint16", value="2"), T("uint16", value="3")])])),
    ("array-timestamp", "array(timestamp, [epoch]) — tag as element descriptor",
     T("array", element_type=T("timestamp"),
       elements=[T("timestamp", seconds="0", nanoseconds=0)])),

    ("map-empty", "empty map", T("map", entries=[])),
    ("map-single", 'map {"a": uint8(1)}',
     T("map", entries=[{"key": T("string", value="a"), "value": T("uint8", value="1")}])),
    ("map-key-grouping-shortlex", 'map {uint8(2): true, "z": true, "ab": true} — keys group by '
     'type byte (0x10 < 0x31), then strings sort shortlex ("z" before "ab")',
     T("map", entries=[
         {"key": T("uint8", value="2"), "value": T("bool", value=True)},
         {"key": T("string", value="z"), "value": T("bool", value=True)},
         {"key": T("string", value="ab"), "value": T("bool", value=True)}])),
    ("map-le-integer-keys", "map {uint16(256): uint8(0), uint16(1): uint8(1)} — little-endian "
     "byte order puts 256 (00 01) before 1 (01 00); integer keys are not in numeric order",
     T("map", entries=[
         {"key": T("uint16", value="256"), "value": T("uint8", value="0")},
         {"key": T("uint16", value="1"), "value": T("uint8", value="1")}])),
    ("map-bytes-string-keys", 'map {bytes[FF]: false, "": true} — bytes keys (0x30) sort before '
     "string keys (0x31)",
     T("map", entries=[
         {"key": T("bytes", value_hex="FF"), "value": T("bool", value=False)},
         {"key": T("string", value=""), "value": T("bool", value=True)}])),

    ("timestamp", "timestamp(1719100800, 0)", T("timestamp", seconds="1719100800", nanoseconds=0)),

    ("timestamp-negative", "timestamp(-1, 999999999) — nanoseconds stay non-negative for "
     "pre-epoch instants", T("timestamp", seconds="-1", nanoseconds=999_999_999)),
    ("duration", "duration(1500000000) — 1.5 s", T("duration", nanoseconds="1500000000")),
    ("duration-negative", "duration(-1)", T("duration", nanoseconds="-1")),
    ("uuid", "uuid 550e8400-e29b-41d4-a716-446655440000",
     T("uuid", value_hex="550E8400E29B41D4A716446655440000")),

    # Additions below preserve every earlier vector and its position byte-for-byte.
    ("float32-min-subnormal", "float32 minimum positive subnormal", T("float32", bits="00000001")),
    ("float64-pos-inf", "float64 +Inf", T("float64", bits="7FF0000000000000")),
    ("float64-neg-inf", "float64 -Inf", T("float64", bits="FFF0000000000000")),
    ("float64-min-subnormal", "float64 minimum positive subnormal", T("float64", bits="0000000000000001")),
    ("option-array-int8", "option(array(int8), Some([1, -1]))",
     T("option", inner_type=T("array", element_type=T("int8")),
       value=T("array", element_type=T("int8"),
               elements=[T("int8", value="1"), T("int8", value="-1")]))),
    ("option-map", 'option(map, Some({"a": uint8(1)}))',
     T("option", inner_type=T("map"),
       value=T("map", entries=[
           {"key": T("string", value="a"), "value": T("uint8", value="1")}]))),
    ("option-timestamp", "option(timestamp, Some(epoch))",
     T("option", inner_type=T("timestamp"),
       value=T("timestamp", seconds="0", nanoseconds=0))),
    ("option-array-any", 'option(array(any), Some([uint8(1), "x"]))',
     T("option", inner_type=T("array", element_type=T("any")),
       value=T("array", element_type=T("any"),
               elements=[T("uint8", value="1"), T("string", value="x")]))),
    ("array-any-tagged-nested", "array(any, [uuid, array(int8, [1, -1])]) — tagged and nested "
     "self-describing elements",
     T("array", element_type=T("any"), elements=[
         T("uuid", value_hex="550E8400E29B41D4A716446655440000"),
         T("array", element_type=T("int8"),
           elements=[T("int8", value="1"), T("int8", value="-1")])])),
    ("map-string-nonascii-keys", 'map {"aa": 1, "é": 2, "世": 3} — encoded UTF-8 keys sort '
     "by their full encoded bytes",
     T("map", entries=[
         {"key": T("string", value="aa"), "value": T("uint8", value="1")},
         {"key": T("string", value="é"), "value": T("uint8", value="2")},
         {"key": T("string", value="世"), "value": T("uint8", value="3")}])),
    ("map-string-bom-keys", 'map {"a": 1, "\\uFEFFa": 2} — a leading U+FEFF keeps keys distinct',
     T("map", entries=[
         {"key": T("string", value="a"), "value": T("uint8", value="1")},
         {"key": T("string", value="\uFEFFa"), "value": T("uint8", value="2")}])),
    ("map-bytes-shortlex", "map {bytes[FF]: 1, bytes[00 00]: 2, bytes[00 FF]: 3} — encoded "
     "byte-string keys sort by length then content",
     T("map", entries=[
         {"key": T("bytes", value_hex="FF"), "value": T("uint8", value="1")},
         {"key": T("bytes", value_hex="0000"), "value": T("uint8", value="2")},
         {"key": T("bytes", value_hex="00FF"), "value": T("uint8", value="3")}])),
    ("map-int64-le-keys", "map int64 keys 0, INT64_MIN, 1, -1 — canonical encoded-byte order "
     "follows little-endian payload bytes, not numeric order",
     T("map", entries=[
         {"key": T("int64", value="0"), "value": T("uint8", value="0")},
         {"key": T("int64", value="-9223372036854775808"), "value": T("uint8", value="1")},
         {"key": T("int64", value="1"), "value": T("uint8", value="2")},
         {"key": T("int64", value="-1"), "value": T("uint8", value="3")} ])),
    ("timestamp-int64-min", "timestamp(INT64_MIN, 0)",
     T("timestamp", seconds="-9223372036854775808", nanoseconds=0)),
    ("timestamp-int64-max", "timestamp(INT64_MAX, 999999999)",
     T("timestamp", seconds="9223372036854775807", nanoseconds=999_999_999)),
    ("duration-int64-min", "duration(INT64_MIN)",
     T("duration", nanoseconds="-9223372036854775808")),
    ("duration-int64-max", "duration(INT64_MAX)",
     T("duration", nanoseconds="9223372036854775807")),
    ("union-scalar", 'union variant "count" containing uint32(42)',
     T("union", variant="count", value=T("uint32", value="42"))),
    ("union-map", 'union variant "record" containing a map',
     T("union", variant="record", value=T("map", entries=[
         {"key": T("string", value="a"), "value": T("uint8", value="1")}]))),
    ("union-nested", 'union variant "outer" containing union variant "inner"',
     T("union", variant="outer",
       value=T("union", variant="inner", value=T("uint8", value="7")))),
    ("option-union-some", 'option(union, Some(variant "value"))',
     T("option", inner_type=T("union"),
       value=T("union", variant="value", value=T("string", value="yes")))),
    ("option-union-none", "option(union, None)",
     T("option", inner_type=T("union"), value=None)),
    ("array-union", "array(union) with scalar, map, and nested variants",
     T("array", element_type=T("union"), elements=[
         T("union", variant="number", value=T("uint8", value="1")),
         T("union", variant="record", value=T("map", entries=[])),
         T("union", variant="child",
           value=T("union", variant="leaf", value=T("bool", value=True)))])),
    ("array-any-union", "array(any) containing a union among other self-describing values",
     T("array", element_type=T("any"), elements=[
         T("uint8", value="1"),
         T("union", variant="text", value=T("string", value="hi")),
         T("bool", value=False)])),
    ("union-unicode-variant", 'union variant "你好世" — name length counts UTF-8 octets',
     T("union", variant="你好世", value=T("string", value="世界"))),
    ("union-bom-variant", 'union variant "\\uFEFFa" — a leading U+FEFF is part of the name',
     T("union", variant="\uFEFFa", value=T("uint8", value="1"))),
]

# ---------------------------------------------------------------------------
# Invalid vectors: hand-authored bytes. Decoders MUST reject the whole message.
# `error` categories follow RFC 8a; matching the category is not required.
# ---------------------------------------------------------------------------

INVALID = [
    ("empty-input", "empty input is not a message", "", "empty-input"),
    ("truncated-uint32", "uint32 with 3 payload bytes", "12 E8 03", "truncated"),
    ("truncated-vlq", "string whose length VLQ never terminates", "31 80", "truncated"),
    ("truncated-array", "array(uint32) declaring 3 elements, carrying 1",
     "40 12 03 01 00 00 00", "truncated"),
    ("huge-count-no-data", "array(uint32) declaring 2^32-1 elements with no data — decoders "
     "MUST NOT preallocate from the count alone (RFC 11.1)",
     "40 12 8E FE FE FE 7F", "truncated"),
    ("trailing-bytes", "bool(true) followed by a stray byte", "01 01 00", "trailing-bytes"),

    ("reserved-0x00", "reserved core type byte 0x00", "00", "reserved-type-byte"),
    ("reserved-0x42", "reserved core type byte 0x42", "42", "reserved-type-byte"),
    ("reserved-0xD0", "reserved extension type byte 0xD0", "D0", "reserved-type-byte"),
    ("reserved-in-descriptor", "array element descriptor is reserved byte 0x00",
     "40 00 00", "reserved-type-byte"),
    ("any-as-value", "0x02 (any) as a value type byte", "02", "any-as-value"),

    ("array-of-uint8", "descriptor sequence 40 10: array(uint8) — a byte sequence has exactly "
     "one representation, bytes", "40 10 00", "invalid-descriptor"),
    ("nested-array-of-uint8", "descriptor sequence 40 10 at depth: array(array(uint8))",
     "40 40 10 00", "invalid-descriptor"),
    ("option-of-any", "descriptor sequence 03 02: option(any)", "03 02 00", "invalid-descriptor"),
    ("option-of-array-of-uint8", "descriptor sequence 40 10 inside an option descriptor",
     "03 40 10 00", "invalid-descriptor"),

    ("unknown-tag", "tag 3 is not defined in revision 1", "C3", "unknown-tag"),
    ("unknown-tag-in-any-array", "unknown tag as an any-array element — rejection propagates",
     "40 02 01 C3", "unknown-tag"),

    ("vlq-exceeds-maximum", "string length VLQ decoding to 4,297,281,664 > 2^32-1",
     "31 8F 80 80 80 00", "vlq-maximum"),

    ("bool-payload-2", "bool payload 0x02", "01 02", "invalid-bool-payload"),
    ("presence-byte-2", "option presence byte 0x02", "03 12 02", "invalid-presence-byte"),

    ("float32-negative-zero", "float32 -0.0 (bit pattern 80000000)",
     "20 00 00 00 80", "non-canonical-float"),
    ("float64-negative-zero", "float64 -0.0 (bit pattern 8000000000000000)",
     "21 00 00 00 00 00 00 00 80", "non-canonical-float"),
    ("float32-nan-payload", "float32 NaN with nonzero payload (7FC00001)",
     "20 01 00 C0 7F", "non-canonical-float"),
    ("float32-signaling-nan", "float32 signaling NaN (7FA00000)",
     "20 00 00 A0 7F", "non-canonical-float"),
    ("float32-negative-nan", "float32 NaN with sign bit set (FFC00000)",
     "20 00 00 C0 FF", "non-canonical-float"),
    ("float64-nan-payload", "float64 NaN with nonzero payload (7FF8000000000001)",
     "21 01 00 00 00 00 00 F8 7F", "non-canonical-float"),

    ("utf8-invalid-byte", "string containing 0xFF", "31 01 FF", "invalid-utf8"),
    ("utf8-overlong", "string containing overlong encoding C0 80", "31 02 C0 80", "invalid-utf8"),
    ("utf8-surrogate", "string containing surrogate U+D800 (ED A0 80)",
     "31 03 ED A0 80", "invalid-utf8"),
    ("utf8-truncated-sequence", "string ending mid-sequence (E1 80 needs a third byte)",
     "31 02 E1 80", "invalid-utf8"),

    ("timestamp-nanoseconds-overflow", "timestamp with nanoseconds = 1,000,000,000",
     "C0 00 00 00 00 00 00 00 00 00 CA 9A 3B", "tag-payload-range"),

    ("float-key", "map with float64 key", "41 01 21 00 00 00 00 00 00 00 00 01 00",
     "invalid-key-type"),
    ("option-key", "map with option key", "41 01 03 12 00 01 00", "invalid-key-type"),
    ("map-key", "map with map key", "41 01 41 00 01 00", "invalid-key-type"),
    ("array-key", "map with typed array key", "41 01 40 12 00 01 00", "invalid-key-type"),
    ("tag-key", "map with duration key — no defined tag permits key usage",
     "41 01 C1 00 00 00 00 00 00 00 00 01 00", "invalid-key-type"),

    ("keys-out-of-order", 'map keys "b", "a"', "41 02 31 01 62 01 00 31 01 61 01 00", "key-order"),
    ("keys-shortlex-violation", 'map keys "ab", "z" — shortlex requires shorter first',
     "41 02 31 02 61 62 01 00 31 01 7A 01 00", "key-order"),
    ("keys-numeric-order-trap", "map keys uint16(1), uint16(256) — numeric order, but canonical "
     "order compares little-endian bytes (00 01 < 01 00)",
     "41 02 11 01 00 10 01 11 00 01 10 00", "key-order"),
    ("duplicate-keys", 'map with key "a" twice',
     "41 02 31 01 61 01 00 31 01 61 01 01", "duplicate-key"),

    # Additions below preserve every earlier invalid vector and its position.
    ("truncated-option-descriptor", "option whose inner descriptor is cut", "03", "truncated"),
    ("truncated-option-payload", "option(uint32, Some) with a cut payload", "03 12 01 2A 00", "truncated"),
    ("truncated-map-key", "map entry whose string key payload is cut", "41 01 31 02 61", "truncated"),
    ("truncated-map-value", "map entry whose uint32 value payload is cut",
     "41 01 31 01 61 12 2A 00", "truncated"),
    ("truncated-bytes-payload", "bytes declaring 3 bytes but carrying 2", "30 03 DE AD", "truncated"),
    ("truncated-string-payload", "string declaring 3 bytes but carrying 2", "31 03 61 62", "truncated"),
    ("truncated-timestamp-payload", "timestamp carrying 11 of 12 payload bytes",
     "C0 00 00 00 00 00 00 00 00 00 00 00", "truncated"),
    ("truncated-duration-payload", "duration carrying 7 of 8 payload bytes",
     "C1 00 00 00 00 00 00 00", "truncated"),
    ("truncated-uuid-payload", "uuid carrying 15 of 16 payload bytes",
     "C2 00 00 00 00 00 00 00 00 00 00 00 00 00 00 00", "truncated"),
    ("keys-nonascii-utf16-order", "map string keys U+10000, U+E000 — UTF-16 code-unit order, "
     "but canonical encoded UTF-8 shortlex order requires U+E000 first",
     "41 02 31 04 F0 90 80 80 10 01 31 03 EE 80 80 10 02", "key-order"),
    ("duplicate-bytes-keys", "map with bytes key DE AD twice",
     "41 02 30 02 DE AD 01 00 30 02 DE AD 01 01", "duplicate-key"),
    ("union-truncated-name-length", "union whose variant name length VLQ is cut",
     "42 80", "truncated"),
    ("union-truncated-name", "union whose variant name bytes are cut",
     "42 03 61 62", "truncated"),
    ("union-empty-name", "union with an empty variant name",
     "42 00 01 00", "invalid-union-name"),
    ("union-invalid-utf8-name", "union variant name containing invalid UTF-8",
     "42 01 FF 01 00", "invalid-utf8"),
    ("union-noncanonical-name-length", "union variant name with a non-canonical two-byte VLQ length",
     "42 80 00 61 01 00", "non-canonical-vlq"),
    ("union-truncated-inner-value", "union whose inner uint32 value is cut",
     "42 01 61 12 2A 00", "truncated"),
    ("union-key", "map with a union key",
     "41 01 42 01 61 10 07 01 00", "invalid-key-type"),
    ("union-trailing-inner-value", "union inner bool value followed by a stray byte",
     "42 01 61 01 01 00", "trailing-bytes"),
    ("union-invalid-inner-type", "union whose inner value starts with reserved type byte 0x00",
     "42 01 61 00", "reserved-type-byte"),
]

# ---------------------------------------------------------------------------
# Depth-limit vectors (RFC 10.2.1). Each case is encoded once and emitted twice:
# with maxDepth equal to the nesting it requires (valid) and one below it
# (invalid). The required nesting is computed by the reference rule below.
# ---------------------------------------------------------------------------


def payload_depth(v: dict) -> tuple[int, int]:
    """(value depth, deepest value head) of a payload. Maps, typed arrays,
    unions, and options (Some or None) each add one level of value depth."""
    t = v["type"]
    if t == "option":
        depth, heads = (0, 0) if v["value"] is None else payload_depth(v["value"])
        return 1 + depth, heads
    if t == "array":
        children = [value_depth(e) if v["element_type"]["type"] == "any" else payload_depth(e)
                    for e in v["elements"]]
    elif t == "map":
        children = [value_depth(node) for entry in v["entries"] for node in (entry["key"], entry["value"])]
    elif t == "union":
        children = [value_depth(v["value"])]
    else:
        return 0, 0
    return 1 + max((d for d, _ in children), default=0), max((h for _, h in children), default=0)


def value_depth(v: dict) -> tuple[int, int]:
    """(value depth, deepest value head) of a complete value. Every byte of
    the head (type byte plus descriptor) but the last is an option or array."""
    depth, heads = payload_depth(v)
    return depth, max(heads, len(descriptor(v)) - 1)


def nest_maps(count: int, inner: dict) -> dict:
    for _ in range(count):
        inner = T("map", entries=[{"key": T("string", value="a"), "value": inner}])
    return inner


def nest_any_arrays(count: int) -> dict:
    node = T("array", element_type=T("any"), elements=[])
    for _ in range(count - 1):
        node = T("array", element_type=T("any"), elements=[node])
    return node


def nest_unions(count: int, inner: dict) -> dict:
    for _ in range(count):
        inner = T("union", variant="a", value=inner)
    return inner


def option_type(levels: int, inner: dict) -> dict:
    for _ in range(levels):
        inner = T("option", inner_type=inner)
    return inner


def array_type(levels: int, inner: dict) -> dict:
    for _ in range(levels):
        inner = T("array", element_type=inner)
    return inner


U8 = T("uint8")
U16 = T("uint16")

LIMITS = [
    ("map-chain", "three nested maps", nest_maps(2, T("map", entries=[]))),
    ("typed-array-chain", "array(array(array(uint16)), [[[1]]])",
     T("array", element_type=array_type(2, U16), elements=[
         T("array", element_type=array_type(1, U16), elements=[
             T("array", element_type=U16, elements=[T("uint16", value="1")])])])),
    ("any-array-chain", "three nested array(any), each head one level deep", nest_any_arrays(3)),
    ("union-chain", "three nested unions around uint8", nest_unions(3, T("uint8", value="7"))),
    ("option-none-in-maps", "option(uint8, None) inside two maps: None counts one level",
     nest_maps(2, T("option", inner_type=U8, value=None))),
    ("array-of-option-map", "array(option(map), [Some({})]): option payloads under a descriptor count",
     T("array", element_type=option_type(1, T("map")), elements=[
         T("option", inner_type=T("map"), value=T("map", entries=[]))])),
    ("head-nesting", "empty array(option(array(bool))): value depth 1, head nesting 3 "
     "counting the value's own type byte",
     T("array", element_type=option_type(1, array_type(1, T("bool"))), elements=[])),
    ("descriptor-not-added-to-depth", "option(option(option(uint8)), None) inside two maps: "
     "value depth 3 and head nesting 3 are limited separately, not summed",
     nest_maps(2, T("option", inner_type=option_type(2, U8), value=None))),
]


def limit_vectors() -> list[dict]:
    vectors = []
    for name, description, value in LIMITS:
        required = max(value_depth(value))
        assert required >= 2, f"{name}: needs a positive limit below its nesting"
        data = spaced(encode(value))
        for max_depth, valid in ((required, True), (required - 1, False)):
            vectors.append({"name": f"{name}-max-depth-{max_depth}", "description": description,
                            "hex": data, "maxDepth": max_depth, "valid": valid})
    return vectors


# ---------------------------------------------------------------------------
# VLQ unit vectors (encoding-level; no SEF framing).
# ---------------------------------------------------------------------------

VLQ_VALUES = [0, 1, 127, 128, 16511, 16512, 2113663, 2113664,
              270549119, 270549120, 4294967295]

VLQ_INVALID = [
    ("8F 80 80 80 00", "decodes to 4,297,281,664 > 2^32-1"),
    ("80 80 80 80 80 00", "exceeds 2^32-1 mid-decode"),
    ("80", "continuation bit set, input ends"),
]


def main() -> None:
    document = {
        "format": "SEF conformance test vectors",
        "revision": 1,
        "valid": [
            {"name": name, "description": description, "value": value,
             "hex": spaced(encode(value))}
            for name, description, value in VALID
        ],
        "invalid": [
            {"name": name, "description": description, "hex": hex_bytes, "error": error}
            for name, description, hex_bytes, error in INVALID
        ],
        "limits": limit_vectors(),
        "vlq": {
            "valid": [{"value": str(n), "hex": spaced(vlq(n))} for n in VLQ_VALUES],
            "invalid": [{"hex": hex_bytes, "description": description}
                        for hex_bytes, description in VLQ_INVALID],
        },
    }
    out = Path(__file__).parent / "vectors.json"
    out.write_text(json.dumps(document, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    print(f"wrote {out}: {len(VALID)} valid, {len(INVALID)} invalid, "
          f"{2 * len(LIMITS)} limits, {len(VLQ_VALUES)}+{len(VLQ_INVALID)} vlq")


if __name__ == "__main__":
    main()
