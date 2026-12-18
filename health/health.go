// Package health defines read-only, caller-driven health checks for ordinary
// self-hosted services. The core never dials a target, chooses a transport or
// stores credentials. Callers supply both endpoints and the probe.
package health

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Kind groups endpoints without assigning them behavior.
type Kind string

const (
	KindUnknown Kind = ""
	KindHTTP    Kind = "http"
	KindTCP     Kind = "tcp"
	KindCustom  Kind = "custom"
)

// Validate rejects unknown kinds so a typo cannot become a false success.
func (k Kind) Validate() error {
	switch k {
	case KindHTTP, KindTCP, KindCustom:
		return nil
	default:
		return fmt.Errorf("health: unknown endpoint kind %q", k)
	}
}

// Endpoint is a caller-supplied description. Target is opaque to the core.
type Endpoint struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   Kind   `json:"kind"`
	Target string `json:"target"`
}

// Validate requires explicit identity and a non-empty target.
func (e Endpoint) Validate() error {
	if e.ID == "" {
		return errors.New("health: endpoint id required")
	}
	if e.Name == "" {
		return errors.New("health: endpoint name required")
	}
	if e.Target == "" {
		return errors.New("health: endpoint target required")
	}
	return e.Kind.Validate()
}

// Result is one observation. OK and Detail come from the caller's probe.
type Result struct {
	OK      bool          `json:"ok"`
	Detail  string        `json:"detail,omitempty"`
	Latency time.Duration `json:"latency_ns"`
	At      time.Time     `json:"at"`
}

// Report binds one observation to the endpoint that produced it.
type Report struct {
	Endpoint Endpoint `json:"endpoint"`
	Result   Result   `json:"result"`
	Error    string   `json:"error,omitempty"`
}

// Probe performs one check. Implementations belong to overlays; the core only
// supplies the contract and the ordering boundary.
type Probe func(ctx context.Context, e Endpoint) (Result, error)

// ReportSet is the read-only outcome of one pass. Unavailable names missing
// capabilities instead of reporting a false success.
type ReportSet struct {
	Reports     []Report `json:"reports"`
	Unavailable []string `json:"unavailable,omitempty"`
}

// Checker stores endpoints and runs caller-supplied probes. It has no default
// probe and no default endpoint.
type Checker struct {
	mu        sync.RWMutex
	endpoints map[string]Endpoint
	probe     Probe
}

// New returns an empty checker. A nil probe is allowed but Check will fail
// closed until SetProbe installs one.
func New(probe Probe) *Checker {
	return &Checker{endpoints: map[string]Endpoint{}, probe: probe}
}

// SetProbe installs or replaces the probe used by Check.
func (c *Checker) SetProbe(probe Probe) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.probe = probe
}

// Register adds an endpoint. Duplicates are rejected so one target cannot be
// reported twice under different names.
func (c *Checker) Register(e Endpoint) error {
	if err := e.Validate(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.endpoints == nil {
		c.endpoints = map[string]Endpoint{}
	}
	if _, exists := c.endpoints[e.ID]; exists {
		return fmt.Errorf("health: duplicate endpoint %q", e.ID)
	}
	c.endpoints[e.ID] = e
	return nil
}

// Remove deletes one endpoint by ID.
func (c *Checker) Remove(id string) error {
	if id == "" {
		return errors.New("health: endpoint id required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.endpoints[id]; !exists {
		return fmt.Errorf("health: unknown endpoint %q", id)
	}
	delete(c.endpoints, id)
	return nil
}

// List returns endpoints in stable ID order.
func (c *Checker) List() []Endpoint {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Endpoint, 0, len(c.endpoints))
	for _, e := range c.endpoints {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Check runs the registered probe once for every endpoint. It is read-only and
// fails closed when no probe is registered. An empty endpoint set is reported
// as unavailable rather than as a healthy result.
func (c *Checker) Check(ctx context.Context) (ReportSet, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c.mu.RLock()
	probe := c.probe
	endpoints := make([]Endpoint, 0, len(c.endpoints))
	for _, e := range c.endpoints {
		endpoints = append(endpoints, e)
	}
	c.mu.RUnlock()

	if probe == nil {
		return ReportSet{}, errors.New("health: no probe registered")
	}
	set := ReportSet{Reports: []Report{}}
	if len(endpoints) == 0 {
		set.Unavailable = append(set.Unavailable, "endpoints: none registered")
		return set, nil
	}
	sort.Slice(endpoints, func(i, j int) bool { return endpoints[i].ID < endpoints[j].ID })
	for _, e := range endpoints {
		report := Report{Endpoint: e}
		res, err := probe(ctx, e)
		report.Result = res
		if report.Result.At.IsZero() {
			report.Result.At = time.Now()
		}
		if err != nil {
			report.Error = err.Error()
		}
		set.Reports = append(set.Reports, report)
	}
	return set, nil
}
