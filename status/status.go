// Package status composes read-only views from the neutral core packages.
// It opens no connections, chooses no targets and never mutates the host.
package status

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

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
	return Snapshot{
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
