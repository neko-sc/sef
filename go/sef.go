// Package sef implements the SEF Encoding Format (SEF), revision 1.
//
// SEF is a self-describing binary serialization format in which every value
// has exactly one valid encoding: encoders produce that encoding and decoders
// reject every alternative. See RFC.md at the repository root for the wire
// specification.
//
// Go values map directly onto SEF types without wrapper types: fixed-width
// integers and floats map to their SEF counterparts, int and uint encode as
// int64 and uint64, string to string, []byte and byte arrays to bytes,
// pointers to options (nil is None), slices to typed arrays ([]any to
// array(any)), maps and structs to maps, time.Time to the timestamp tag,
// time.Duration to the duration tag, and uuid.UUID to the uuid tag.
// Nil and empty slices or maps have the same SEF representation; use *T when
// presence must be preserved.
//
// Structs encode as maps with string keys taken from the `sef` struct tag
// (or the field name), or fixed-width integer keys selected by key=; every
// field is always written, and there is no omitempty,
// because the wire format requires absent optional values to be written as
// present-with-None. Untagged embedded structs flatten into the containing
// struct's key space; a tagged embedded field encodes under its tag.
//
// MarshalOptions limits encoding depth; UnmarshalOptions configures decoding
// limits, unknown-key handling, and optional input sharing via AliasBytes.
// A Planner owns reusable plans. CompileEncoder and CompileDecoder validate
// a type up front and return reusable handles for it.
// Marshal, MarshalAppend, Unmarshal,
// Validate, and the methods of both option types are safe for concurrent use.
package sef

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
)

// Raw is a complete encoded SEF value carried verbatim, analogous to
// json.RawMessage. Encoding validates the bytes, counting their depth at the
// embedding position against MarshalOptions.MaxDepth, and inserts them
// unchanged; decoding captures the value's bytes. Raw preserves unknown fields through
// read-modify-write pipelines (RFC §9.4).
type Raw []byte

// BytesKey is the comparable Go representation used for large bytes keys when
// decoding a SEF map into map[any]any. Marshal encodes it as bytes, not a map.
type BytesKey struct {
	data string
}

// Bytes returns a copy of the key bytes.
func (k BytesKey) Bytes() []byte {
	return []byte(k.data)
}

// MarshalOptions configures encoding. The zero value uses the defaults below.
// The options never change the bytes produced for a value; they only decide
// whether it is accepted.
type MarshalOptions struct {
	// Planner selects the plan cache. Nil uses the package default.
	Planner *Planner

	// MaxDepth bounds value nesting and type descriptor nesting with the same
	// accounting as UnmarshalOptions.MaxDepth (RFC §10.2.1), so output produced
	// under MaxDepth N is accepted by a decoder with MaxDepth N as far as depth
	// is concerned; the other decoder limits are not enforced when encoding.
	// Raw and Marshaler output counts at the depth where it is embedded.
	// Default 32.
	MaxDepth int
}

func (o MarshalOptions) validate() error {
	if o.MaxDepth < 0 {
		return errors.New("sef: MaxDepth must not be negative")
	}
	return nil
}

func (o MarshalOptions) resolvedMaxDepth() int {
	if o.MaxDepth == 0 {
		return defaultMaxDepth
	}
	return o.MaxDepth
}

// UnmarshalOptions configures decoding. The zero value uses the defaults below.
type UnmarshalOptions struct {
	// Planner selects the plan cache. Nil uses the package default.
	Planner *Planner

	// AliasBytes lets []byte and Raw share the input with capacity limited to
	// their length. Do not reuse the input while retaining decoded bytes.
	AliasBytes bool
	// RejectUnknownKeys makes struct decoding fail on map keys not present
	// in the target struct. The default (false) skips them after validation
	// (RFC §9.1 ignore mode).
	RejectUnknownKeys bool

	// MaxDepth bounds value nesting and type descriptor nesting (RFC §10.2.1).
	// Maps (including structs), typed arrays, unions, and options (Some or
	// None) each add one level; a value head may hold at most MaxDepth option
	// and array descriptor bytes. Default 32.
	MaxDepth int
	// MaxElements bounds the element count of a single array or map. Default 131,072.
	MaxElements int
	// MaxTotalElements bounds the cumulative element count across all containers.
	// Each container also counts as one element. Default twice MaxElements.
	MaxTotalElements int
	// MaxByteLength bounds the byte length of a single string or bytes value.
	// Default 67,108,864 (64 MiB).
	MaxByteLength int
}

var errDecodeTarget = errors.New("sef: decode target must be a non-nil pointer")

const defaultMaxDepth = 32

func (o UnmarshalOptions) validate() error {
	if o.MaxDepth < 0 {
		return errors.New("sef: MaxDepth must not be negative")
	}
	if o.MaxElements < 0 {
		return errors.New("sef: MaxElements must not be negative")
	}
	if o.MaxTotalElements < 0 {
		return errors.New("sef: MaxTotalElements must not be negative")
	}
	if o.MaxByteLength < 0 {
		return errors.New("sef: MaxByteLength must not be negative")
	}
	return nil
}

func (o UnmarshalOptions) resolved() UnmarshalOptions {
	o.Planner = plannerOrDefault(o.Planner)
	if o.MaxDepth == 0 {
		o.MaxDepth = defaultMaxDepth
	}
	if o.MaxElements == 0 {
		o.MaxElements = 131072
	}
	if o.MaxTotalElements == 0 {
		if o.MaxElements > math.MaxInt/2 {
			o.MaxTotalElements = math.MaxInt
		} else {
			o.MaxTotalElements = 2 * o.MaxElements
		}
	}
	if o.MaxByteLength == 0 {
		o.MaxByteLength = 64 << 20
	}

	return o
}

// EncodeError reports a value or Go type that cannot be encoded as SEF.
type EncodeError struct {
	Message string
}

func (e *EncodeError) Error() string {
	return e.Message
}

func encodeErrorf(format string, args ...any) error {
	return &EncodeError{Message: fmt.Sprintf(format, args...)}
}

// DecodeError reports why an input is not a valid SEF message, and the byte
// offset at which decoding failed.
type DecodeError struct {
	Offset  int
	Message string
}

func (e *DecodeError) Error() string {
	return fmt.Sprintf("sef: invalid input at offset %d: %s", e.Offset, e.Message)
}

// Marshal encodes v as a SEF message using default MarshalOptions.
func Marshal(v any) ([]byte, error) {
	return MarshalOptions{}.Marshal(v)
}

// Marshal encodes v as a SEF message, rejecting values that nest deeper than
// MaxDepth.
func (o MarshalOptions) Marshal(v any) ([]byte, error) {
	if err := o.validate(); err != nil {
		return nil, err
	}
	if out, ok, err := appendScalar(nil, v); ok {
		return out, err
	}
	if v == nil {
		return nil, encodeErrorf("sef: cannot encode nil: absence must be a typed nil pointer (option)")
	}

	e := getEncodeState()
	defer putEncodeState(e)
	e.planner = plannerOrDefault(o.Planner)
	e.maxDepth = o.resolvedMaxDepth()

	if err := encodeValue(e, reflect.ValueOf(v)); err != nil {
		return nil, err
	}

	return slices.Clone(e.buf), nil
}

// MarshalAppend appends the SEF encoding of v to dst using default
// MarshalOptions.
func MarshalAppend(dst []byte, v any) ([]byte, error) {
	return MarshalOptions{}.MarshalAppend(dst, v)
}

// MarshalAppend appends the SEF encoding of v to dst and returns the extended
// slice. On error it returns dst with its original length and content; as with
// append, bytes beyond len(dst) but within its capacity may have been modified.
func (o MarshalOptions) MarshalAppend(dst []byte, v any) ([]byte, error) {
	if err := o.validate(); err != nil {
		return dst, err
	}
	if out, ok, err := appendScalar(dst, v); ok {
		return out, err
	}
	if v == nil {
		return dst, encodeErrorf("sef: cannot encode nil: absence must be a typed nil pointer (option)")
	}

	e := getEncodeState()
	e.planner = plannerOrDefault(o.Planner)
	e.maxDepth = o.resolvedMaxDepth()

	scratch := e.buf
	e.buf = dst
	err := encodeValue(e, reflect.ValueOf(v))
	out := e.buf
	e.buf = scratch
	putEncodeState(e)
	if err != nil {
		return dst, err
	}

	return out, nil
}

// Unmarshal decodes a SEF message into v, which must be a non-nil pointer,
// using default UnmarshalOptions. The target is written only if the whole
// message is valid; a rejected message leaves *v untouched.
func Unmarshal(data []byte, v any) error {
	return UnmarshalOptions{}.Unmarshal(data, v)
}

// Unmarshal writes to the non-nil pointer v only after the entire message passes validation.
func (o UnmarshalOptions) Unmarshal(data []byte, v any) error {
	if err := o.validate(); err != nil {
		return err
	}
	if ok, err := o.unmarshalScalar(data, v); ok {
		return err
	}

	return o.unmarshalPlanned(data, v)
}

// Keep the pool defer off the stack-only scalar path.
func (o UnmarshalOptions) unmarshalPlanned(data []byte, v any) error {
	target := reflect.ValueOf(v)
	if target.Kind() != reflect.Pointer || target.IsNil() {
		return errDecodeTarget
	}

	d := getDecodeState(data, o.resolved())
	defer putDecodeState(d)
	if len(data) == 0 {
		return d.errorf("empty input")
	}

	decoded := reflect.New(target.Type().Elem()).Elem()
	if err := d.options.Planner.decodePlanFor(decoded.Type()).full.value(d, decoded); err != nil {
		return err
	}
	if err := d.finishValue(); err != nil {
		return err
	}

	target.Elem().Set(decoded)
	return nil
}

// Validate checks that data is a well-formed SEF message under default
// UnmarshalOptions, performing full structural validation without
// materializing values.
func Validate(data []byte) error {
	return UnmarshalOptions{}.Validate(data)
}

// Validate checks one complete message against the decoding limits without materializing values.
func (o UnmarshalOptions) Validate(data []byte) error {
	if err := o.validate(); err != nil {
		return err
	}

	return (&decodeState{data: data, options: o.resolved()}).validateMessage()
}
