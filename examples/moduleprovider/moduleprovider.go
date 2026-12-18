// Package moduleprovider is a minimal audited example of a public Lane module.
// It has no credentials, no defaults and no self-registration side effects.
package moduleprovider

import (
	"errors"

	"github.com/dmitriy1ebedev/lane/module"
)

const (
	// Name is the explicit name an overlay must choose to load this module.
	Name = "example-module"
	// Version is a synthetic example version, not a released product version.
	Version = "0.0.0"
)

// Provider publishes only neutral metadata.
type Provider struct{}

// Descriptor implements module.Provider.
func (Provider) Descriptor() module.Descriptor {
	return module.Descriptor{
		Name:    Name,
		Kind:    module.KindService,
		Version: Version,
	}
}

// Register adds this example to a caller-supplied registry. The application,
// not package initialization, decides whether the module exists.
func Register(registry *module.Registry) error {
	if registry == nil {
		return errors.New("moduleprovider: registry required")
	}
	return registry.Register(Provider{})
}
