package status

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dmitriy1ebedev/lane/health"
	"github.com/dmitriy1ebedev/lane/hostload"
	"github.com/dmitriy1ebedev/lane/hostread"
	"github.com/dmitriy1ebedev/lane/inventory"
	"github.com/dmitriy1ebedev/lane/router"
)

type fakeHostSource struct {
	host Host
	err  error
	seen context.Context
}

func (f *fakeHostSource) Read(ctx context.Context) (Host, error) {
	f.seen = ctx
	return f.host, f.err
}

func testServices(t *testing.T, probe health.Probe, host HostSource) (*Service, *inventory.Memory) {
	t.Helper()
	store := inventory.NewMemory()
	inv, err := inventory.NewService(store, router.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New("0.0.2", inv, health.New(probe), host)
	if err != nil {
		t.Fatal(err)
	}
	return svc, store
}

func TestNewRequiresExplicitDependencies(t *testing.T) {
	store := inventory.NewMemory()
	inv, err := inventory.NewService(store, router.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		version string
		inv     *inventory.Service
		hl      *health.Checker
	}{
		{"version", "", inv, health.New(nil)},
		{"inventory", "0.0.2", nil, health.New(nil)},
		{"health", "0.0.2", inv, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.version, tc.inv, tc.hl, nil); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestSnapshotCollectsUnavailableLayers(t *testing.T) {
	probe := func(context.Context, health.Endpoint) (health.Result, error) {
		t.Fatal("probe must not run with no endpoints")
		return health.Result{}, nil
	}
	svc, _ := testServices(t, probe, nil)
	snap, err := svc.Snapshot(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"endpoints: none registered", "host: no source", "router: no driver specified"}
	if len(snap.Unavailable) != len(want) {
		t.Fatalf("unavailable = %v", snap.Unavailable)
	}
	for i := range want {
		if snap.Unavailable[i] != want[i] {
			t.Fatalf("unavailable = %v, want %v", snap.Unavailable, want)
		}
	}
	if snap.ActualMutation {
		t.Fatal("status must never mutate")
	}
	if snap.Version != "0.0.2" {
		t.Fatalf("version = %q", snap.Version)
	}
}

func TestSnapshotComposesSources(t *testing.T) {
	probe := func(_ context.Context, e health.Endpoint) (health.Result, error) {
		if e.ID != "home-service" {
			t.Fatalf("endpoint = %q", e.ID)
		}
		return health.Result{OK: true, Detail: "reached", Latency: time.Millisecond, At: time.Unix(1, 0).UTC()}, nil
	}
	host := &fakeHostSource{host: Host{
		Baseline: hostread.HostBaseline{
			CapturedAt: time.Unix(2, 0).UTC(),
			IPv4Routes: []hostread.Route{{Interface: "eth0", Destination: "192.0.2.0/24", Gateway: "192.0.2.1"}},
		},
		LoadPerCPU:    0.25,
		LoadAvailable: true,
		Top:           []hostload.Share{{Unit: "example.service", CPU: 0.1}},
	}}
	svc, store := testServices(t, probe, host)
	if err := store.UpsertDevice(inventory.Device{ID: "device-a", Name: "example", Kind: inventory.KindClient}); err != nil {
		t.Fatal(err)
	}
	hl := svc.health
	if err := hl.Register(health.Endpoint{ID: "home-service", Name: "Home service", Kind: health.KindCustom, Target: "example.test"}); err != nil {
		t.Fatal(err)
	}

	type ctxKey string
	ctx := context.WithValue(context.Background(), ctxKey("source"), "status-check")
	snap, err := svc.Snapshot(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Inventory.Devices) != 1 || snap.Inventory.Devices[0].ID != "device-a" {
		t.Fatalf("devices = %v", snap.Inventory.Devices)
	}
	if len(snap.Health.Reports) != 1 || !snap.Health.Reports[0].Result.OK {
		t.Fatalf("reports = %v", snap.Health.Reports)
	}
	if len(snap.Host.Baseline.IPv4Routes) != 1 || snap.Host.Baseline.IPv4Routes[0].Destination != "192.0.2.0/24" {
		t.Fatalf("host = %v", snap.Host)
	}
	if !snap.Host.LoadAvailable || snap.Host.LoadPerCPU != 0.25 {
		t.Fatalf("host load = %v", snap.Host)
	}
	if host.seen != ctx {
		t.Fatal("host source did not receive the caller context")
	}
	if len(snap.Unavailable) != 1 || snap.Unavailable[0] != "router: no driver specified" {
		t.Fatalf("unavailable = %v", snap.Unavailable)
	}
}

func TestSnapshotFailsClosedOnSourceError(t *testing.T) {
	svc, _ := testServices(t, nil, nil)
	if _, err := svc.Snapshot(context.Background(), nil); err == nil {
		t.Fatal("nil probe must fail the snapshot")
	}

	probe := func(context.Context, health.Endpoint) (health.Result, error) {
		return health.Result{}, nil
	}
	host := &fakeHostSource{err: errors.New("host read failed")}
	svc, _ = testServices(t, probe, host)
	if _, err := svc.Snapshot(context.Background(), nil); err == nil {
		t.Fatal("host error must fail the snapshot")
	}

	registry := router.NewRegistry()
	store := inventory.NewMemory()
	inv, err := inventory.NewService(store, registry)
	if err != nil {
		t.Fatal(err)
	}
	svc, err = New("0.0.2", inv, health.New(probe), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Snapshot(context.Background(), &router.Config{Driver: "missing-driver"}); err == nil {
		t.Fatal("unknown router driver must fail the snapshot")
	}
}

func TestMergeUnavailableIsSortedAndUnique(t *testing.T) {
	got := mergeUnavailable(
		[]string{"b: second", "a: first", ""},
		[]string{"a: first"},
		nil,
		[]string{" c: third "},
	)
	want := []string{"a: first", "b: second", "c: third"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

type fixtureMesh []MeshNode

func (f fixtureMesh) ObserveMesh(context.Context) ([]MeshNode, error) { return f, nil }

func TestMeshObservationFreshness(t *testing.T) {
	now := time.Unix(1000, 0).UTC()
	source := fixtureMesh{
		{ID: "c", State: "offline", Path: "unknown", ObservedAt: now, LastError: "fixture offline"},
		{ID: "b", State: "online", Path: "relayed", ObservedAt: now},
		{ID: "a", State: "online", Path: "direct", ObservedAt: now},
	}
	service := &Service{}
	configured, err := service.WithMesh(source, func() time.Time { return now }, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	view, err := configured.meshSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if nodes := view.Nodes; len(nodes) != 3 || nodes[0].Path != "direct" || nodes[1].Path != "relayed" || nodes[2].State != "offline" {
		t.Fatalf("mesh: %+v", nodes)
	}
	now = now.Add(2 * time.Minute)
	view, err = configured.meshSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n := view.Nodes[0]; !n.Stale || n.State != "unknown" || n.Path != "unknown" || source[2].Path != "direct" {
		t.Fatalf("stale: %+v", n)
	}
	source[1].ID = source[0].ID
	if _, err := configured.meshSnapshot(context.Background()); err == nil {
		t.Fatal("duplicate observation accepted")
	}
}
