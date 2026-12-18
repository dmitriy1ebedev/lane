package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/dmitriy1ebedev/lane/module"
	"github.com/dmitriy1ebedev/lane/router"
)

type exampleModule struct{}

func (exampleModule) Descriptor() module.Descriptor {
	return module.Descriptor{Name: "example-module", Kind: module.KindService, Version: "1"}
}

func testCore(t *testing.T) *Core {
	t.Helper()
	c, err := New("", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func runJSON(t *testing.T, c *Core, args ...string) map[string]any {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := c.Run(context.Background(), args, &out, &errOut); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errOut.String())
	}
	var value map[string]any
	if err := json.Unmarshal(out.Bytes(), &value); err != nil {
		t.Fatalf("json: %v: %s", err, out.String())
	}
	return value
}

func TestNewHasNoDefaults(t *testing.T) {
	c := testCore(t)
	if c.Version() != Version {
		t.Fatalf("version = %q, want %q", c.Version(), Version)
	}
	st := c.Status()
	if len(st.Modules) != 0 || len(st.RouterDrivers) != 0 {
		t.Fatalf("unexpected defaults: %+v", st)
	}
	features := map[string]bool{}
	for _, u := range st.Unavailable {
		features[u.Feature] = true
		if u.Reason == "" {
			t.Fatalf("empty reason for %q", u.Feature)
		}
	}
	if !features["modules"] || !features["router"] {
		t.Fatalf("unavailable = %+v", st.Unavailable)
	}
	if len(st.Libraries) == 0 {
		t.Fatal("libraries are empty")
	}
}

func TestRegistrationIsExplicit(t *testing.T) {
	c := testCore(t)
	if err := c.RegisterModule(exampleModule{}); err != nil {
		t.Fatal(err)
	}
	if err := c.RegisterRouterDriver("example-driver", func(router.Config) (router.Adapter, error) {
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.RegisterModule(exampleModule{}); err == nil {
		t.Fatal("duplicate module was accepted")
	}
	if err := c.RegisterRouterDriver("", func(router.Config) (router.Adapter, error) {
		return nil, nil
	}); err == nil {
		t.Fatal("empty driver name was accepted")
	}

	st := c.Status()
	if len(st.Modules) != 1 || st.Modules[0].Name != "example-module" {
		t.Fatalf("modules = %+v", st.Modules)
	}
	if len(st.RouterDrivers) != 1 || st.RouterDrivers[0] != "example-driver" {
		t.Fatalf("drivers = %+v", st.RouterDrivers)
	}
	if len(st.Unavailable) != 0 {
		t.Fatalf("unavailable = %+v", st.Unavailable)
	}
}

func TestBuiltinCommands(t *testing.T) {
	c := testCore(t)
	if got := runJSON(t, c, "version")["version"]; got != Version {
		t.Fatalf("version = %v", got)
	}
	if got := runJSON(t, c, "modules")["modules"]; got == nil {
		t.Fatal("modules response missing")
	}
	if got := runJSON(t, c, "drivers")["drivers"]; got == nil {
		t.Fatal("drivers response missing")
	}
	if got := runJSON(t, c, "status")["libraries"]; got == nil {
		t.Fatal("status response missing libraries")
	}

	var out, errOut bytes.Buffer
	if code := c.Run(context.Background(), []string{"help"}, &out, &errOut); code != 0 {
		t.Fatalf("help code = %d", code)
	}
	if !strings.Contains(out.String(), "lane-core <command>") {
		t.Fatalf("help = %q", out.String())
	}
}

func TestUnknownCommandFailsClosed(t *testing.T) {
	c := testCore(t)
	var out, errOut bytes.Buffer
	code := c.Run(context.Background(), []string{"configure"}, &out, &errOut)
	if code != 2 {
		t.Fatalf("code = %d", code)
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q", out.String())
	}
	if !strings.Contains(errOut.String(), "unknown command") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func TestHandlerExtension(t *testing.T) {
	c := testCore(t)
	if err := c.AddHandler(nil); err == nil {
		t.Fatal("nil handler was accepted")
	}
	if err := c.AddHandler(func(_ context.Context, _ []string, _ io.Writer) (bool, int) {
		return false, 0
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.AddHandler(func(_ context.Context, args []string, stdout io.Writer) (bool, int) {
		if len(args) > 0 && args[0] == "ping" {
			_, _ = io.WriteString(stdout, "pong\n")
			return true, 0
		}
		return false, 0
	}); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	if code := c.Run(context.Background(), []string{"ping"}, &out, &errOut); code != 0 {
		t.Fatalf("ping code = %d", code)
	}
	if out.String() != "pong\n" {
		t.Fatalf("ping output = %q", out.String())
	}

	if got := runJSON(t, c, "version")["version"]; got != Version {
		t.Fatalf("builtin command was shadowed: %v", got)
	}
}

func TestRunRefusesNilWriters(t *testing.T) {
	c := testCore(t)
	if code := c.Run(context.Background(), []string{"version"}, nil, io.Discard); code != 2 {
		t.Fatalf("code = %d", code)
	}
}
