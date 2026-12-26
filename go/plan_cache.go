package sef

import (
	"reflect"
	"sync"
)

// planCache resolves recursion through unfinished plans whose functions are read only at run time.
type planCache[P any] struct {
	cache sync.Map // reflect.Type -> *P

	mu       sync.Mutex
	building map[reflect.Type]*P
}

func cachedPlan[P any](value any, ok bool) *P {
	if !ok {
		return nil
	}

	p, valid := value.(*P)
	if !valid {
		panic("sef: plan cache contains an unexpected type")
	}
	return p
}

func (c *planCache[P]) For(t reflect.Type, build func(*P, reflect.Type), failed func(*P) bool) *P {
	if p := cachedPlan[P](c.cache.Load(t)); p != nil {
		return p
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	plan := c.locked(t, build)

	// Publish only complete plans: siblings built against failed ancestors need to be rebuilt independently.
	aborted := false
	for _, p := range c.building {
		if failed(p) {
			aborted = true
			break
		}
	}

	for typ, p := range c.building {
		if !aborted || typ == t || failed(p) {
			c.cache.Store(typ, p)
		}
	}
	clear(c.building)

	return plan
}

func (c *planCache[P]) locked(t reflect.Type, build func(*P, reflect.Type)) *P {
	if p := cachedPlan[P](c.cache.Load(t)); p != nil {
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
	return p
}

// boundedPlanCache limits attacker-controlled wire types with a FIFO separate from the Go type cache.
type boundedPlanCache[P any] struct {
	capacity int

	mu       sync.Mutex
	cache    map[reflect.Type]*P
	order    []reflect.Type
	next     int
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
		if c.capacity <= 0 {
			c.capacity = maxDynamicDecodePlans
		}
		c.cache = make(map[reflect.Type]*P)
		c.building = make(map[reflect.Type]*P)
	}

	p := new(P)
	c.building[t] = p
	build(p, t)
	delete(c.building, t)

	if len(c.order) == c.capacity {
		delete(c.cache, c.order[c.next])
		c.order[c.next] = t
		c.next = (c.next + 1) % c.capacity
	} else {
		c.order = append(c.order, t)
	}
	c.cache[t] = p
	return p
}
