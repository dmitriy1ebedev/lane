package router

import (
	"context"
	"errors"
	"fmt"
)

// ErrUnsupported identifies operations an adapter does not implement.
var ErrUnsupported = errors.New("router operation unsupported")

// CheckReadOnlyContract checks a read-only driver backed by synthetic data.
// The factory must create fresh fixtures and must not connect to a real router.
// The check exercises selection, capabilities, device reads, refusal of
// mutations and pre-cancelled observations. It does not certify writable drivers.
func CheckReadOnlyContract(cfg Config, factory Factory) (err error) {
	registry := NewRegistry()
	if err := registry.Register(cfg.Driver, factory); err != nil {
		return err
	}
	for _, driver := range []string{"", normalizeDriver(cfg.Driver) + "-unregistered"} {
		probe := cfg
		probe.Driver = driver
		if _, err := registry.Open(probe); err == nil {
			return fmt.Errorf("router contract: accepted driver %q", driver)
		}
	}
	adapter, err := registry.Open(cfg)
	if err != nil {
		return fmt.Errorf("router contract: open: %w", err)
	}
	if adapter == nil {
		return errors.New("router contract: factory returned nil adapter")
	}
	ctx := context.Background()
	defer func() { err = errors.Join(err, adapter.Close(ctx)) }()

	caps, err := adapter.Capabilities(ctx)
	if err != nil {
		return fmt.Errorf("router contract: capabilities: %w", err)
	}
	if normalizeDriver(caps.Driver) != normalizeDriver(cfg.Driver) || !caps.Readable || caps.Writable {
		return fmt.Errorf("router contract: expected read-only capabilities for %q", cfg.Driver)
	}
	devices, err := adapter.Devices(ctx)
	if err != nil {
		return fmt.Errorf("router contract: devices: %w", err)
	}
	if len(devices) == 0 {
		return errors.New("router contract: fixture must return at least one device")
	}

	if plan, err := adapter.Plan(ctx, Desired{Form: "fixture"}); !errors.Is(err, ErrUnsupported) || plan.Mutating {
		return errors.New("router contract: read-only plan must return ErrUnsupported without a mutation")
	}
	plan := Plan{ID: "fixture", Form: "fixture", Mutating: true}
	if result, err := adapter.Apply(ctx, plan); !errors.Is(err, ErrUnsupported) || result != (Result{}) {
		return errors.New("router contract: read-only apply must return ErrUnsupported without a result")
	}
	if err := adapter.Rollback(ctx, plan); !errors.Is(err, ErrUnsupported) {
		return errors.New("router contract: read-only rollback must return ErrUnsupported")
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := adapter.Capabilities(cancelled); !errors.Is(err, context.Canceled) {
		return errors.New("router contract: capabilities did not honor cancellation")
	}
	if records, err := adapter.Devices(cancelled); !errors.Is(err, context.Canceled) || len(records) != 0 {
		return errors.New("router contract: device read did not honor cancellation")
	}
	return nil
}
