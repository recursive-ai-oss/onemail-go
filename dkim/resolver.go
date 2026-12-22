package dkim

import (
	"container/list"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

// Resolver looks up the TXT records of a name, each record's strings joined.
// ErrNameNotFound and ErrNoRecords say that there is no record; any other error
// is taken to be temporary. A *net.Resolver is a Resolver.
type Resolver interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
}

// TTLResolver is a Resolver that also says how long an answer may be kept. The
// duration is negative when unknown.
type TTLResolver interface {
	Resolver
	LookupTXTWithTTL(ctx context.Context, name string) ([]string, time.Duration, error)
}

// Lookup errors.
var (
	ErrNameNotFound = errors.New("dkim: name does not exist")
	ErrNoRecords    = errors.New("dkim: name has no TXT record")
	ErrDNS          = errors.New("dkim: DNS lookup failed")
)

func lookupTTL(ctx context.Context, r Resolver, name string) ([]string, time.Duration, error) {
	if t, ok := r.(TTLResolver); ok {
		return t.LookupTXTWithTTL(ctx, name)
	}
	records, err := r.LookupTXT(ctx, name)
	return records, -1, err
}

func nameKey(name string) string { return lower(strings.TrimSuffix(name, ".")) }

// Table is a Resolver over records held in memory, for tests and for keys known
// in advance. Names compare ignoring ASCII case and a trailing dot. It is safe
// for concurrent use.
type Table struct {
	mu      sync.Mutex
	records map[string]tableEntry
	lookups int
}

type tableEntry struct {
	records []string
	err     error
}

// NewTable returns an empty table: every name is not found.
func NewTable() *Table { return &Table{records: map[string]tableEntry{}} }

// Add sets the records of a name, replacing any.
func (t *Table) Add(name string, records ...string) {
	t.set(name, tableEntry{slices.Clone(records), nil})
}

// Fail makes lookups of a name return err.
func (t *Table) Fail(name string, err error) { t.set(name, tableEntry{nil, err}) }

func (t *Table) set(name string, e tableEntry) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.records[nameKey(name)] = e
}

// Lookups returns the number of lookups made.
func (t *Table) Lookups() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.lookups
}

// LookupTXT implements Resolver.
func (t *Table) LookupTXT(ctx context.Context, name string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.lookups++
	e, ok := t.records[nameKey(name)]
	if !ok {
		return nil, ErrNameNotFound
	}
	return slices.Clone(e.records), e.err
}

// Cache is a Resolver that keeps another's answers. It is safe for concurrent
// use; concurrent first lookups of a name may each reach the inner resolver.
type Cache struct {
	inner      Resolver
	maxEntries int
	maxTTL     time.Duration
	defaultTTL time.Duration
	negative   time.Duration
	now        func() time.Time

	mu      sync.Mutex
	entries map[string]*list.Element
	order   list.List // oldest first
}

type cacheEntry struct {
	name    string
	records []string
	err     error
	expires time.Time
}

// CacheOption configures a Cache. A zero value keeps the default.
type CacheOption func(*Cache)

// WithMaxEntries sets how many names are kept. Default 1,024; negative removes
// the limit.
func WithMaxEntries(n int) CacheOption {
	return func(c *Cache) {
		if n != 0 {
			c.maxEntries = n
		}
	}
}

func durationOption(field func(*Cache) *time.Duration, d time.Duration) CacheOption {
	return func(c *Cache) {
		if d != 0 {
			*field(c) = d
		}
	}
}

// WithMaxTTL caps how long an answer is kept. Default 1 hour.
func WithMaxTTL(d time.Duration) CacheOption {
	return durationOption(func(c *Cache) *time.Duration { return &c.maxTTL }, d)
}

// WithDefaultTTL is how long an answer without a time to live is kept. Default 5
// minutes.
func WithDefaultTTL(d time.Duration) CacheOption {
	return durationOption(func(c *Cache) *time.Duration { return &c.defaultTTL }, d)
}

// WithNegativeTTL caps how long a missing name or record is kept. Default 1
// minute; negative keeps none.
func WithNegativeTTL(d time.Duration) CacheOption {
	return durationOption(func(c *Cache) *time.Duration { return &c.negative }, d)
}

// WithCacheClock sets the clock. Default time.Now.
func WithCacheClock(now func() time.Time) CacheOption { return func(c *Cache) { c.now = now } }

// NewCache returns a cache over inner. Temporary failures and answers with a
// time to live of zero are not kept.
func NewCache(inner Resolver, opts ...CacheOption) *Cache {
	c := &Cache{inner: inner, maxEntries: 1024, maxTTL: time.Hour, defaultTTL: 5 * time.Minute,
		negative: time.Minute, now: time.Now, entries: map[string]*list.Element{}}
	for _, o := range opts {
		o(c)
	}
	return c
}

// Len returns the number of names kept.
func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Clear forgets every answer.
func (c *Cache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
	c.order.Init()
}

// LookupTXT implements Resolver.
func (c *Cache) LookupTXT(ctx context.Context, name string) ([]string, error) {
	records, _, err := c.LookupTXTWithTTL(ctx, name)
	return records, err
}

// LookupTXTWithTTL implements TTLResolver; the duration is what is left.
func (c *Cache) LookupTXTWithTTL(ctx context.Context, name string) ([]string, time.Duration, error) {
	key := nameKey(name)
	c.mu.Lock()
	if el := c.entries[key]; el != nil {
		e := el.Value.(*cacheEntry)
		if left := e.expires.Sub(c.now()); left > 0 {
			c.mu.Unlock()
			return slices.Clone(e.records), left, e.err
		}
		c.remove(el)
	}
	c.mu.Unlock()
	records, ttl, err := lookupTTL(ctx, c.inner, name)
	keep := ttl
	switch {
	case err == nil:
		if ttl < 0 {
			keep = c.defaultTTL
		}
		keep = min(keep, c.maxTTL)
	case isNotFound(err):
		if ttl < 0 || ttl > c.negative {
			keep = c.negative
		}
	default:
		keep = 0
	}
	if keep > 0 {
		c.store(&cacheEntry{key, slices.Clone(records), err, c.now().Add(keep)})
	}
	return records, ttl, err
}

func (c *Cache) remove(el *list.Element) {
	delete(c.entries, el.Value.(*cacheEntry).name)
	c.order.Remove(el)
}

// store adds an entry; expired ones make room first, then the oldest.
func (c *Cache) store(e *cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el := c.entries[e.name]; el != nil {
		c.remove(el)
	}
	if c.maxEntries > 0 && len(c.entries) >= c.maxEntries {
		now := c.now()
		for el := c.order.Front(); el != nil; {
			next := el.Next()
			if !el.Value.(*cacheEntry).expires.After(now) {
				c.remove(el)
			}
			el = next
		}
		for len(c.entries) >= c.maxEntries {
			c.remove(c.order.Front())
		}
	}
	c.entries[e.name] = c.order.PushBack(e)
}
