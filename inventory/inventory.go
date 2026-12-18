// Package inventory holds the driver-neutral device and profile contracts.
// It never discovers a router by itself: callers name a driver explicitly, and
// a snapshot reports an explicit unavailable reason when no driver is given.
package inventory

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"
	"sync"

	"github.com/dmitriy1ebedev/lane/router"
)

// Kind is a neutral device class. Unknown is allowed for imported records.
type Kind string

const (
	KindUnknown Kind = ""
	KindClient  Kind = "client"
	KindGateway Kind = "gateway"
	KindService Kind = "service"
)

func validKind(k Kind) bool {
	switch k {
	case KindUnknown, KindClient, KindGateway, KindService:
		return true
	default:
		return false
	}
}

// Device is a caller-owned record. It contains no addresses or credentials.
// Source records which registry supplied it: "local" or an explicit driver.
type Device struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Kind    Kind   `json:"kind,omitempty"`
	Profile string `json:"profile,omitempty"`
	Enabled bool   `json:"enabled"`
	Source  string `json:"source,omitempty"`
}

// Validate rejects empty identities and unknown classes.
func (d Device) Validate() error {
	if strings.TrimSpace(d.ID) == "" {
		return errors.New("inventory: empty device id")
	}
	if !validKind(d.Kind) {
		return fmt.Errorf("inventory: unknown device kind %q", d.Kind)
	}
	return nil
}

// Profile is a named set of non-secret settings. Keys that normally carry
// credentials are refused. Callers must also keep secrets out of values.
type Profile struct {
	Name   string            `json:"name"`
	Values map[string]string `json:"values,omitempty"`
}

// Validate checks the name and refuses credential-like keys.
func (p Profile) Validate() error {
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("inventory: empty profile name")
	}
	for key := range p.Values {
		lower := strings.ToLower(key)
		for _, forbidden := range []string{"secret", "password", "passwd", "token", "credential", "private_key", "api_key", "apikey"} {
			if strings.Contains(lower, forbidden) {
				return fmt.Errorf("inventory: profile key %q may carry a credential", key)
			}
		}
	}
	return nil
}

// Store is supply-only: the core does not choose a filesystem location.
// Implementations must return stable, sorted lists.
type Store interface {
	Devices() []Device
	UpsertDevice(Device) error
	RemoveDevice(id string) error
	Profiles() []Profile
	SetProfile(Profile) error
	DeleteProfile(name string) error
}

// Memory is a process-local store for tests and small overlays. It starts
// empty and never writes to the host.
type Memory struct {
	mu       sync.RWMutex
	devices  map[string]Device
	profiles map[string]Profile
}

// NewMemory returns an empty store.
func NewMemory() *Memory {
	return &Memory{devices: map[string]Device{}, profiles: map[string]Profile{}}
}

func sortedDevices(items map[string]Device) []Device {
	out := make([]Device, 0, len(items))
	for _, d := range items {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func sortedProfiles(items map[string]Profile) []Profile {
	out := make([]Profile, 0, len(items))
	for _, p := range items {
		p.Values = maps.Clone(p.Values)
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Devices returns all local devices in stable order.
func (m *Memory) Devices() []Device {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return sortedDevices(m.devices)
}

// UpsertDevice validates then stores one device.
func (m *Memory) UpsertDevice(d Device) error {
	if err := d.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.devices == nil {
		m.devices = map[string]Device{}
	}
	m.devices[d.ID] = d
	return nil
}

// RemoveDevice deletes one device. Unknown IDs are errors, not no-ops.
func (m *Memory) RemoveDevice(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.devices[id]; !ok {
		return fmt.Errorf("inventory: unknown device %q", id)
	}
	delete(m.devices, id)
	return nil
}

// Profiles returns all profiles in stable order.
func (m *Memory) Profiles() []Profile {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return sortedProfiles(m.profiles)
}

// SetProfile validates then stores one profile.
func (m *Memory) SetProfile(p Profile) error {
	if err := p.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.profiles == nil {
		m.profiles = map[string]Profile{}
	}
	p.Values = maps.Clone(p.Values)
	m.profiles[p.Name] = p
	return nil
}

// DeleteProfile deletes one profile. Unknown names are errors.
func (m *Memory) DeleteProfile(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.profiles[name]; !ok {
		return fmt.Errorf("inventory: unknown profile %q", name)
	}
	delete(m.profiles, name)
	return nil
}

// Snapshot is a read-only view. Unavailable lists layers that were not present;
// it never turns a missing layer into an empty success.
type Snapshot struct {
	Devices     []Device  `json:"devices"`
	Profiles    []Profile `json:"profiles"`
	Unavailable []string  `json:"unavailable,omitempty"`
}

// Service composes a store with an explicit router registry.
type Service struct {
	store   Store
	routers *router.Registry
}

// NewService requires a store. A nil registry becomes an empty registry, so no
// driver is selected by default.
func NewService(store Store, routers *router.Registry) (*Service, error) {
	if store == nil {
		return nil, errors.New("inventory: store required")
	}
	if routers == nil {
		routers = router.NewRegistry()
	}
	return &Service{store: store, routers: routers}, nil
}

// Snapshot reads local records and, when cfg names a driver, the router
// adapter's devices. Local records win on ID conflicts. Adapter failure is an
// error; a missing driver is reported in Unavailable with local records kept.
func (s *Service) Snapshot(ctx context.Context, cfg *router.Config) (Snapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if s == nil || s.store == nil {
		return Snapshot{}, errors.New("inventory: service has no store")
	}
	snap := Snapshot{
		Devices:  s.store.Devices(),
		Profiles: s.store.Profiles(),
	}
	if cfg == nil || strings.TrimSpace(cfg.Driver) == "" {
		snap.Unavailable = []string{"router: no driver specified"}
		return snap, nil
	}
	adapter, err := s.routers.Open(*cfg)
	if err != nil {
		return Snapshot{}, err
	}
	defer adapter.Close(context.WithoutCancel(ctx))

	remote, err := adapter.Devices(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	seen := make(map[string]bool, len(snap.Devices))
	for _, d := range snap.Devices {
		seen[d.ID] = true
	}
	for _, rd := range remote {
		d := Device{ID: rd.ID, Name: rd.Name, Kind: KindClient, Enabled: true, Source: cfg.Driver}
		if err := d.Validate(); err != nil {
			return Snapshot{}, fmt.Errorf("inventory: router device invalid: %w", err)
		}
		if seen[d.ID] {
			continue
		}
		seen[d.ID] = true
		snap.Devices = append(snap.Devices, d)
	}
	sort.Slice(snap.Devices, func(i, j int) bool { return snap.Devices[i].ID < snap.Devices[j].ID })
	return snap, nil
}
