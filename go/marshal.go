package sef

// Marshaler is implemented by types that provide their own SEF encoding.
type Marshaler interface {
	// MarshalSEF returns exactly one complete canonical SEF value. The encoder
	// validates the result and rejects invalid output, counting its depth at
	// the embedding position against MarshalOptions.MaxDepth.
	MarshalSEF() ([]byte, error)
}

// Unmarshaler is implemented by types that decode their own SEF value.
type Unmarshaler interface {
	// UnmarshalSEF receives the exact sub-slice holding one complete value. The
	// data aliases the caller's input and must be copied if retained.
	UnmarshalSEF(data []byte) error
}
