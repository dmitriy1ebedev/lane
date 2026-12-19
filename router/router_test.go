package router

import (
	"context"
	"strings"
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

type readOnlyFixture struct {
	cancelIgnored bool
	applyAllowed  bool
}

func (f readOnlyFixture) Capabilities(ctx context.Context) (Capabilities, error) {
	return Capabilities{Driver: "fixture", Readable: true}, ctx.Err()
}
func (f readOnlyFixture) Devices(ctx context.Context) ([]Device, error) {
	if err := ctx.Err(); err != nil && !f.cancelIgnored {
		return nil, err
	}
	return []Device{{ID: "demo"}}, nil
}
func (readOnlyFixture) Plan(context.Context, Desired) (Plan, error) {
	return Plan{}, ErrUnsupported
}
func (f readOnlyFixture) Apply(context.Context, Plan) (Result, error) {
	if f.applyAllowed {
		return Result{Applied: true}, nil
	}
	return Result{}, ErrUnsupported
}
func (readOnlyFixture) Rollback(context.Context, Plan) error { return ErrUnsupported }
func (readOnlyFixture) Close(context.Context) error          { return nil }

func TestReadOnlyContract(t *testing.T) {
	for _, tc := range []struct {
		name    string
		fixture readOnlyFixture
		want    string
	}{
		{name: "conforming"},
		{name: "ignores cancellation", fixture: readOnlyFixture{cancelIgnored: true}, want: "did not honor cancellation"},
		{name: "accepts mutation", fixture: readOnlyFixture{applyAllowed: true}, want: "apply must return ErrUnsupported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			err := CheckReadOnlyContract(Config{Driver: "fixture"}, func(Config) (Adapter, error) {
				calls++
				return tc.fixture, nil
			})
			if calls != 1 {
				t.Fatalf("factory called %d times, want one explicit selection", calls)
			}
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("contract error = %v, want %q", err, tc.want)
			}
		})
	}
}
