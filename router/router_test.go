package router

import (
	"context"
	"testing"
)

type fakeAdapter struct{}

func (fakeAdapter) Capabilities(context.Context) (Capabilities, error) {
	return Capabilities{Driver: "fake", Readable: true, Writable: true}, nil
}
func (fakeAdapter) Devices(context.Context) ([]Device, error) {
	return []Device{{ID: "desk", Name: "Workstation"}}, nil
}
func (fakeAdapter) Plan(_ context.Context, d Desired) (Plan, error) {
	return Plan{Form: d.Form, Before: map[string]string{"channel": "1"}, After: d.Values, Steps: []string{"read", "verify"}}, nil
}
func (fakeAdapter) Apply(context.Context, Plan) (Result, error) {
	return Result{Applied: true, Verified: true, ActualMutation: true}, nil
}
func (fakeAdapter) Rollback(context.Context, Plan) error { return nil }
func (fakeAdapter) Close(context.Context) error          { return nil }

func TestRegistryRequiresExplicitDriver(t *testing.T) {
	registry := NewRegistry()
	if _, err := registry.Open(Config{}); err == nil {
		t.Fatal("empty driver accepted")
	}
	if err := registry.Register("fake", func(Config) (Adapter, error) { return fakeAdapter{}, nil }); err != nil {
		t.Fatal(err)
	}
	a, err := registry.Open(Config{Driver: "fake", Endpoint: "https://router.example"})
	if err != nil {
		t.Fatal(err)
	}
	caps, err := a.Capabilities(context.Background())
	if err != nil || caps.Driver != "fake" || !caps.Writable {
		t.Fatal("capabilities", caps, err)
	}
}

func TestRegistryNamesAreStable(t *testing.T) {
	registry := NewRegistry()
	if names := registry.Names(); len(names) != 0 {
		t.Fatalf("empty registry names = %v", names)
	}
	for _, name := range []string{"zeta", "alpha"} {
		if err := registry.Register(name, func(Config) (Adapter, error) { return fakeAdapter{}, nil }); err != nil {
			t.Fatal(err)
		}
	}
	names := registry.Names()
	if len(names) != 2 || names[0] != "alpha" || names[1] != "zeta" {
		t.Fatalf("names = %v", names)
	}
}

func TestConfigRedacted(t *testing.T) {
	cfg := Config{Driver: "fake", Endpoint: "https://router.example", Username: "admin", Password: "synthetic-value"}
	got := cfg.Redacted()
	if got.Password != "" || cfg.Password != "synthetic-value" {
		t.Fatal("redaction", got)
	}
}
