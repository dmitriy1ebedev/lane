package module

import "testing"

type fakeProvider struct{ d Descriptor }

func (p fakeProvider) Descriptor() Descriptor { return p.d }

func TestRegistryRequiresExplicitName(t *testing.T) {
	r := NewRegistry()
	if _, err := r.Open(""); err == nil {
		t.Fatal("empty name must be rejected")
	}
	if err := r.Register(fakeProvider{Descriptor{Kind: KindDriver}}); err == nil {
		t.Fatal("provider without name must be rejected")
	}
}

func TestRegistryRegisterOpenAndList(t *testing.T) {
	r := NewRegistry()
	for _, p := range []fakeProvider{
		{Descriptor{Name: "generic-router", Kind: KindDriver, Version: "1.0.0"}},
		{Descriptor{Name: "guest-access", Kind: KindAccess}},
	} {
		if err := r.Register(p); err != nil {
			t.Fatalf("register: %v", err)
		}
	}
	if err := r.Register(fakeProvider{Descriptor{Name: "generic-router", Kind: KindDriver}}); err == nil {
		t.Fatal("duplicate name must be rejected")
	}
	p, err := r.Open("guest-access")
	if err != nil || p.Descriptor().Kind != KindAccess {
		t.Fatalf("open: %v %#v", err, p)
	}
	names := r.Names()
	if len(names) != 2 || names[0] != "generic-router" || names[1] != "guest-access" {
		t.Fatalf("names = %v", names)
	}
	ds := r.Descriptors()
	if len(ds) != 2 || ds[0].Name != "generic-router" || ds[1].Version != "" {
		t.Fatalf("descriptors = %#v", ds)
	}
}
