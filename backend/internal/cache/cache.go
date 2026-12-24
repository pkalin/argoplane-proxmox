// Package cache keeps what was read from a data source for a short time and lets
// identical reads that run at the same time share one call.
package cache

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// Cache holds values of successful reads. A nil Cache reads every time.
type Cache struct {
	ttl time.Duration
	// timeout is the deadline of a shared call.
	timeout time.Duration
	// maxSize bounds the sizes of the kept values together.
	maxSize int
	now     func() time.Time

	mu      sync.Mutex
	items   map[string]item
	size    int
	running map[string]*call
}

type item struct {
	value   any
	size    int
	expires time.Time
}

// call is a read in progress. value and err are set before done is closed.
type call struct {
	done  chan struct{}
	value any
	err   error
}

// New returns a Cache, or nil when ttl is zero.
func New(ttl, timeout time.Duration, maxSize int) *Cache {
	if ttl <= 0 {
		return nil
	}
	return &Cache{ttl: ttl, timeout: timeout, maxSize: maxSize, now: time.Now,
		items: map[string]item{}, running: map[string]*call{}}
}

type hitsKey struct{}

// Counting returns a context that counts the reads answered without a call of
// their own, and a function that tells how many there were.
func Counting(ctx context.Context) (context.Context, func() int) {
	n := new(atomic.Int64)
	return context.WithValue(ctx, hitsKey{}, n), func() int { return int(n.Load()) }
}

func hit(ctx context.Context) {
	if n, ok := ctx.Value(hitsKey{}).(*atomic.Int64); ok {
		n.Add(1)
	}
}

// Get returns the value of key, from the cache or from load, which also tells
// the size of the value. Errors are not kept. load runs with its own deadline
// and the values of the context that started it, so a caller who leaves does not
// fail the others waiting for it. The value is shared: callers must not change it.
func Get[T any](ctx context.Context, c *Cache, key string, load func(context.Context) (T, int, error)) (T, error) {
	var zero T
	if c == nil {
		v, _, err := load(ctx)
		return v, err
	}
	c.mu.Lock()
	if it, ok := c.items[key]; ok && c.now().Before(it.expires) {
		c.mu.Unlock()
		hit(ctx)
		return it.value.(T), nil
	}
	running, shared := c.running[key]
	if !shared {
		running = &call{done: make(chan struct{})}
		c.running[key] = running
		go func() {
			own, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
			defer cancel()
			v, size, err := load(own)
			c.mu.Lock()
			defer c.mu.Unlock()
			running.value, running.err = v, err
			delete(c.running, key)
			if err == nil {
				c.keep(key, item{value: v, size: max(size, 1), expires: c.now().Add(c.ttl)})
			}
			close(running.done)
		}()
	}
	c.mu.Unlock()

	select {
	case <-running.done:
	case <-ctx.Done():
		return zero, ctx.Err()
	}
	if shared {
		hit(ctx)
	}
	if running.err != nil {
		return zero, running.err
	}
	return running.value.(T), nil
}

// keep stores an item after making room: expired items go first, then any.
func (c *Cache) keep(key string, it item) {
	c.drop(key)
	if it.size > c.maxSize {
		return
	}
	if c.size+it.size > c.maxSize {
		now := c.now()
		for k, old := range c.items {
			if !now.Before(old.expires) {
				c.drop(k)
			}
		}
	}
	for k := range c.items {
		if c.size+it.size <= c.maxSize {
			break
		}
		c.drop(k)
	}
	c.items[key] = it
	c.size += it.size
}

func (c *Cache) drop(key string) {
	if old, ok := c.items[key]; ok {
		c.size -= old.size
		delete(c.items, key)
	}
}
