package inventory

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dmitriy1ebedev/lane/router"
)

type fakeAdapter struct {
	devices []router.Device
	devErr  error
	closed  bool
}

func (f *fakeAdapter) Capabilities(context.Context) (router.Capabilities, error) {
	return router.Capabilities{Driver: "example-driver", Readable: true}, nil
}

func (f *fakeAdapter) Devices(context.Context) ([]router.Device, error) {
	return f.devices, f.devErr
}

func (f *fakeAdapter) Plan(context.Context, router.Desired) (router.Plan, error) {
	return router.Plan{}, errors.New("inventory: plan not used")
}

func (f *fakeAdapter) Apply(context.Context, router.Plan) (router.Result, error) {
	return router.Result{}, errors.New("inventory: apply not used")
}

func (f *fakeAdapter) Rollback(context.Context, router.Plan) error {
	return errors.New("inventory: rollback not used")
}

func (f *fakeAdapter) Close(context.Context) error {
	f.closed = true
	return nil
}

func TestMemoryStartsEmptyAndValidates(t *testing.T) {
	m := NewMemory()
	if got := len(m.Devices()); got != 0 {
		t.Fatalf("devices = %d, want 0", got)
	}
	if got := len(m.Profiles()); got != 0 {
		t.Fatalf("profiles = %d, want 0", got)
	}
	if err := m.UpsertDevice(Device{}); err == nil {
		t.Fatal("empty device id accepted")
	}
	if err := m.UpsertDevice(Device{ID: "dev-a", Kind: Kind("other")}); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if err := m.SetProfile(Profile{}); err == nil {
		t.Fatal("empty profile name accepted")
	}
	if err := m.SetProfile(Profile{Name: "basic", Values: map[string]string{"secret": "x"}}); err == nil {
		t.Fatal("credential-like profile key accepted")
	}
	if err := m.RemoveDevice("dev-a"); err == nil {
		t.Fatal("unknown device removal succeeded")
	}
}

func TestMemoryStoresStableRecords(t *testing.T) {
	m := NewMemory()
	if err := m.UpsertDevice(Device{ID: "dev-b", Name: "second", Kind: KindClient}); err != nil {
		t.Fatal(err)
	}
	if err := m.UpsertDevice(Device{ID: "dev-a", Name: "first", Kind: KindGateway, Source: "local"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetProfile(Profile{Name: "zeta", Values: map[string]string{"mode": "auto"}}); err != nil {
		t.Fatal(err)
	}
	if err := m.SetProfile(Profile{Name: "alpha"}); err != nil {
		t.Fatal(err)
	}
	devs := m.Devices()
	if len(devs) != 2 || devs[0].ID != "dev-a" || devs[1].ID != "dev-b" {
		t.Fatalf("devices = %+v", devs)
	}
	profiles := m.Profiles()
	if len(profiles) != 2 || profiles[0].Name != "alpha" || profiles[1].Name != "zeta" {
		t.Fatalf("profiles = %+v", profiles)
	}
	if err := m.RemoveDevice("dev-a"); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteProfile("alpha"); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteProfile("alpha"); err == nil {
		t.Fatal("repeated profile deletion succeeded")
	}
}

func TestSnapshotWithoutDriverReportsUnavailable(t *testing.T) {
	store := NewMemory()
	if err := store.UpsertDevice(Device{ID: "dev-a", Name: "local", Source: "local"}); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(store, nil)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := svc.Snapshot(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Devices) != 1 || snap.Devices[0].ID != "dev-a" {
		t.Fatalf("devices = %+v", snap.Devices)
	}
	if len(snap.Unavailable) != 1 || !strings.Contains(snap.Unavailable[0], "no driver") {
		t.Fatalf("unavailable = %+v", snap.Unavailable)
	}
	emptyCfg := &router.Config{}
	snap, err = svc.Snapshot(context.Background(), emptyCfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Unavailable) != 1 {
		t.Fatalf("unavailable = %+v", snap.Unavailable)
	}
}

func TestSnapshotWithExplicitDriver(t *testing.T) {
	store := NewMemory()
	if err := store.UpsertDevice(Device{ID: "dev-a", Name: "local name", Source: "local"}); err != nil {
		t.Fatal(err)
	}
	fake := &fakeAdapter{devices: []router.Device{
		{ID: "dev-a", Name: "router name"},
		{ID: "dev-b", Name: "router device"},
	}}
	routers := router.NewRegistry()
	if err := routers.Register("example-driver", func(router.Config) (router.Adapter, error) { return fake, nil }); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService(store, routers)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := svc.Snapshot(context.Background(), &router.Config{Driver: "example-driver"})
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Unavailable) != 0 {
		t.Fatalf("unavailable = %+v", snap.Unavailable)
	}
	if len(snap.Devices) != 2 {
		t.Fatalf("devices = %+v", snap.Devices)
	}
	if snap.Devices[0].ID != "dev-a" || snap.Devices[0].Name != "local name" {
		t.Fatalf("local record did not win: %+v", snap.Devices[0])
	}
	if snap.Devices[1].ID != "dev-b" || snap.Devices[1].Source != "example-driver" || !snap.Devices[1].Enabled {
		t.Fatalf("router record = %+v", snap.Devices[1])
	}
	if !fake.closed {
		t.Fatal("adapter was not closed")
	}
}

func TestSnapshotFailsClosedOnDriverErrors(t *testing.T) {
	store := NewMemory()
	svc, err := NewService(store, router.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Snapshot(context.Background(), &router.Config{Driver: "missing-driver"}); err == nil {
		t.Fatal("unknown driver accepted")
	}

	fake := &fakeAdapter{devErr: errors.New("read failed")}
	routers := router.NewRegistry()
	if err := routers.Register("example-driver", func(router.Config) (router.Adapter, error) { return fake, nil }); err != nil {
		t.Fatal(err)
	}
	svc, err = NewService(store, routers)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Snapshot(context.Background(), &router.Config{Driver: "example-driver"}); err == nil {
		t.Fatal("adapter error ignored")
	}
	if !fake.closed {
		t.Fatal("adapter was not closed after error")
	}
}

func TestNewServiceRejectsNilStore(t *testing.T) {
	if _, err := NewService(nil, nil); err == nil {
		t.Fatal("nil store accepted")
	}
}
