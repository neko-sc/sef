package sef

import (
	"reflect"
	"sync"
	"unicode/utf8"
)

// Union is the dynamic representation of a SEF union value: a variant name
// paired with one value.
type Union struct {
	Variant string
	Value   any
}

// UnionVariant declares one variant in a typed union registration.
type UnionVariant struct {
	name string
	typ  reflect.Type
}

// Variant declares a union variant: name is the wire variant name, and T is
// the concrete Go type assigned to the registered interface.
func Variant[T any](name string) UnionVariant {
	return UnionVariant{name: name, typ: reflect.TypeFor[T]()}
}

// RegisterUnion registers the variant set for non-empty interface type I.
// It panics on invalid registration and must be called before the first
// Marshal, Unmarshal, CompileEncoder, or CompileDecoder involving I.
// Package-level MustCompileEncoder and MustCompileDecoder initializers run
// before init, so register first and compile afterwards in the same init.
func RegisterUnion[I any](variants ...UnionVariant) {
	interfaceType := reflect.TypeFor[I]()
	if interfaceType.Kind() != reflect.Interface || interfaceType.NumMethod() == 0 {
		panic("sef: RegisterUnion requires a non-empty interface type")
	}
	if len(variants) == 0 {
		panic("sef: RegisterUnion requires at least one variant for " + interfaceType.String())
	}

	spec := &unionSpec{
		byName: make(map[string]unionVariantSpec, len(variants)),
		byType: make(map[reflect.Type]unionVariantSpec, len(variants)),
	}
	for _, variant := range variants {
		if variant.name == "" {
			panic("sef: RegisterUnion variant name must not be empty")
		}
		if !utf8.ValidString(variant.name) {
			panic("sef: RegisterUnion variant name is not well-formed UTF-8")
		}
		if variant.typ == nil {
			panic("sef: RegisterUnion variant has no concrete type")
		}
		if variant.typ.Kind() == reflect.Interface {
			panic("sef: RegisterUnion variant type " + variant.typ.String() + " must not be an interface")
		}
		if !variant.typ.AssignableTo(interfaceType) {
			panic("sef: RegisterUnion variant type " + variant.typ.String() + " is not assignable to " + interfaceType.String())
		}
		if _, exists := spec.byName[variant.name]; exists {
			panic("sef: RegisterUnion duplicate variant name " + variant.name)
		}
		if _, exists := spec.byType[variant.typ]; exists {
			panic("sef: RegisterUnion duplicate variant type " + variant.typ.String())
		}

		entry := unionVariantSpec{
			typ:         variant.typ,
			encodedName: append(appendVLQ(nil, uint64(len(variant.name))), variant.name...),
		}
		spec.byName[variant.name] = entry
		spec.byType[variant.typ] = entry
	}

	unionRegistry.mu.Lock()
	defer unionRegistry.mu.Unlock()

	if entry, exists := unionRegistry.entries[interfaceType]; exists {
		if entry.spec == nil {
			panic("sef: RegisterUnion for " + interfaceType.String() + " after first use")
		}
		panic("sef: RegisterUnion called more than once for " + interfaceType.String())
	}
	unionRegistry.entries[interfaceType] = unionRegistryEntry{spec: spec}
}

type unionVariantSpec struct {
	typ         reflect.Type
	encodedName []byte
}

type unionSpec struct {
	byName map[string]unionVariantSpec
	byType map[reflect.Type]unionVariantSpec
}

type unionRegistryEntry struct {
	spec *unionSpec
}

var unionRegistry = struct {
	mu      sync.Mutex
	entries map[reflect.Type]unionRegistryEntry
}{entries: make(map[reflect.Type]unionRegistryEntry)}

func unionSpecFor(interfaceType reflect.Type) *unionSpec {
	unionRegistry.mu.Lock()
	defer unionRegistry.mu.Unlock()

	if entry, exists := unionRegistry.entries[interfaceType]; exists {
		return entry.spec
	}
	unionRegistry.entries[interfaceType] = unionRegistryEntry{}
	return nil
}

func (planner *Planner) unionVariantEncodePlan(variant unionVariantSpec) (*encodePlan, bool) {
	if variant.typ.Kind() == reflect.Pointer {
		return planner.encodePlanLocked(variant.typ.Elem()), true
	}
	return planner.encodePlanLocked(variant.typ), false
}

func unionVariantDecodePlan(variant unionVariantSpec, planFor decodePlanForFunc) (*decodePlan, bool) {
	if variant.typ.Kind() == reflect.Pointer {
		return planFor(variant.typ.Elem()), true
	}
	return planFor(variant.typ), false
}
