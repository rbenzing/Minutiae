package chat

import "github.com/rbenzing/minutiae/internal/parse"

const (
	maxCached      = 1024    // values a Cache keeps
	maxCachedBytes = 8 << 20 // and about what they hold
)

// Cache keeps what was read for the rows of one job, such as the conversation of its messages. The zero Cache is empty.
type Cache[T any] struct {
	in    *parse.Input
	m     map[string]T
	bytes int
}

// Get is the value kept under key for the job whose input is in.
func (c *Cache[T]) Get(in *parse.Input, key string) (v T, ok bool) {
	if c.in != in {
		c.in, c.m, c.bytes = in, nil, 0
	}
	v, ok = c.m[key]
	return v, ok
}

// Put keeps v, which holds about size bytes, for the job of the last Get. It forgets the others when they are too many.
func (c *Cache[T]) Put(key string, v T, size int) {
	size += len(key)
	if c.m == nil || len(c.m) >= maxCached || c.bytes+size > maxCachedBytes {
		c.m, c.bytes = map[string]T{}, 0
	}
	c.m[key] = v
	c.bytes += size
}
