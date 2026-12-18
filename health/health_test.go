package health

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func exampleEndpoint(id string) Endpoint {
	return Endpoint{ID: id, Name: "Example " + id, Kind: KindHTTP, Target: "https://" + id + ".example.test"}
}

func TestNewHasNoDefaultsAndFailsClosedWithoutProbe(t *testing.T) {
	c := New(nil)
	if got := c.List(); len(got) != 0 {
		t.Fatalf("default endpoints = %v", got)
	}
	if _, err := c.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "no probe") {
		t.Fatalf("Check error = %v", err)
	}
}

func TestRegisterValidatesAndKeepsStableOrder(t *testing.T) {
	c := New(func(context.Context, Endpoint) (Result, error) { return Result{OK: true}, nil })
	if err := c.Register(Endpoint{}); err == nil {
		t.Fatal("empty endpoint accepted")
	}
	if err := c.Register(Endpoint{ID: "a", Name: "A", Kind: Kind("ftp"), Target: "target"}); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if err := c.Register(exampleEndpoint("b")); err != nil {
		t.Fatalf("register b: %v", err)
	}
	if err := c.Register(exampleEndpoint("b")); err == nil {
		t.Fatal("duplicate accepted")
	}
	if err := c.Register(exampleEndpoint("a")); err != nil {
		t.Fatalf("register a: %v", err)
	}
	got := c.List()
	if len(got) != 2 || got[0].ID != "a" || got[1].ID != "b" {
		t.Fatalf("List = %v", got)
	}
	if err := c.Remove("missing"); err == nil {
		t.Fatal("unknown removal accepted")
	}
	if err := c.Remove("a"); err != nil {
		t.Fatalf("remove a: %v", err)
	}
	if got := c.List(); len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("List after remove = %v", got)
	}
}

func TestCheckUsesCallerProbeInIDOrder(t *testing.T) {
	calls := []string{}
	probe := func(ctx context.Context, e Endpoint) (Result, error) {
		calls = append(calls, e.ID)
		if e.ID == "b" {
			return Result{Detail: "not reachable"}, errors.New("probe failed")
		}
		return Result{OK: true, Detail: "reachable", Latency: time.Millisecond}, nil
	}
	c := New(probe)
	if err := c.Register(exampleEndpoint("b")); err != nil {
		t.Fatal(err)
	}
	if err := c.Register(exampleEndpoint("a")); err != nil {
		t.Fatal(err)
	}
	set, err := c.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if strings.Join(calls, ",") != "a,b" {
		t.Fatalf("probe calls = %v", calls)
	}
	if len(set.Reports) != 2 || len(set.Unavailable) != 0 {
		t.Fatalf("unexpected set: %+v", set)
	}
	if !set.Reports[0].Result.OK || set.Reports[0].Error != "" {
		t.Fatalf("report a = %+v", set.Reports[0])
	}
	if set.Reports[1].Result.OK || set.Reports[1].Error != "probe failed" {
		t.Fatalf("report b = %+v", set.Reports[1])
	}
	for i := range set.Reports {
		if set.Reports[i].Result.At.IsZero() {
			t.Fatalf("report %d has no observation time", i)
		}
	}
}

func TestCheckWithNoEndpointsReportsUnavailable(t *testing.T) {
	c := New(func(context.Context, Endpoint) (Result, error) {
		t.Fatal("probe must not run without endpoints")
		return Result{}, nil
	})
	set, err := c.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(set.Reports) != 0 || len(set.Unavailable) != 1 || !strings.Contains(set.Unavailable[0], "none registered") {
		t.Fatalf("set = %+v", set)
	}
}

func TestSetProbeEnablesCheckAndForwardsContext(t *testing.T) {
	c := New(nil)
	if err := c.Register(exampleEndpoint("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Check(context.Background()); err == nil {
		t.Fatal("Check succeeded without probe")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.SetProbe(func(got context.Context, e Endpoint) (Result, error) {
		if got.Err() == nil {
			t.Fatal("probe did not receive cancelled context")
		}
		return Result{}, got.Err()
	})
	set, err := c.Check(ctx)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if len(set.Reports) != 1 || set.Reports[0].Error == "" {
		t.Fatalf("set = %+v", set)
	}
}
