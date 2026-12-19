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
	"io"
	"math"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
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
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.guests.Upsert(g)
}

// Remove deletes one guest.
func (s *Service) Remove(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.guests.Remove(name)
}

// SetEnabled flips one guest's explicit switch.
func (s *Service) SetEnabled(name string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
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
	g, denied, err := s.eligible(req)
	if err != nil || denied.Reason != "" {
		return denied, err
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

// QuotaStore atomically checks and charges a bucket. A false result leaves
// usage unchanged. Implementations must serialize with ordinary Add calls.
type QuotaStore interface {
	ChargeWithinLimit(guest, day string, bytes, limit int64) (bool, error)
}

func (u *UsageMemory) ChargeWithinLimit(guest, day string, bytes, limit int64) (bool, error) {
	if err := (Usage{Guest: guest, Day: day, Bytes: bytes}).Validate(); err != nil {
		return false, err
	}
	if limit <= 0 {
		return false, errors.New("guest: invalid quota")
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	key := usageKey{guest: guest, day: day}
	used := u.items[key]
	if used > limit || bytes > limit-used {
		return false, nil
	}
	if u.items == nil {
		u.items = map[usageKey]int64{}
	}
	u.items[key] = used + bytes
	return true, nil
}

// AdmitTransfer charges a positive byte budget before a transport starts. The
// transport must enforce that budget and use the exact classified destination.
// The budget stays charged after admission, including on transport failure.
func (s *Service) AdmitTransfer(ctx context.Context, req Request) (Decision, error) {
	if ctx == nil || req.Bytes <= 0 {
		return Decision{}, errors.New("guest: context and positive byte budget required")
	}
	if err := req.Validate(); err != nil {
		return Decision{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return Decision{}, err
	}
	g, denied, err := s.eligible(req)
	if err != nil || denied.Reason != "" {
		return denied, err
	}
	store, ok := s.usage.(QuotaStore)
	if !ok {
		return Decision{}, errors.New("guest: atomic quota store unavailable")
	}
	charged, err := store.ChargeWithinLimit(req.Guest, req.Day, req.Bytes, g.DailyMB<<20)
	if err != nil {
		return Decision{}, err
	}
	if !charged {
		return Decision{Reason: "guest: daily limit exceeded"}, nil
	}
	return Decision{Allowed: true, Reason: "guest: access allowed"}, nil
}

func (s *Service) eligible(req Request) (Guest, Decision, error) {
	g, err := s.find(req.Guest)
	if err != nil {
		return Guest{}, Decision{}, err
	}
	if err := g.Validate(); err != nil {
		return Guest{}, Decision{}, err
	}
	if !g.Enabled {
		return Guest{}, Decision{Reason: "guest: disabled"}, nil
	}
	if !s.policy.Allows(req.Zone) {
		return Guest{}, Decision{Reason: "guest: zone denied by policy"}, nil
	}
	return g, Decision{}, nil
}

// DestinationPolicy classifies the exact address a trusted transport will use.
// It must return ZoneUnknown for addresses the embedding policy cannot classify.
type DestinationPolicy func(netip.AddrPort) Zone

// TransferConnector dispatches only to the supplied address and must enforce
// the admitted total byte budget. It must not re-resolve or follow redirects.
type TransferConnector func(context.Context, netip.AddrPort, int64) error

// ForwardTransfer is the admission path for an embedding guest proxy. The
// caller supplies an authenticated guest and a resolved destination; the same
// normalized address is classified and sent to the connector.
func (s *Service) ForwardTransfer(ctx context.Context, req Request, target netip.AddrPort,
	classify DestinationPolicy, connect TransferConnector,
) (Decision, error) {
	if !target.IsValid() || target.Port() == 0 || target.Addr().Zone() != "" || classify == nil || connect == nil {
		return Decision{}, errors.New("guest: destination and transfer transport required")
	}
	if ctx == nil {
		return Decision{}, errors.New("guest: context required")
	}
	if err := ctx.Err(); err != nil {
		return Decision{}, err
	}
	target = netip.AddrPortFrom(target.Addr().Unmap(), target.Port())
	req.Zone = classify(target)
	decision, err := s.AdmitTransfer(ctx, req)
	if err != nil || !decision.Allowed {
		return decision, err
	}
	if err := ctx.Err(); err != nil {
		return decision, err
	}
	return decision, connect(ctx, target, req.Bytes)
}

// ProxyPAC routes every request to the explicitly configured guest proxy.
// It emits no DIRECT fallback. The proxy must enforce policy server-side;
// PAC is a client configuration convenience, not an isolation boundary.
func ProxyPAC(proxy netip.AddrPort) (string, error) {
	if !proxy.IsValid() || proxy.Port() == 0 || proxy.Addr().Zone() != "" || proxy.Addr().IsUnspecified() {
		return "", errors.New("guest: valid proxy address required")
	}
	return "function FindProxyForURL(url, host) { return " + strconv.Quote("PROXY "+proxy.String()) + "; }\n", nil
}

// ProxyIdentity supplies an authenticated guest and a trusted accounting bucket.
type ProxyIdentity func(*http.Request) (guest, day string, err error)

// NewHTTPProxy serves authenticated HTTP GETs to explicitly mapped origins.
// The budget counts response body bytes; requests with bodies and tunnels are
// unsupported. The embedding server owns listener security and authentication.
func (s *Service) NewHTTPProxy(origins map[string]netip.AddrPort, identify ProxyIdentity,
	classify DestinationPolicy, budget int64,
) (http.Handler, error) {
	if identify == nil || classify == nil || len(origins) == 0 || budget <= 0 || budget > 8<<20 {
		return nil, errors.New("guest: proxy requires origins, identity, policy and a bounded response budget")
	}
	routes := make(map[string]netip.AddrPort, len(origins))
	for host, target := range origins {
		if host == "" || !target.IsValid() || target.Port() == 0 || target.Addr().Zone() != "" ||
			target.Addr().IsUnspecified() || target.Addr().IsMulticast() {
			return nil, errors.New("guest: invalid proxy route")
		}
		routes[host] = target
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, day, err := identify(r)
		if err != nil {
			http.Error(w, "proxy authentication required", http.StatusProxyAuthRequired)
			return
		}
		target, ok := routes[r.URL.Host]
		if !ok || r.Method != http.MethodGet || r.URL.Scheme != "http" || r.URL.User != nil ||
			r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.URL.Opaque != "" {
			http.Error(w, "proxy request denied", http.StatusForbidden)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		req := Request{Guest: name, Day: day, Bytes: budget}
		var payload []byte
		decision, err := s.ForwardTransfer(ctx, req, target, classify,
			func(ctx context.Context, address netip.AddrPort, maxBytes int64) error {
				upstream, err := http.NewRequestWithContext(ctx, http.MethodGet, r.URL.String(), nil)
				if err != nil {
					return err
				}
				// Dial exactly the admitted address; never consult DNS or proxy settings.
				var dialer net.Dialer
				transport := &http.Transport{
					DisableKeepAlives:      true,
					DisableCompression:     true,
					MaxResponseHeaderBytes: 32 << 10,
					DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
						return dialer.DialContext(ctx, network, address.String())
					},
				}
				resp, err := transport.RoundTrip(upstream)
				if err != nil {
					return err
				}
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusOK || resp.ContentLength > maxBytes {
					return errors.New("guest: upstream response rejected")
				}
				payload, err = io.ReadAll(io.LimitReader(resp.Body, maxBytes))
				if err == nil && int64(len(payload)) == maxBytes && resp.ContentLength != maxBytes {
					return errors.New("guest: upstream body length cannot be verified within budget")
				}
				return err
			})
		switch {
		case err != nil:
			http.Error(w, "proxy unavailable", http.StatusBadGateway)
		case !decision.Allowed:
			http.Error(w, "proxy request denied", http.StatusForbidden)
		default:
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(payload)
		}
	}), nil
}
