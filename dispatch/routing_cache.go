package dispatch

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/otuschhoff/okuri/domain"
)

const (
	defaultRoutingCacheTTL = 5 * time.Minute
	routingLoadTimeout     = 10 * time.Second
	maxRoutingCacheEntries = 256
)

// RoutingReader is the minimal consumer-side interface for loading forwarder routing and zone costs.
type RoutingReader interface {
	ListForwarderRouting(ctx context.Context, company, countryISO string) ([]domain.ForwarderRouting, error)
	ListForwarderZoneCosts(ctx context.Context, zoneID int, serviceType string) ([]domain.ForwarderZoneCost, error)
}

type ttlEntry[T any] struct {
	val       T
	expiresAt time.Time
}

type ttlCache[T any] struct {
	ttl time.Duration
	now func() time.Time
	sf  singleflight.Group

	mu      sync.Mutex
	entries map[string]ttlEntry[T]
}

func newTTLCache[T any](ttl time.Duration, now func() time.Time) *ttlCache[T] {
	return &ttlCache[T]{
		ttl:     ttl,
		now:     now,
		entries: make(map[string]ttlEntry[T]),
	}
}

//nolint:ireturn // generic cache returns concrete type parameter T.
func (tc *ttlCache[T]) getOrLoad(ctx context.Context, key string, loader func(ctx context.Context) (T, error)) (T, error) {
	now := tc.now().UTC()
	tc.mu.Lock()
	if hit, ok := tc.entries[key]; ok && now.Before(hit.expiresAt) {
		tc.mu.Unlock()
		return hit.val, nil
	}
	tc.mu.Unlock()

	v, err, _ := tc.sf.Do(key, func() (any, error) {
		// Detach from a single caller's cancellation while enforcing a hard upper timeout.
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), routingLoadTimeout)
		defer cancel()
		loaded, loadErr := loader(fetchCtx)
		if loadErr != nil {
			var zero T
			return zero, loadErr
		}
		tc.mu.Lock()
		if len(tc.entries) >= maxRoutingCacheEntries {
			for k := range tc.entries {
				delete(tc.entries, k)
				break
			}
		}
		tc.entries[key] = ttlEntry[T]{
			val:       loaded,
			expiresAt: tc.now().UTC().Add(tc.ttl),
		}
		tc.mu.Unlock()
		return loaded, nil
	})
	if err != nil {
		var zero T
		return zero, fmt.Errorf("load cache key %s: %w", key, err)
	}
	typed, ok := v.(T)
	if !ok {
		var zero T
		return zero, fmt.Errorf("unexpected cache value type %T", v)
	}
	return typed, nil
}

func (tc *ttlCache[T]) invalidate(key string) {
	tc.mu.Lock()
	delete(tc.entries, key)
	tc.mu.Unlock()
}

// RoutingCache provides bounded TTL caching and singleflight coalescing for
// bForwarderRouting and bForwarderZoneCost lookups with explicit write-through invalidation.
type RoutingCache struct {
	reader  RoutingReader
	now     func() time.Time
	routing *ttlCache[[]domain.ForwarderRouting]
	costs   *ttlCache[[]domain.ForwarderZoneCost]
}

// NewRoutingCache constructs a [RoutingCache] backed by reader.
func NewRoutingCache(reader RoutingReader, ttl time.Duration, now func() time.Time) *RoutingCache {
	if ttl <= 0 {
		ttl = defaultRoutingCacheTTL
	}
	if now == nil {
		now = time.Now
	}
	return &RoutingCache{
		reader:  reader,
		now:     now,
		routing: newTTLCache[[]domain.ForwarderRouting](ttl, now),
		costs:   newTTLCache[[]domain.ForwarderZoneCost](ttl, now),
	}
}

// ResolveRouting returns all active [domain.ForwarderRouting] rules matching company, countryISO,
// zip, and effective date at, sorted deterministically by specificity (narrowest ZIP span first).
func (c *RoutingCache) ResolveRouting(
	ctx context.Context,
	company string,
	countryISO string,
	zip string,
	at time.Time,
) ([]domain.ForwarderRouting, error) {
	key := routingCacheKey(company, countryISO)
	rules, err := c.routing.getOrLoad(ctx, key, func(fetchCtx context.Context) ([]domain.ForwarderRouting, error) {
		res, loadErr := c.reader.ListForwarderRouting(fetchCtx, company, countryISO)
		if loadErr != nil {
			return nil, fmt.Errorf("list forwarder routing: %w", loadErr)
		}
		return res, nil
	})
	if err != nil {
		return nil, err
	}
	if at.IsZero() {
		at = c.now().UTC()
	}

	matched := make([]domain.ForwarderRouting, 0, len(rules))
	for _, r := range rules {
		if r.IsValidOn(at) && r.MatchesZip(zip) {
			matched = append(matched, r)
		}
	}
	slices.SortFunc(matched, compareRoutingSpecificity)
	return matched, nil
}

// ResolveZoneCost finds the matching tariff tier for zoneID, serviceType, value, and distance
// and returns the total fixed-point price (Price + PriceAdd).
func (c *RoutingCache) ResolveZoneCost(
	ctx context.Context,
	zoneID int,
	serviceType string,
	value domain.Decimal,
	distance domain.Decimal,
) (domain.ForwarderZoneCost, domain.Decimal, error) {
	key := costCacheKey(zoneID, serviceType)
	tiers, err := c.costs.getOrLoad(ctx, key, func(fetchCtx context.Context) ([]domain.ForwarderZoneCost, error) {
		res, loadErr := c.reader.ListForwarderZoneCosts(fetchCtx, zoneID, serviceType)
		if loadErr != nil {
			return nil, fmt.Errorf("list forwarder zone costs: %w", loadErr)
		}
		return res, nil
	})
	if err != nil {
		return domain.ForwarderZoneCost{}, domain.Decimal{}, err
	}

	for _, tier := range tiers {
		if !inDecimalRange(value, tier.ValueFrom, tier.ValueTo) {
			continue
		}
		if !inDecimalRange(distance, tier.DistanceFrom, tier.DistanceTo) {
			continue
		}
		total, addErr := tier.Price.Add(tier.PriceAdd)
		if addErr != nil {
			return domain.ForwarderZoneCost{}, domain.Decimal{}, fmt.Errorf("sum zone cost: %w", addErr)
		}
		return tier, total, nil
	}
	return domain.ForwarderZoneCost{}, domain.Decimal{}, domain.ErrNotFound
}

// InvalidateRouting evicts cached routing rules for company and countryISO.
func (c *RoutingCache) InvalidateRouting(company, countryISO string) {
	c.routing.invalidate(routingCacheKey(company, countryISO))
}

// InvalidateZoneCost evicts cached tariff tiers for zoneID and serviceType.
func (c *RoutingCache) InvalidateZoneCost(zoneID int, serviceType string) {
	c.costs.invalidate(costCacheKey(zoneID, serviceType))
}

func routingCacheKey(company, countryISO string) string {
	return strings.ToUpper(strings.TrimSpace(company)) + "|" + strings.ToUpper(strings.TrimSpace(countryISO))
}

func costCacheKey(zoneID int, serviceType string) string {
	return strconv.Itoa(zoneID) + "|" + strings.ToUpper(strings.TrimSpace(serviceType))
}

func inDecimalRange(val, low, high domain.Decimal) bool {
	if val.Cmp(low) < 0 {
		return false
	}
	if !high.IsZero() && val.Cmp(high) > 0 {
		return false
	}
	return true
}

func compareRoutingSpecificity(a, b domain.ForwarderRouting) int {
	// Prefer rules with explicit ZIP bounds over wildcard rules.
	aBounded := zipBoundScore(a.ZipFrom, a.ZipTo)
	bBounded := zipBoundScore(b.ZipFrom, b.ZipTo)
	if aBounded != bBounded {
		return bBounded - aBounded
	}
	// Higher ZipFrom is more specific when both match the same ZIP.
	if c := strings.Compare(strings.TrimSpace(b.ZipFrom), strings.TrimSpace(a.ZipFrom)); c != 0 {
		return c
	}
	if c := strings.Compare(strings.TrimSpace(a.ZipTo), strings.TrimSpace(b.ZipTo)); c != 0 {
		return c
	}
	if c := strings.Compare(a.Forwarder, b.Forwarder); c != 0 {
		return c
	}
	return strings.Compare(a.GUID, b.GUID)
}

func zipBoundScore(from, to string) int {
	score := 0
	if strings.TrimSpace(from) != "" {
		score++
	}
	if strings.TrimSpace(to) != "" {
		score++
	}
	return score
}
