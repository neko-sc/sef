package sef

import (
	"errors"
	"reflect"
	"slices"
	"sync"
	"unsafe"
)

// PlannerOptions sets the cache limits for a new Planner.
type PlannerOptions struct {
	// MaxDynamicDecodePlans limits cached plans derived from wire types when
	// decoding into any. Zero selects 64. Negative values are invalid.
	MaxDynamicDecodePlans int
}

// Planner owns the caches for Go types and dynamic wire types. Its zero
// value is ready for concurrent use. Do not copy a Planner after first use.
type Planner struct {
	descriptors        sync.Map // reflect.Type -> []byte
	encodePlans        planCache[encodePlan]
	decodePlans        planCache[decodePlan]
	dynamicDecodePlans boundedPlanCache[decodePlan]
}

// NewPlanner creates a planner with its own caches.
func NewPlanner(options PlannerOptions) (*Planner, error) {
	if options.MaxDynamicDecodePlans < 0 {
		return nil, errors.New("sef: MaxDynamicDecodePlans must not be negative")
	}

	return &Planner{dynamicDecodePlans: boundedPlanCache[decodePlan]{capacity: options.MaxDynamicDecodePlans}}, nil
}

var defaultPlanner Planner

func plannerOrDefault(p *Planner) *Planner {
	if p == nil {
		return &defaultPlanner
	}
	return p
}

// Compilation must check even recursive types hidden behind absent options or empty containers.
func validateCompiledType(root, hook reflect.Type, planError func(reflect.Type) error) error {
	visited := make(map[reflect.Type]struct{})
	var visit func(reflect.Type) error
	visit = func(t reflect.Type) error {
		if _, seen := visited[t]; seen {
			return nil
		}

		visited[t] = struct{}{}
		if err := planError(t); err != nil {
			return err
		}

		switch t {
		case rawType, unionGoType, timeType, bytesKeyType:
			return nil
		}

		if t.Kind() == reflect.Interface {
			if t.NumMethod() == 0 {
				return nil
			}

			// Registered pointer variants encode the pointee without an option descriptor.
			for typ := range unionSpecFor(t).byType {
				if typ.Kind() == reflect.Pointer {
					typ = typ.Elem()
				}
				if err := visit(typ); err != nil {
					return err
				}
			}
			return nil
		}

		if t.Implements(hook) || (t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(hook)) {
			return nil
		}

		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array:
			return visit(t.Elem())
		case reflect.Map:
			if err := visit(t.Key()); err != nil {
				return err
			}
			return visit(t.Elem())
		case reflect.Struct:
			fields, err := structFields(t)
			if err != nil {
				return err
			}
			for _, field := range fields {
				if err := visit(field.steps[len(field.steps)-1].typ); err != nil {
					return err
				}
			}
		default:
		}
		return nil
	}

	return visit(root)
}

// Encoder is a compiled, concurrency-safe encoder for T.
type Encoder[T any] struct {
	planner  *Planner
	plan     *encodePlan
	maxDepth int
}

// CompileEncoder prepares an encoder for T itself, not option(T). To
// encode a top-level option, use CompileEncoder[*T]. All reachable types are
// validated eagerly, including targets of pointers, slices, maps, and
// registered union variants that Marshal accepts lazily when nil or empty.
func CompileEncoder[T any](options MarshalOptions) (*Encoder[T], error) {
	if err := options.validate(); err != nil {
		return nil, err
	}

	planner := plannerOrDefault(options.Planner)
	root := reflect.TypeFor[T]()
	if err := validateCompiledType(root, marshalerType, func(t reflect.Type) error {
		return planner.encodePlanFor(t).err
	}); err != nil {
		return nil, err
	}

	return &Encoder[T]{
		planner:  planner,
		plan:     planner.encodePlanFor(root),
		maxDepth: options.resolvedMaxDepth(),
	}, nil
}

// MustCompileEncoder is like CompileEncoder but panics on error.
func MustCompileEncoder[T any](options MarshalOptions) *Encoder[T] {
	encoder, err := CompileEncoder[T](options)
	if err != nil {
		panic(err)
	}
	return encoder
}

func (e *Encoder[T]) encode(state *encodeState, v *T) error {
	if v == nil {
		return encodeErrorf("sef: encode source must be a non-nil pointer")
	}

	state.planner = e.planner
	state.maxDepth = e.maxDepth
	if e.plan.full.at != nil {
		return e.plan.full.at(state, unsafe.Pointer(v))
	}
	return e.plan.full.value(state, reflect.ValueOf(v).Elem())
}

// Marshal encodes *v. A nil v returns an EncodeError.
func (e *Encoder[T]) Marshal(v *T) ([]byte, error) {
	state := getEncodeState()
	defer putEncodeState(state)

	if err := e.encode(state, v); err != nil {
		return nil, err
	}

	return slices.Clone(state.buf), nil
}

// MarshalAppend appends the encoding of *v to dst, returning dst on error.
func (e *Encoder[T]) MarshalAppend(dst []byte, v *T) ([]byte, error) {
	state := getEncodeState()
	scratch := state.buf
	state.buf = dst

	err := e.encode(state, v)
	out := state.buf
	state.buf = scratch
	putEncodeState(state)
	if err != nil {
		return dst, err
	}

	return out, nil
}

// Decoder is a compiled, concurrency-safe decoder for T.
type Decoder[T any] struct {
	options UnmarshalOptions
	plan    *decodePlan
}

// CompileDecoder prepares a decoder for T. All reachable types are validated
// eagerly, including targets of pointers, slices, maps, and registered union
// variants that Unmarshal accepts lazily when nil or empty.
func CompileDecoder[T any](options UnmarshalOptions) (*Decoder[T], error) {
	if err := options.validate(); err != nil {
		return nil, err
	}

	options = options.resolved()
	root := reflect.TypeFor[T]()
	if err := validateCompiledType(root, unmarshalerType, func(t reflect.Type) error {
		return options.Planner.decodePlanFor(t).err
	}); err != nil {
		return nil, err
	}

	return &Decoder[T]{options: options, plan: options.Planner.decodePlanFor(root)}, nil
}

// MustCompileDecoder is like CompileDecoder but panics on error.
func MustCompileDecoder[T any](options UnmarshalOptions) *Decoder[T] {
	decoder, err := CompileDecoder[T](options)
	if err != nil {
		panic(err)
	}
	return decoder
}

// Unmarshal decodes one complete value, leaving *dst untouched on error.
func (d *Decoder[T]) Unmarshal(data []byte, dst *T) error {
	if dst == nil {
		return errDecodeTarget
	}

	state := getDecodeState(data, d.options)
	defer putDecodeState(state)
	if len(data) == 0 {
		return state.errorf("empty input")
	}

	var decoded T
	if err := d.plan.full.at(state, unsafe.Pointer(&decoded)); err != nil {
		return err
	}
	if err := state.finishValue(); err != nil {
		return err
	}

	*dst = decoded
	return nil
}
