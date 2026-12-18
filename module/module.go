// Package module is the public core's neutral extension point.
//
// Concrete drivers and private overlays register themselves at application
// startup. The core never imports a concrete implementation by default.
package module

import (
	"errors"
	"fmt"
	"sort"
	"sync"
)

// Kind groups modules without assigning them behavior.
type Kind string

const (
	KindDriver   Kind = "driver"
	KindAccess   Kind = "access"
	KindService  Kind = "service"
	KindObserver Kind = "observer"
)

// Descriptor is public metadata only. Secrets belong to the module itself.
type Descriptor struct {
	Name    string `json:"name"`
	Kind    Kind   `json:"kind"`
	Version string `json:"version,omitempty"`
}

// Provider is implemented by every module registered with the core.
type Provider interface {
	Descriptor() Descriptor
}

// Registry stores providers by their explicit name.
type Registry struct {
	mu    sync.RWMutex
	items map[string]Provider
}

// NewRegistry returns an empty registry. There are no default modules.
func NewRegistry() *Registry {
	return &Registry{items: make(map[string]Provider)}
}

// Register adds p under its descriptor name. Empty names and duplicates are
// rejected so configuration cannot silently select an unexpected module.
func (r *Registry) Register(p Provider) error {
	if p == nil {
		return errors.New("module: nil provider")
	}
	d := p.Descriptor()
	if d.Name == "" {
		return errors.New("module: empty name")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.items[d.Name]; exists {
		return fmt.Errorf("module: duplicate name %q", d.Name)
	}
	r.items[d.Name] = p
	return nil
}

// Open returns the provider registered under name. An empty name is an error.
func (r *Registry) Open(name string) (Provider, error) {
	if name == "" {
		return nil, errors.New("module: empty name")
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.items[name]
	if !ok {
		return nil, fmt.Errorf("module: unknown provider %q", name)
	}
	return p, nil
}

// Names returns registered names in stable order.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.items))
	for name := range r.items {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Descriptors returns public metadata for all registered modules.
func (r *Registry) Descriptors() []Descriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Descriptor, 0, len(r.items))
	for _, p := range r.items {
		out = append(out, p.Descriptor())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
