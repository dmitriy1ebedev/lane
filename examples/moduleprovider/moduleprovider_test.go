package moduleprovider_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/dmitriy1ebedev/lane/core"
	"github.com/dmitriy1ebedev/lane/examples/moduleprovider"
	"github.com/dmitriy1ebedev/lane/module"
)

func TestExampleRegistersIntoFreshCore(t *testing.T) {
	c, err := core.New(core.Version, module.NewRegistry(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := moduleprovider.Register(c.Modules()); err != nil {
		t.Fatal(err)
	}
	descriptors := c.Modules().Descriptors()
	if len(descriptors) != 1 || descriptors[0].Name != moduleprovider.Name {
		t.Fatalf("descriptors = %+v", descriptors)
	}

	var out bytes.Buffer
	if code := c.Run(context.Background(), []string{"status"}, &out, &out); code != 0 {
		t.Fatalf("status code = %d: %s", code, out.String())
	}
	if !strings.Contains(out.String(), `"name":"example-module"`) {
		t.Fatalf("module missing from status: %s", out.String())
	}
	if !strings.Contains(out.String(), `"feature":"router"`) {
		t.Fatalf("router should remain explicitly unavailable: %s", out.String())
	}
}

func TestRegisterRequiresRegistry(t *testing.T) {
	if err := moduleprovider.Register(nil); err == nil {
		t.Fatal("nil registry accepted")
	}
}

func TestDuplicateRegistrationRejected(t *testing.T) {
	registry := module.NewRegistry()
	if err := moduleprovider.Register(registry); err != nil {
		t.Fatal(err)
	}
	if err := moduleprovider.Register(registry); err == nil {
		t.Fatal("duplicate registration accepted")
	}
}
