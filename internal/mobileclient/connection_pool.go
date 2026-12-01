package mobileclient

import (
	"errors"
	"slices"

	"shioji/internal/app"
)

// ErrConnectionLimitReached indicates that every active connection in the pool
// is currently protected from eviction, so another device cannot be admitted
// without raising the connection limit or closing an active view.
var ErrConnectionLimitReached = errors.New("已达到同时连接设备上限，请先关闭其他页面或在设置中调高上限")

// ConnectionPool tracks the active device IDs kept connected concurrently on
// mobile clients using LRU eviction ordered by tiered protection priority.
//
// In active, index 0 is the least-recently-used device and the last element is
// the most-recently-used device.
type ConnectionPool struct {
	limit  int
	active []string
}

// NewConnectionPool returns a pool clamped to the allowed mobile connection bounds.
func NewConnectionPool(limit int) *ConnectionPool {
	return &ConnectionPool{limit: clampConnectionLimit(limit)}
}

func clampConnectionLimit(limit int) int {
	if limit < app.MinMobileMaxConnections || limit > app.MaxMobileMaxConnections {
		return app.DefaultMobileMaxConnections
	}
	return limit
}

func (p *ConnectionPool) Limit() int {
	if p == nil {
		return app.DefaultMobileMaxConnections
	}
	return p.limit
}

func (p *ConnectionPool) Len() int {
	if p == nil {
		return 0
	}
	return len(p.active)
}

func (p *ConnectionPool) Has(id string) bool {
	if p == nil || id == "" {
		return false
	}
	return slices.Contains(p.active, id)
}

// Active returns the connected device IDs ordered from least-recently-used to
// most-recently-used.
func (p *ConnectionPool) Active() []string {
	if p == nil || len(p.active) == 0 {
		return nil
	}
	return slices.Clone(p.active)
}

// MostRecent returns the most-recently-used device ID in the pool, or "".
func (p *ConnectionPool) MostRecent() string {
	if p == nil || len(p.active) == 0 {
		return ""
	}
	return p.active[len(p.active)-1]
}

// Touch moves an already-active device ID to the most-recently-used position.
func (p *ConnectionPool) Touch(id string) bool {
	if p == nil || id == "" {
		return false
	}
	idx := slices.Index(p.active, id)
	if idx < 0 {
		return false
	}
	if idx != len(p.active)-1 {
		p.active = append(append(p.active[:idx], p.active[idx+1:]...), id)
	}
	return true
}

// Remove drops a device ID from the pool if present.
func (p *ConnectionPool) Remove(id string) bool {
	if p == nil || id == "" {
		return false
	}
	idx := slices.Index(p.active, id)
	if idx < 0 {
		return false
	}
	p.active = append(p.active[:idx], p.active[idx+1:]...)
	return true
}

// EvictionCandidates returns all active devices eligible for eviction ordered by
// ascending priority, breaking ties by least-recently-used order.
//
// A negative priority marks a device as hard-protected (never evicted).
func (p *ConnectionPool) EvictionCandidates(priority func(id string) int) []string {
	if p == nil || len(p.active) == 0 {
		return nil
	}
	type candidate struct {
		id       string
		priority int
		lru      int
	}
	candidates := make([]candidate, 0, len(p.active))
	for i, id := range p.active {
		prio := 0
		if priority != nil {
			prio = priority(id)
		}
		if prio < 0 {
			continue
		}
		candidates = append(candidates, candidate{id: id, priority: prio, lru: i})
	}
	slices.SortStableFunc(candidates, func(a, b candidate) int {
		if a.priority != b.priority {
			if a.priority < b.priority {
				return -1
			}
			return 1
		}
		return a.lru - b.lru
	})
	out := make([]string, len(candidates))
	for i, item := range candidates {
		out[i] = item.id
	}
	return out
}

// TryAcquire ensures id is present in the pool at the MRU position. When the
// pool is already at or above its limit, eligible devices are evicted in
// priority + LRU order using the evict callback before admitting id.
//
// If evict returns an error for a candidate, that candidate remains in the pool
// and the next candidate is tried.
func (p *ConnectionPool) TryAcquire(id string, priority func(id string) int, evict func(id string) error) ([]string, error) {
	if p == nil {
		return nil, errors.New("连接池未初始化")
	}
	if id == "" {
		return nil, errors.New("未指定设备")
	}
	if p.Touch(id) {
		return nil, nil
	}
	need := len(p.active) + 1 - p.limit
	if need <= 0 {
		p.active = append(p.active, id)
		return nil, nil
	}
	var evicted []string
	var lastErr error
	for _, candidate := range p.EvictionCandidates(priority) {
		if need <= 0 {
			break
		}
		if evict != nil {
			if err := evict(candidate); err != nil {
				lastErr = err
				continue
			}
		}
		p.Remove(candidate)
		evicted = append(evicted, candidate)
		need--
	}
	if need > 0 {
		if lastErr != nil {
			return evicted, lastErr
		}
		return evicted, ErrConnectionLimitReached
	}
	p.active = append(p.active, id)
	return evicted, nil
}

// SetLimit updates the connection limit and evicts any eligible excess devices
// immediately in priority + LRU order.
func (p *ConnectionPool) SetLimit(limit int, priority func(id string) int, evict func(id string) error) []string {
	if p == nil {
		return nil
	}
	p.limit = clampConnectionLimit(limit)
	return p.Trim(priority, evict)
}

// Trim evicts eligible devices while the pool exceeds its limit.
func (p *ConnectionPool) Trim(priority func(id string) int, evict func(id string) error) []string {
	if p == nil {
		return nil
	}
	need := len(p.active) - p.limit
	if need <= 0 {
		return nil
	}
	var evicted []string
	for _, candidate := range p.EvictionCandidates(priority) {
		if need <= 0 {
			break
		}
		if evict != nil {
			if err := evict(candidate); err != nil {
				continue
			}
		}
		p.Remove(candidate)
		evicted = append(evicted, candidate)
		need--
	}
	return evicted
}

// FillOrder returns up to (limit - len(active)) saved device IDs that are not
// currently in the pool, prioritizing recent usage order followed by saved order.
func (p *ConnectionPool) FillOrder(saved, recent []string) []string {
	if p == nil {
		return nil
	}
	slots := p.limit - len(p.active)
	if slots <= 0 || len(saved) == 0 {
		return nil
	}
	known := make(map[string]struct{}, len(saved))
	for _, id := range saved {
		if id != "" {
			known[id] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(p.active)+slots)
	for _, id := range p.active {
		seen[id] = struct{}{}
	}
	out := make([]string, 0, min(slots, len(known)))
	add := func(id string) {
		if len(out) >= slots || id == "" {
			return
		}
		if _, ok := known[id]; !ok {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, id := range recent {
		add(id)
	}
	for _, id := range saved {
		add(id)
	}
	return out
}

// SnapshotRecent returns a deduplicated MRU-first list of known saved device IDs,
// combining current active pool devices (most recent first), prior recent order,
// and remaining saved devices.
func (p *ConnectionPool) SnapshotRecent(saved, existingRecent []string) []string {
	if len(saved) == 0 {
		return nil
	}
	known := make(map[string]struct{}, len(saved))
	for _, id := range saved {
		if id != "" {
			known[id] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(known))
	out := make([]string, 0, len(known))
	add := func(id string) {
		if id == "" {
			return
		}
		if _, ok := known[id]; !ok {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	if p != nil {
		for i := len(p.active) - 1; i >= 0; i-- {
			add(p.active[i])
		}
	}
	for _, id := range existingRecent {
		add(id)
	}
	for _, id := range saved {
		add(id)
	}
	return out
}
