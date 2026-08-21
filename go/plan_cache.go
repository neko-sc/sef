package sef

import (
	"reflect"
	"slices"
	"sync"
)

// A planCache compiles and caches one plan per Go type. Recursive types
// resolve through building: an in-progress plan is returned by pointer and
// its function fields are read at run time, after the build completed.
// build is passed per call rather than stored to avoid an initialization
// cycle between the cache variable and the build function referencing it.
type planCache[P any] struct {
	cache    sync.Map // reflect.Type -> *P
	mu       sync.Mutex
	building map[reflect.Type]*P
}

func (c *planCache[P]) For(t reflect.Type, build func(*P, reflect.Type)) *P {
	if v, ok := c.cache.Load(t); ok {
		p, valid := v.(*P)
		if !valid {
			panic("sef: plan cache contains an unexpected type")
		}
		return p
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.locked(t, build)
}

func (c *planCache[P]) locked(t reflect.Type, build func(*P, reflect.Type)) *P {
	if v, ok := c.cache.Load(t); ok {
		p, valid := v.(*P)
		if !valid {
			panic("sef: plan cache contains an unexpected type")
		}
		return p
	}
	if p, ok := c.building[t]; ok {
		return p
	}
	if c.building == nil {
		c.building = map[reflect.Type]*P{}
	}
	p := new(P)
	c.building[t] = p
	build(p, t)
	delete(c.building, t)
	c.cache.Store(t, p)
	return p
}

// A boundedPlanCache keeps wire-derived plans separate from plans for program
// types. Its fixed-size FIFO bounds attacker-controlled type retention while
// still reusing common descriptors across any-mode decodes.
type boundedPlanCache[P any] struct {
	capacity int
	mu       sync.Mutex
	cache    map[reflect.Type]*P
	order    []reflect.Type
	building map[reflect.Type]*P
}

func (c *boundedPlanCache[P]) For(t reflect.Type, build func(*P, reflect.Type)) *P {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.locked(t, build)
}

func (c *boundedPlanCache[P]) locked(t reflect.Type, build func(*P, reflect.Type)) *P {
	if p, ok := c.cache[t]; ok {
		return p
	}
	if p, ok := c.building[t]; ok {
		return p
	}
	if c.cache == nil {
		c.cache = make(map[reflect.Type]*P, c.capacity)
		c.building = make(map[reflect.Type]*P)
	}
	p := new(P)
	c.building[t] = p
	build(p, t)
	delete(c.building, t)
	if len(c.order) == c.capacity {
		delete(c.cache, c.order[0])
		c.order = slices.Delete(c.order, 0, 1)
	}
	c.cache[t] = p
	c.order = append(c.order, t)
	return p
}
