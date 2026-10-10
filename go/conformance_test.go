package sef

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The conformance suite consumes testdata/vectors.json (see tests/README.md):
// every valid vector must encode to exactly its hex and decode back to its
// value; every invalid vector must be rejected outright; every limits vector
// must be accepted under its maxDepth exactly when it is marked valid.

type vectorDocument struct {
	Revision int `json:"revision"`
	Valid    []struct {
		Name        string     `json:"name"`
		Description string     `json:"description"`
		Value       vectorNode `json:"value"`
		Hex         string     `json:"hex"`
	} `json:"valid"`
	Invalid []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Hex         string `json:"hex"`
		Error       string `json:"error"`
	} `json:"invalid"`
	Limits []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Hex         string `json:"hex"`
		MaxDepth    int    `json:"maxDepth"`
		Valid       bool   `json:"valid"`
	} `json:"limits"`
	VLQ struct {
		Valid []struct {
			Value string `json:"value"`
			Hex   string `json:"hex"`
		} `json:"valid"`
		Invalid []struct {
			Hex         string `json:"hex"`
			Description string `json:"description"`
		} `json:"invalid"`
	} `json:"vlq"`
}

type vectorNode struct {
	Type        string          `json:"type"`
	Variant     string          `json:"variant"`
	Value       json.RawMessage `json:"value"`
	ValueHex    *string         `json:"value_hex"`
	Bits        string          `json:"bits"`
	InnerType   *vectorNode     `json:"inner_type"`
	ElementType *vectorNode     `json:"element_type"`
	Elements    []vectorNode    `json:"elements"`
	Entries     []struct {
		Key   vectorNode `json:"key"`
		Value vectorNode `json:"value"`
	} `json:"entries"`
	Seconds     string          `json:"seconds"`
	Nanoseconds json.RawMessage `json:"nanoseconds"`
}

func loadVectors(t *testing.T) vectorDocument {
	t.Helper()
	raw, err := os.ReadFile("testdata/vectors.json")
	require.NoError(t, err)
	var document vectorDocument
	require.NoError(t, json.Unmarshal(raw, &document))
	require.Equal(t, 1, document.Revision)
	return document
}

func spacedHexBytes(t *testing.T, spaced string) []byte {
	t.Helper()
	if spaced == "" {
		return []byte{}
	}
	b, err := hex.DecodeString(strings.ReplaceAll(spaced, " ", ""))
	require.NoError(t, err)
	return b
}

var vectorScalarTypes = map[string]reflect.Type{
	"bool":      reflect.TypeFor[bool](),
	"uint8":     reflect.TypeFor[uint8](),
	"uint16":    reflect.TypeFor[uint16](),
	"uint32":    reflect.TypeFor[uint32](),
	"uint64":    reflect.TypeFor[uint64](),
	"int8":      reflect.TypeFor[int8](),
	"int16":     reflect.TypeFor[int16](),
	"int32":     reflect.TypeFor[int32](),
	"int64":     reflect.TypeFor[int64](),
	"float32":   reflect.TypeFor[float32](),
	"float64":   reflect.TypeFor[float64](),
	"string":    reflect.TypeFor[string](),
	"bytes":     reflect.TypeFor[[]byte](),
	"any":       reflect.TypeFor[any](),
	"map":       reflect.TypeFor[map[any]any](),
	"union":     reflect.TypeFor[Union](),
	"timestamp": reflect.TypeFor[time.Time](),
	"duration":  reflect.TypeFor[time.Duration](),
	"uuid":      reflect.TypeFor[uuid.UUID](),
}

// vectorGoType maps a vector type node to the Go type this implementation
// uses for it: options are pointers, typed arrays are typed slices.
func vectorGoType(t *testing.T, node *vectorNode) reflect.Type {
	t.Helper()
	switch node.Type {
	case "option":
		return reflect.PointerTo(vectorGoType(t, node.InnerType))
	case "array":
		return reflect.SliceOf(vectorGoType(t, node.ElementType))
	default:
		typ, ok := vectorScalarTypes[node.Type]
		require.True(t, ok, "unknown vector type %q", node.Type)
		return typ
	}
}

// vectorGoValue builds the Go value a vector node describes.
func vectorGoValue(t *testing.T, node *vectorNode) reflect.Value {
	t.Helper()
	typ := vectorGoType(t, node)
	v := reflect.New(typ).Elem()
	switch node.Type {
	case "bool":
		var b bool
		require.NoError(t, json.Unmarshal(node.Value, &b))
		v.SetBool(b)
	case "uint8", "uint16", "uint32", "uint64":
		var s string
		require.NoError(t, json.Unmarshal(node.Value, &s))
		n, err := strconv.ParseUint(s, 10, 64)
		require.NoError(t, err)
		v.SetUint(n)
	case "int8", "int16", "int32", "int64":
		var s string
		require.NoError(t, json.Unmarshal(node.Value, &s))
		n, err := strconv.ParseInt(s, 10, 64)
		require.NoError(t, err)
		v.SetInt(n)
	case "float32":
		bits, err := strconv.ParseUint(node.Bits, 16, 32)
		require.NoError(t, err)
		v.SetFloat(float64(math.Float32frombits(uint32(bits))))
	case "float64":
		bits, err := strconv.ParseUint(node.Bits, 16, 64)
		require.NoError(t, err)
		v.SetFloat(math.Float64frombits(bits))
	case "string":
		var s string
		require.NoError(t, json.Unmarshal(node.Value, &s))
		v.SetString(s)
	case "bytes":
		require.NotNil(t, node.ValueHex)
		b, err := hex.DecodeString(*node.ValueHex)
		require.NoError(t, err)
		if b == nil {
			b = []byte{}
		}
		v.SetBytes(b)
	case "option":
		if string(node.Value) != "null" {
			var inner vectorNode
			require.NoError(t, json.Unmarshal(node.Value, &inner))
			v.Set(reflect.New(typ.Elem()))
			v.Elem().Set(vectorGoValue(t, &inner))
		}
	case "array":
		s := reflect.MakeSlice(typ, len(node.Elements), len(node.Elements))
		for i := range node.Elements {
			s.Index(i).Set(vectorGoValue(t, &node.Elements[i]))
		}
		v.Set(s)
	case "map":
		m := reflect.MakeMapWithSize(typ, len(node.Entries))
		for i := range node.Entries {
			key := vectorGoValue(t, &node.Entries[i].Key)
			// Mirror the decoder: bytes map keys are [N]byte, the hashable form.
			if key.Kind() == reflect.Slice {
				array := reflect.New(reflect.ArrayOf(key.Len(), byteType)).Elem()
				reflect.Copy(array, key)
				key = array
			}
			m.SetMapIndex(key, vectorGoValue(t, &node.Entries[i].Value))
		}
		v.Set(m)
	case "union":
		var child vectorNode
		require.NoError(t, json.Unmarshal(node.Value, &child))
		v.Set(reflect.ValueOf(Union{Variant: node.Variant, Value: vectorGoValue(t, &child).Interface()}))
	case "timestamp":
		sec, err := strconv.ParseInt(node.Seconds, 10, 64)
		require.NoError(t, err)
		var ns int64
		require.NoError(t, json.Unmarshal(node.Nanoseconds, &ns))
		v.Set(reflect.ValueOf(time.Unix(sec, ns).UTC()))
	case "duration":
		var s string
		require.NoError(t, json.Unmarshal(node.Nanoseconds, &s))
		ns, err := strconv.ParseInt(s, 10, 64)
		require.NoError(t, err)
		v.SetInt(ns)
	case "uuid":
		require.NotNil(t, node.ValueHex)
		b, err := hex.DecodeString(*node.ValueHex)
		require.NoError(t, err)
		v.Set(reflect.ValueOf(uuid.UUID(b)))
	default:
		t.Fatalf("unknown vector type %q", node.Type)
	}
	return v
}

func TestConformance_VectorsMatchRepository(t *testing.T) {
	moduleVectors, err := os.ReadFile("testdata/vectors.json")
	require.NoError(t, err)
	repositoryVectors, err := os.ReadFile("../tests/vectors.json")
	if os.IsNotExist(err) {
		t.Skip("repository vectors are not present in the published module")
	}
	require.NoError(t, err)
	assert.Equal(t, repositoryVectors, moduleVectors)
}

func TestConformance_ValidEncode(t *testing.T) {
	document := loadVectors(t)
	for _, tt := range document.Valid {
		t.Run(tt.Name, func(t *testing.T) {
			value := vectorGoValue(t, &tt.Value)
			got, err := Marshal(value.Interface())
			require.NoError(t, err)
			assert.Equal(t, spacedHexBytes(t, tt.Hex), got, tt.Description)
		})
	}
}

func TestConformance_ValidDecode(t *testing.T) {
	document := loadVectors(t)
	for _, tt := range document.Valid {
		t.Run(tt.Name, func(t *testing.T) {
			data := spacedHexBytes(t, tt.Hex)
			require.NoError(t, Validate(data), tt.Description)
			target := reflect.New(vectorGoType(t, &tt.Value))
			require.NoError(t, Unmarshal(data, target.Interface()))
			got := target.Elem().Interface()
			switch want := vectorGoValue(t, &tt.Value).Interface().(type) {
			case float32:
				assert.Equal(t, math.Float32bits(want), math.Float32bits(got.(float32)), tt.Description)
			case float64:
				assert.Equal(t, math.Float64bits(want), math.Float64bits(got.(float64)), tt.Description)
			default:
				assert.Equal(t, want, got, tt.Description)
			}
		})
	}
}

func TestConformance_ValidDecodeAny(t *testing.T) {
	document := loadVectors(t)
	for _, tt := range document.Valid {
		t.Run(tt.Name, func(t *testing.T) {
			var got any
			require.NoError(t, Unmarshal(spacedHexBytes(t, tt.Hex), &got))
			// Decoding into any must round-trip byte-identically (RFC §9.4).
			reencoded, err := Marshal(got)
			require.NoError(t, err)
			assert.Equal(t, spacedHexBytes(t, tt.Hex), reencoded, tt.Description)
		})
	}
}

func TestConformance_Invalid(t *testing.T) {
	document := loadVectors(t)
	for _, tt := range document.Invalid {
		t.Run(tt.Name, func(t *testing.T) {
			data := spacedHexBytes(t, tt.Hex)
			err := Validate(data)
			require.Error(t, err, "%s (%s)", tt.Description, tt.Error)
			var got any
			assert.Error(t, Unmarshal(data, &got), "Unmarshal must also reject: %s", tt.Description)
		})
	}
}

func TestConformance_Limits(t *testing.T) {
	document := loadVectors(t)
	require.NotEmpty(t, document.Limits)
	for _, tt := range document.Limits {
		t.Run(tt.Name, func(t *testing.T) {
			data := spacedHexBytes(t, tt.Hex)
			decoder := UnmarshalOptions{MaxDepth: tt.MaxDepth}
			check := func(err error, operation string) {
				t.Helper()
				if tt.Valid {
					assert.NoError(t, err, "%s: %s", operation, tt.Description)
				} else {
					assert.Error(t, err, "%s: %s", operation, tt.Description)
				}
			}
			check(decoder.Validate(data), "Validate")
			var decoded any
			check(decoder.Unmarshal(data, &decoded), "Unmarshal")
			// The encoder applies the same rule: a value decoded without the
			// limit re-encodes under it exactly when the bytes are valid.
			require.NoError(t, UnmarshalOptions{MaxDepth: 64}.Unmarshal(data, &decoded))
			encoder := MarshalOptions{MaxDepth: tt.MaxDepth}
			encoded, err := encoder.Marshal(decoded)
			check(err, "Marshal")
			if tt.Valid {
				assert.Equal(t, data, encoded)
			}
			_, err = encoder.Marshal(Raw(data))
			check(err, "Marshal(Raw)")
		})
	}
}

func TestConformance_VLQ(t *testing.T) {
	document := loadVectors(t)
	for _, tt := range document.VLQ.Valid {
		t.Run(fmt.Sprintf("valid-%s", tt.Value), func(t *testing.T) {
			n, err := strconv.ParseUint(tt.Value, 10, 64)
			require.NoError(t, err)
			expected := spacedHexBytes(t, tt.Hex)
			assert.Equal(t, expected, appendVLQ(nil, n))
			d := &decodeState{data: expected, options: UnmarshalOptions{}.resolved()}
			got, err := d.readVLQ()
			require.NoError(t, err)
			assert.Equal(t, n, got)
			assert.Equal(t, len(expected), d.offset, "VLQ must consume exactly its bytes")
		})
	}
	for _, tt := range document.VLQ.Invalid {
		t.Run("invalid-"+strings.ReplaceAll(tt.Hex, " ", ""), func(t *testing.T) {
			d := &decodeState{data: spacedHexBytes(t, tt.Hex), options: UnmarshalOptions{}.resolved()}
			_, err := d.readVLQ()
			assert.Error(t, err, tt.Description)
		})
	}
}
