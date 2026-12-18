// Package guest holds the public, driver-neutral guest access contracts.
//
// It models identity, an explicit switch, zone policy, usage and daily limits.
// It contains no address lists, no DPI or circumvention logic, and it performs
// no network or host mutation. Callers classify destinations and supply stores.
package guest

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
)

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Zone is a caller-supplied destination class. The core never derives it from
// an address, and it never carries a private network list.
type Zone string

const (
	ZoneUnknown Zone = ""
	ZonePublic  Zone = "public"
	ZonePrivate Zone = "private"
	ZoneLocal   Zone = "local"
)

func validZone(z Zone) bool {
	switch z {
	case ZonePublic, ZonePrivate, ZoneLocal:
		return true
	default:
		return false
	}
}

// Guest is a caller-owned record. Machine is an opaque caller identifier; the
// core does not parse it as a MAC, tailnet name or address.
type Guest struct {
	Name    string `json:"name"`
	Machine string `json:"machine,omitempty"`
	Enabled bool   `json:"enabled"`
	DailyMB int64  `json:"daily_mb"`
}

// Validate requires a stable name and a positive daily limit.
func (g Guest) Validate() error {
	if !nameRE.MatchString(g.Name) {
		return fmt.Errorf("guest: invalid name %q", g.Name)
	}
	if g.DailyMB <= 0 {
		return errors.New("guest: daily limit must be positive")
	}
	if g.DailyMB > math.MaxInt64>>20 {
		return errors.New("guest: daily limit too large")
	}
	return nil
}

// Usage is one caller-day accounting record. Day is an opaque bucket key; the
// core does not read the clock or choose a timezone.
type Usage struct {
	Guest string `json:"guest"`
	Day   string `json:"day"`
	Bytes int64  `json:"bytes"`
}

// Validate rejects empty keys and negative counters.
func (u Usage) Validate() error {
	if !nameRE.MatchString(u.Guest) {
		return fmt.Errorf("guest: invalid usage name %q", u.Guest)
	}
	if strings.TrimSpace(u.Day) == "" {
		return errors.New("guest: empty usage day")
	}
	if u.Bytes < 0 {
		return errors.New("guest: negative usage")
	}
	return nil
}

// Store is supply-only. Implementations must return stable, sorted lists.
type Store interface {
	Guests() []Guest
	Upsert(Guest) error
	Remove(name string) error
}

// Memory is an empty process-local guest store. It never writes to the host.
type Memory struct {
	mu     sync.RWMutex
	guests map[string]Guest
}

// NewMemory returns an empty store.
func NewMemory() *Memory {
	return &Memory{guests: map[string]Guest{}}
}

func sortedGuests(items map[string]Guest) []Guest {
	out := make([]Guest, 0, len(items))
	for _, g := range items {
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Guests returns all records in stable order.
func (m *Memory) Guests() []Guest {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return sortedGuests(m.guests)
}

// Upsert validates and stores one guest.
func (m *Memory) Upsert(g Guest) error {
	if err := g.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.guests == nil {
		m.guests = map[string]Guest{}
	}
	m.guests[g.Name] = g
	return nil
}

// Remove deletes one guest. Unknown names are errors, not no-ops.
func (m *Memory) Remove(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.guests[name]; !ok {
		return fmt.Errorf("guest: unknown guest %q", name)
	}
	delete(m.guests, name)
	return nil
}

// UsageStore is supply-only. A missing record reads as zero in the caller's
// bucket; store errors are propagated so a failed read cannot grant access.
type UsageStore interface {
	Read(guest, day string) (Usage, error)
	Add(guest, day string, bytes int64) error
	All() []Usage
}

type usageKey struct {
	guest string
	day   string
}

// UsageMemory is an empty process-local accounting store.
type UsageMemory struct {
	mu    sync.RWMutex
	items map[usageKey]int64
}

// NewUsageMemory returns an empty accounting store.
func NewUsageMemory() *UsageMemory {
	return &UsageMemory{items: map[usageKey]int64{}}
}

func sortedUsage(items map[usageKey]int64) []Usage {
	out := make([]Usage, 0, len(items))
	for k, bytes := range items {
		out = append(out, Usage{Guest: k.guest, Day: k.day, Bytes: bytes})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Guest != out[j].Guest {
			return out[i].Guest < out[j].Guest
		}
		return out[i].Day < out[j].Day
	})
	return out
}

// Read returns the caller bucket; an unknown bucket is a zero record.
func (u *UsageMemory) Read(guest, day string) (Usage, error) {
	if err := (Usage{Guest: guest, Day: day}).Validate(); err != nil {
		return Usage{}, err
	}
	u.mu.RLock()
	defer u.mu.RUnlock()
	return Usage{Guest: guest, Day: day, Bytes: u.items[usageKey{guest: guest, day: day}]}, nil
}

// Add increases one caller bucket.
func (u *UsageMemory) Add(guest, day string, bytes int64) error {
	if err := (Usage{Guest: guest, Day: day, Bytes: bytes}).Validate(); err != nil {
		return err
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.items == nil {
		u.items = map[usageKey]int64{}
	}
	k := usageKey{guest: guest, day: day}
	if u.items[k] > math.MaxInt64-bytes {
		return errors.New("guest: usage counter overflow")
	}
	u.items[k] += bytes
	return nil
}

// All returns all buckets in stable order.
func (u *UsageMemory) All() []Usage {
	u.mu.RLock()
	defer u.mu.RUnlock()
	return sortedUsage(u.items)
}

// Policy is an explicit allow-list of non-public zones. The zero value denies
// private and local destinations; the public zone is always permitted.
type Policy struct {
	AllowPrivate bool `json:"allow_private,omitempty"`
	AllowLocal   bool `json:"allow_local,omitempty"`
}

// Allows reports whether the zone may be considered for a guest.
func (p Policy) Allows(z Zone) bool {
	switch z {
	case ZonePublic:
		return true
	case ZonePrivate:
		return p.AllowPrivate
	case ZoneLocal:
		return p.AllowLocal
	default:
		return false
	}
}

// Request is one caller-classified access attempt.
type Request struct {
	Guest string `json:"guest"`
	Zone  Zone   `json:"zone"`
	Bytes int64  `json:"bytes"`
	Day   string `json:"day"`
}

// Validate rejects malformed requests before any store is read.
func (r Request) Validate() error {
	if !nameRE.MatchString(r.Guest) {
		return fmt.Errorf("guest: invalid request name %q", r.Guest)
	}
	if !validZone(r.Zone) {
		return fmt.Errorf("guest: unknown zone %q", r.Zone)
	}
	if r.Bytes < 0 {
		return errors.New("guest: negative request bytes")
	}
	if strings.TrimSpace(r.Day) == "" {
		return errors.New("guest: empty request day")
	}
	return nil
}

// Decision is explicit. A denied decision never becomes a weaker success.
type Decision struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason"`
}

// Snapshot is a read-only view; Unavailable is reserved for overlay layers.
type Snapshot struct {
	Guests         []Guest  `json:"guests"`
	Usage          []Usage  `json:"usage"`
	Policy         Policy   `json:"policy"`
	Unavailable    []string `json:"unavailable,omitempty"`
	ActualMutation bool     `json:"actual_mutation"`
}

// Service composes caller-supplied stores with an explicit zone policy.
type Service struct {
	mu     sync.RWMutex
	guests Store
	usage  UsageStore
	policy Policy
}

// New requires both stores. No guest, zone or destination is created by default.
func New(guests Store, usage UsageStore, policy Policy) (*Service, error) {
	if guests == nil {
		return nil, errors.New("guest: store required")
	}
	if usage == nil {
		return nil, errors.New("guest: usage store required")
	}
	return &Service{guests: guests, usage: usage, policy: policy}, nil
}

func (s *Service) find(name string) (Guest, error) {
	for _, g := range s.guests.Guests() {
		if g.Name == name {
			return g, nil
		}
	}
	return Guest{}, fmt.Errorf("guest: unknown guest %q", name)
}

// Add registers one guest.
func (s *Service) Add(g Guest) error {
	return s.guests.Upsert(g)
}

// Remove deletes one guest.
func (s *Service) Remove(name string) error {
	return s.guests.Remove(name)
}

// SetEnabled flips one guest's explicit switch.
func (s *Service) SetEnabled(name string, enabled bool) error {
	g, err := s.find(name)
	if err != nil {
		return err
	}
	g.Enabled = enabled
	return s.guests.Upsert(g)
}

// Snapshot returns sorted records without reading a network or host state.
func (s *Service) Snapshot() (Snapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return Snapshot{
		Guests:         s.guests.Guests(),
		Usage:          s.usage.All(),
		Policy:         s.policy,
		ActualMutation: false,
	}, nil
}

// Authorize checks the switch, zone policy and daily quota. It never mutates
// usage; overlays decide when to call Account after a permitted attempt.
func (s *Service) Authorize(ctx context.Context, req Request) (Decision, error) {
	if ctx == nil {
		return Decision{}, errors.New("guest: context required")
	}
	if err := req.Validate(); err != nil {
		return Decision{}, err
	}
	if err := ctx.Err(); err != nil {
		return Decision{}, err
	}
	g, err := s.find(req.Guest)
	if err != nil {
		return Decision{}, err
	}
	if !g.Enabled {
		return Decision{Allowed: false, Reason: "guest: disabled"}, nil
	}
	if !s.policy.Allows(req.Zone) {
		return Decision{Allowed: false, Reason: "guest: zone denied by policy"}, nil
	}
	used, err := s.usage.Read(req.Guest, req.Day)
	if err != nil {
		return Decision{}, err
	}
	if req.Bytes > math.MaxInt64-used.Bytes {
		return Decision{}, errors.New("guest: usage counter overflow")
	}
	if used.Bytes+req.Bytes > g.DailyMB<<20 {
		return Decision{Allowed: false, Reason: "guest: daily limit exceeded"}, nil
	}
	return Decision{Allowed: true, Reason: "guest: access allowed"}, nil
}

// Account records bytes in the caller's bucket. Callers should authorize first;
// the core does not infer whether a network attempt actually happened.
func (s *Service) Account(ctx context.Context, req Request) error {
	if ctx == nil {
		return errors.New("guest: context required")
	}
	if err := req.Validate(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := s.find(req.Guest); err != nil {
		return err
	}
	return s.usage.Add(req.Guest, req.Day, req.Bytes)
}
