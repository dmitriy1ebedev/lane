// Package router is the driver-neutral part of Lane's router integration.
// It deliberately has no default driver: a private overlay registers concrete
// adapters, and callers must name the driver explicitly.
package router

import (
	"context"
	"errors"
	"sort"
	"strings"
)

// Config is an opaque connection description. Password is never serialized.
type Config struct {
	Driver   string `json:"driver"`
	Endpoint string `json:"endpoint"`
	Username string `json:"username"`
	Password string `json:"-"`
}

// Redacted returns a copy safe for logs and API responses.
func (c Config) Redacted() Config {
	c.Password = ""
	return c
}

type Device struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Capabilities struct {
	Driver   string `json:"driver"`
	Readable bool   `json:"readable"`
	Writable bool   `json:"writable"`
}

type Desired struct {
	Form   string            `json:"form"`
	Values map[string]string `json:"values"`
}

type Plan struct {
	ID       string            `json:"id"`
	Form     string            `json:"form"`
	Before   map[string]string `json:"before"`
	After    map[string]string `json:"after"`
	Steps    []string          `json:"steps"`
	Mutating bool              `json:"mutating"`
}

type Result struct {
	Applied        bool `json:"applied"`
	Verified       bool `json:"verified"`
	ActualMutation bool `json:"actual_mutation"`
}

// Adapter is the minimal contract for any router: read state, build a
// verified plan, apply it, and roll it back. No vendor form names leak here.
type Adapter interface {
	Capabilities(ctx context.Context) (Capabilities, error)
	Devices(ctx context.Context) ([]Device, error)
	Plan(ctx context.Context, desired Desired) (Plan, error)
	Apply(ctx context.Context, plan Plan) (Result, error)
	Rollback(ctx context.Context, plan Plan) error
	Close(ctx context.Context) error
}

// Factory builds an adapter from a generic config. Concrete factories live in
// private modules or external adapter repositories.
type Factory func(Config) (Adapter, error)

// Registry maps explicit driver names to factories. Empty means no default.
type Registry struct {
	factories map[string]Factory
}

func NewRegistry() *Registry {
	return &Registry{factories: map[string]Factory{}}
}

func normalizeDriver(driver string) string {
	return strings.ToLower(strings.TrimSpace(driver))
}

func (r *Registry) Register(driver string, factory Factory) error {
	driver = normalizeDriver(driver)
	if driver == "" || factory == nil {
		return errors.New("router driver and factory are required")
	}
	if r.factories == nil {
		r.factories = map[string]Factory{}
	}
	if _, exists := r.factories[driver]; exists {
		return errors.New("router driver already registered")
	}
	r.factories[driver] = factory
	return nil
}

func (r *Registry) Open(cfg Config) (Adapter, error) {
	driver := normalizeDriver(cfg.Driver)
	if driver == "" {
		return nil, errors.New("router driver required")
	}
	factory, ok := r.factories[driver]
	if !ok {
		return nil, errors.New("unsupported router driver")
	}
	return factory(cfg)
}

// Names returns registered driver names in stable order. An empty registry
// stays empty; the core never invents a default driver.
func (r *Registry) Names() []string {
	out := make([]string, 0, len(r.factories))
	for name := range r.factories {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}
