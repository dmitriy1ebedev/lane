package dns

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func docA(name, addr string, ttl int) Record {
	return Record{Name: name, Type: TypeA, Value: addr, TTL: ttl}
}

func docCNAME(name, target string, ttl int) Record {
	return Record{Name: name, Type: TypeCNAME, Value: target, TTL: ttl}
}

func source(records ...Record) SourceFunc {
	return func(context.Context) ([]Record, error) { return records, nil }
}

func TestNormalizeDoesNotMutateCaller(t *testing.T) {
	in := Record{Name: "  Service.Example.TEST. ", Type: TypeA, Value: " 192.0.2.10 ", TTL: 60}
	got := in.Normalize()
	want := docA("service.example.test", "192.0.2.10", 60)
	if got != want {
		t.Fatalf("Normalize = %+v, want %+v", got, want)
	}
	if in.Name != "  Service.Example.TEST. " || in.Value != " 192.0.2.10 " {
		t.Fatalf("caller record mutated: %+v", in)
	}
	cname := Record{Name: "Alias.Example.Test.", Type: TypeCNAME, Value: "Service.Example.Test.", TTL: 60}
	if got := cname.Normalize(); got.Value != "service.example.test" || got.Name != "alias.example.test" {
		t.Fatalf("CNAME Normalize = %+v", got)
	}
}

func TestValidateRejectsMalformedRecords(t *testing.T) {
	bad := []Record{
		{},
		docA("", "192.0.2.10", 60),
		docA("-bad.example.test", "192.0.2.10", 60),
		docA("bad_.example.test", "192.0.2.10", 60),
		docA("example.test", "not-an-ip", 60),
		docA("example.test", "192.0.2.999", 60),
		docA("example.test", "0.0.0.0", 60),
		docA("example.test", "2001:db8::1", 60),
		docA("example.test", "192.0.2.10", 0),
		docA("example.test", "192.0.2.10", 86401),
		docCNAME("example.test", "-bad.example.test", 60),
		{Name: "example.test", Type: Type("MX"), Value: "mail.example.test", TTL: 60},
	}
	for i, r := range bad {
		if err := r.Normalize().Validate(); err == nil {
			t.Fatalf("bad record %d accepted: %+v", i, r)
		}
	}
	good := []Record{
		docA("example.test", "192.0.2.10", 1),
		docA("www.example.test", "198.51.100.20", 86400),
		docCNAME("alias.example.test", "www.example.test", 300),
	}
	for i, r := range good {
		if err := r.Validate(); err != nil {
			t.Fatalf("good record %d rejected: %v", i, err)
		}
	}
}

func TestCompileNoSourcesReportsUnavailable(t *testing.T) {
	plan, err := New(nil).Compile(context.Background())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if plan.ActualMutation {
		t.Fatal("empty plan claims a mutation")
	}
	if len(plan.Records) != 0 || len(plan.Unavailable) != 1 || plan.Unavailable[0] != "sources: none registered" {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestCompileIsDeterministicAndReadOnly(t *testing.T) {
	a := docA("www.example.test", "192.0.2.10", 60)
	b := docA("example.test", "198.51.100.20", 120)
	c := docCNAME("alias.example.test", "www.example.test.", 300)
	c1 := New(source(b, a), source(c, a))
	c2 := New(source(c), source(a, b))

	p1, err := c1.Compile(context.Background())
	if err != nil {
		t.Fatalf("compile c1: %v", err)
	}
	p2, err := c2.Compile(context.Background())
	if err != nil {
		t.Fatalf("compile c2: %v", err)
	}
	if p1.ActualMutation || p2.ActualMutation {
		t.Fatal("compile claims a mutation")
	}
	if len(p1.Records) != 3 {
		t.Fatalf("records = %+v", p1.Records)
	}
	wantOrder := []string{"alias.example.test", "example.test", "www.example.test"}
	for i, name := range wantOrder {
		if p1.Records[i].Name != name {
			t.Fatalf("record %d = %q, want %q", i, p1.Records[i].Name, name)
		}
	}
	if p1.Digest == "" || p1.Digest != p2.Digest {
		t.Fatalf("digests not deterministic: %q vs %q", p1.Digest, p2.Digest)
	}
	if len(p1.Unavailable) != 0 {
		t.Fatalf("unexpected unavailable: %v", p1.Unavailable)
	}
	// A second compile of the same compiler is stable.
	p3, err := c1.Compile(context.Background())
	if err != nil || p3.Digest != p1.Digest {
		t.Fatalf("recompile = %+v, %v", p3, err)
	}
}

func TestCompileFailsClosedOnSourceErrorAndCancellation(t *testing.T) {
	failing := New(SourceFunc(func(context.Context) ([]Record, error) {
		return nil, errors.New("boom")
	}))
	if _, err := failing.Compile(context.Background()); err == nil || !strings.Contains(err.Error(), "source 0") {
		t.Fatalf("source error = %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(source(docA("example.test", "192.0.2.10", 60))).Compile(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled compile = %v", err)
	}
	if _, err := New(source()).Compile(nil); err == nil {
		t.Fatal("nil context accepted")
	}
}

func TestCompileDiscardsPlanWhenLastSourceCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	compiler := New(SourceFunc(func(context.Context) ([]Record, error) {
		cancel()
		return []Record{docA("example.test", "192.0.2.10", 60)}, nil
	}))
	plan, err := compiler.Compile(ctx)
	if !errors.Is(err, context.Canceled) || len(plan.Records) != 0 || plan.Digest != "" {
		t.Fatalf("Compile = %+v, %v; want an empty plan and context.Canceled", plan, err)
	}
}

func TestCompileRejectsConflicts(t *testing.T) {
	tests := []struct {
		name    string
		records []Record
		want    string
	}{
		{
			name: "type conflict",
			records: []Record{
				docA("example.test", "192.0.2.10", 60),
				docCNAME("example.test", "www.example.test", 60),
			},
			want: "conflicting record types",
		},
		{
			name: "ttl conflict",
			records: []Record{
				docA("example.test", "192.0.2.10", 60),
				docA("example.test", "192.0.2.10", 120),
			},
			want: "conflicting ttl",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(source(tc.records...)).Compile(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Compile error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCompileEmptySourceReportsUnavailable(t *testing.T) {
	plan, err := New(source(), source(docA("example.test", "192.0.2.10", 60))).Compile(context.Background())
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	if len(plan.Unavailable) != 1 || plan.Unavailable[0] != "source 0: no records" {
		t.Fatalf("unavailable = %v", plan.Unavailable)
	}
	if len(plan.Records) != 1 || plan.Digest == "" {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestCompileValidatesRecordSetsAcrossSources(t *testing.T) {
	ctx := context.Background()
	a := docA("example.test", "192.0.2.10", 60)
	b := docA("EXAMPLE.TEST.", "192.0.2.11", 60)
	plan, err := New(source(a), source(b)).Compile(ctx)
	if err != nil || len(plan.Records) != 2 {
		t.Fatalf("valid A set: %+v, %v", plan, err)
	}

	b.TTL = 120
	if _, err := New(source(a), source(b)).Compile(ctx); err == nil || !strings.Contains(err.Error(), "conflicting ttl") {
		t.Fatalf("mixed TTLs: %v", err)
	}

	alias := docCNAME("alias.example.test", "example.test", 60)
	other := docCNAME("ALIAS.EXAMPLE.TEST.", "other.example.test", 60)
	if _, err := New(source(alias), source(other)).Compile(ctx); err == nil || !strings.Contains(err.Error(), "conflicting CNAME targets") {
		t.Fatalf("multiple CNAME targets: %v", err)
	}
}

func TestCompileRejectsCNAMECycles(t *testing.T) {
	ctx := context.Background()
	a := docCNAME("a.example.test", "b.example.test", 60)
	b := docCNAME("b.example.test", "a.example.test", 60)
	if _, err := New(source(a), source(b)).Compile(ctx); err == nil || !strings.Contains(err.Error(), "CNAME cycle") {
		t.Fatalf("cross-source cycle: %v", err)
	}

	a.Value = a.Name
	if _, err := New(source(a)).Compile(ctx); err == nil || !strings.Contains(err.Error(), "CNAME cycle") {
		t.Fatalf("self-reference: %v", err)
	}

	a.Value = "external.example.test"
	if _, err := New(source(a, b)).Compile(ctx); err != nil {
		t.Fatalf("chain ending outside the supplied records: %v", err)
	}
}

func TestCompileDualStackRecords(t *testing.T) {
	a := docA("example.test", "192.0.2.10", 60)
	v6 := Record{Name: a.Name, Type: TypeAAAA, Value: "2001:0DB8:0:0::1", TTL: 120}
	canonical := v6
	canonical.Value = "2001:db8::1"
	plan, err := New(source(v6, a), source(canonical)).Compile(context.Background())
	if err != nil || len(plan.Records) != 2 || plan.Records[0] != a || plan.Records[1] != canonical {
		t.Fatalf("dual-stack plan: %+v, %v", plan, err)
	}

	for _, value := range []string{"192.0.2.10", "::", "::ffff:192.0.2.10", "2001:db8::1%test"} {
		v6.Value = value
		if err := v6.Validate(); err == nil {
			t.Errorf("accepted invalid AAAA value %q", value)
		}
	}
}

func TestDiffCompiledPlans(t *testing.T) {
	ctx := context.Background()
	a := docA("a.example.test", "192.0.2.10", 60)
	b := docA("b.example.test", "192.0.2.11", 60)
	newA := a
	newA.TTL = 120
	before, err := New(source(a, b)).Compile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	after, err := New(source(b, newA)).Compile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	delta, err := Diff(before, after)
	if err != nil || len(delta.Added) != 1 || delta.Added[0] != newA ||
		len(delta.Removed) != 1 || delta.Removed[0] != a {
		t.Fatalf("Diff = %+v, %v", delta, err)
	}
	delta, err = Diff(after, after)
	if err != nil || len(delta.Added) != 0 || len(delta.Removed) != 0 {
		t.Fatalf("unchanged Diff = %+v, %v", delta, err)
	}

	incomplete, err := New(source(b), source()).Compile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Diff(before, incomplete); err == nil {
		t.Fatal("incomplete observations must not imply deletions")
	}
	if _, err := Diff(Plan{}, after); err == nil {
		t.Fatal("uncompiled plan accepted")
	}
}
