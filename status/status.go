// Package status composes read-only views from the neutral core packages.
// It opens no connections, chooses no targets and never mutates the host.
package status

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/dmitriy1ebedev/lane/health"
	"github.com/dmitriy1ebedev/lane/hostload"
	"github.com/dmitriy1ebedev/lane/hostread"
	"github.com/dmitriy1ebedev/lane/inventory"
	"github.com/dmitriy1ebedev/lane/router"
)

// Host is a caller-supplied host view. Empty layers are reported in
// Unavailable instead of being presented as healthy observations.
type Host struct {
	Baseline      hostread.HostBaseline `json:"baseline,omitempty"`
	LoadPerCPU    float64               `json:"load_per_cpu"`
	LoadAvailable bool                  `json:"load_available"`
	Top           []hostload.Share      `json:"top,omitempty"`
	Unavailable   []string              `json:"unavailable,omitempty"`
}

// HostSource supplies one host observation. Implementations belong to overlays.
type HostSource interface {
	Read(ctx context.Context) (Host, error)
}

// Snapshot is the read-only result of one status pass. ActualMutation is always
// false; status never changes a router, a service or the host.
type Snapshot struct {
	Mesh           *MeshSnapshot      `json:"mesh,omitempty"`
	Version        string             `json:"version"`
	Inventory      inventory.Snapshot `json:"inventory"`
	Health         health.ReportSet   `json:"health"`
	Host           Host               `json:"host"`
	Unavailable    []string           `json:"unavailable,omitempty"`
	ActualMutation bool               `json:"actual_mutation"`
}

// Service composes the three read-only sources. All dependencies are explicit.
type Service struct {
	version   string
	inventory *inventory.Service
	health    *health.Checker
	host      HostSource
	mesh      MeshSource
	now       func() time.Time
	maxAge    time.Duration
}

// New requires a version and both source services. A nil host source is allowed
// and is reported as unavailable.
func New(version string, inv *inventory.Service, hl *health.Checker, host HostSource) (*Service, error) {
	if strings.TrimSpace(version) == "" {
		return nil, errors.New("status: version required")
	}
	if inv == nil {
		return nil, errors.New("status: inventory service required")
	}
	if hl == nil {
		return nil, errors.New("status: health checker required")
	}
	return &Service{version: version, inventory: inv, health: hl, host: host}, nil
}

// Snapshot reads every source once. A source error fails the whole snapshot so
// no partial result can look like a complete success. Missing layers are
// collected into the sorted Unavailable list.
func (s *Service) Snapshot(ctx context.Context, cfg *router.Config) (Snapshot, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	inv, err := s.inventory.Snapshot(ctx, cfg)
	if err != nil {
		return Snapshot{}, fmt.Errorf("status: inventory: %w", err)
	}
	hl, err := s.health.Check(ctx)
	if err != nil {
		return Snapshot{}, fmt.Errorf("status: health: %w", err)
	}
	host := Host{Unavailable: []string{"host: no source"}}
	if s.host != nil {
		host, err = s.host.Read(ctx)
		if err != nil {
			return Snapshot{}, fmt.Errorf("status: host: %w", err)
		}
	}
	mesh, err := s.meshSnapshot(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{
		Mesh:           mesh,
		Version:        s.version,
		Inventory:      inv,
		Health:         hl,
		Host:           host,
		Unavailable:    mergeUnavailable(inv.Unavailable, hl.Unavailable, host.Unavailable),
		ActualMutation: false,
	}, nil
}

func mergeUnavailable(groups ...[]string) []string {
	seen := map[string]struct{}{}
	out := []string{}
	for _, group := range groups {
		for _, item := range group {
			item = strings.TrimSpace(item)
			if item == "" {
				continue
			}
			if _, ok := seen[item]; ok {
				continue
			}
			seen[item] = struct{}{}
			out = append(out, item)
		}
	}
	sort.Strings(out)
	return out
}

// MeshSource reports observations from one explicitly configured transport.
type MeshSource interface {
	ObserveMesh(context.Context) ([]MeshNode, error)
}

// MeshNode keeps reachability independent of the observed connection path.
// LastError is a public-safe diagnostic supplied by the adapter.
type MeshNode struct {
	ID         string    `json:"id"`
	State      string    `json:"state"`
	Path       string    `json:"path"`
	ObservedAt time.Time `json:"observed_at"`
	LastError  string    `json:"last_error,omitempty"`
	Stale      bool      `json:"stale"`
}

type MeshSnapshot struct {
	Nodes []MeshNode `json:"nodes"`
}

// WithMesh returns a copy with an explicit source, clock and freshness limit.
func (s *Service) WithMesh(source MeshSource, now func() time.Time, maxAge time.Duration) (*Service, error) {
	if source == nil || now == nil || maxAge <= 0 {
		return nil, errors.New("status: mesh requires source, clock and positive freshness limit")
	}
	configured := *s
	configured.mesh, configured.now, configured.maxAge = source, now, maxAge
	return &configured, nil
}

func (s *Service) meshSnapshot(ctx context.Context) (*MeshSnapshot, error) {
	if s.mesh == nil {
		return nil, nil
	}
	nodes, err := s.mesh.ObserveMesh(ctx)
	if err != nil {
		return nil, fmt.Errorf("status: mesh: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := s.now()
	result := &MeshSnapshot{Nodes: append([]MeshNode{}, nodes...)}
	seen := make(map[string]bool, len(nodes))
	for i := range result.Nodes {
		node := &result.Nodes[i]
		switch node.State {
		case "online", "offline", "unknown":
		default:
			return nil, errors.New("status: invalid mesh node state")
		}
		switch node.Path {
		case "direct", "relayed", "unknown":
		default:
			return nil, errors.New("status: invalid mesh node path")
		}
		if strings.TrimSpace(node.ID) == "" || seen[node.ID] || node.ObservedAt.IsZero() || node.ObservedAt.After(now) {
			return nil, errors.New("status: invalid or duplicate mesh observation")
		}
		seen[node.ID] = true
		node.ObservedAt = node.ObservedAt.UTC()
		node.Stale = now.Sub(node.ObservedAt) > s.maxAge
		if node.Stale {
			node.State, node.Path = "unknown", "unknown"
		}
	}
	sort.Slice(result.Nodes, func(i, j int) bool { return result.Nodes[i].ID < result.Nodes[j].ID })
	return result, nil
}
