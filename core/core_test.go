package core

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmitriy1ebedev/lane/guest"
	"github.com/dmitriy1ebedev/lane/health"
	"github.com/dmitriy1ebedev/lane/inventory"
	"github.com/dmitriy1ebedev/lane/module"
	"github.com/dmitriy1ebedev/lane/router"
	"github.com/dmitriy1ebedev/lane/status"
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
	features := map[string]bool{}
	for _, u := range st.Unavailable {
		features[u.Feature] = true
	}
	if len(st.Unavailable) != 2 || !features["status_snapshot"] || !features["guest"] {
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

func TestSnapshotCommandReportsUnavailableWithoutService(t *testing.T) {
	c := testCore(t)
	var out, errOut bytes.Buffer
	if code := c.Run(context.Background(), []string{"snapshot"}, &out, &errOut); code != 2 {
		t.Fatalf("code = %d, stderr = %q", code, errOut.String())
	}
	var value map[string]any
	if err := json.Unmarshal(out.Bytes(), &value); err != nil {
		t.Fatalf("json: %v: %s", err, out.String())
	}
	if value["ok"] != false {
		t.Fatalf("ok = %v", value["ok"])
	}
	items, ok := value["unavailable"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("unavailable = %v", value["unavailable"])
	}
	item, ok := items[0].(map[string]any)
	if !ok || item["feature"] != "status_snapshot" {
		t.Fatalf("item = %v", items[0])
	}
}

func TestSnapshotCommandComposesReadOnlyViews(t *testing.T) {
	c := testCore(t)
	inv, err := inventory.NewService(inventory.NewMemory(), nil)
	if err != nil {
		t.Fatal(err)
	}
	hl := health.New(func(context.Context, health.Endpoint) (health.Result, error) {
		return health.Result{OK: true}, nil
	})
	svc, err := status.New("test", inv, hl, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetStatusService(svc); err != nil {
		t.Fatal(err)
	}
	if err := c.SetStatusService(nil); err == nil {
		t.Fatal("nil status service was accepted")
	}

	var out, errOut bytes.Buffer
	if code := c.Run(context.Background(), []string{"snapshot"}, &out, &errOut); code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errOut.String())
	}
	var value struct {
		OK       bool            `json:"ok"`
		Snapshot status.Snapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(out.Bytes(), &value); err != nil {
		t.Fatalf("json: %v: %s", err, out.String())
	}
	if !value.OK || value.Snapshot.ActualMutation {
		t.Fatalf("response = %+v", value)
	}
	joined := strings.Join(value.Snapshot.Unavailable, ",")
	for _, want := range []string{"router: no driver specified", "endpoints: none registered", "host: no source"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("unavailable = %q, want %q", joined, want)
		}
	}
}

func TestGuestCommandReportsUnavailableWithoutService(t *testing.T) {
	c := testCore(t)
	var out, errOut bytes.Buffer
	if code := c.Run(context.Background(), []string{"guest", "snapshot"}, &out, &errOut); code != 2 {
		t.Fatalf("code = %d, stderr = %q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "no guest service registered") {
		t.Fatalf("output = %q", out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := c.Run(context.Background(), []string{"guest"}, &out, &errOut); code != 2 {
		t.Fatalf("code = %d", code)
	}
	if !strings.Contains(errOut.String(), "lane-core guest") {
		t.Fatalf("stderr = %q", errOut.String())
	}
}

func TestGuestCommandUsesExplicitDecisions(t *testing.T) {
	c := testCore(t)
	svc, err := guest.New(guest.NewMemory(), guest.NewUsageMemory(), guest.Policy{})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Add(guest.Guest{Name: "phone-a", Machine: "example-machine", Enabled: true, DailyMB: 1}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetGuestService(svc); err != nil {
		t.Fatal(err)
	}
	if err := c.SetGuestService(nil); err == nil {
		t.Fatal("nil guest service was accepted")
	}

	var out, errOut bytes.Buffer
	code := c.Run(context.Background(), []string{"guest", "authorize", "phone-a", "public", "0", "bucket1"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("code = %d, stderr = %q", code, errOut.String())
	}
	var allowed struct {
		OK       bool           `json:"ok"`
		Decision guest.Decision `json:"decision"`
	}
	if err := json.Unmarshal(out.Bytes(), &allowed); err != nil {
		t.Fatalf("json: %v: %s", err, out.String())
	}
	if !allowed.OK || !allowed.Decision.Allowed {
		t.Fatalf("decision = %+v", allowed)
	}

	out.Reset()
	errOut.Reset()
	code = c.Run(context.Background(), []string{"guest", "authorize", "phone-a", "private", "0", "bucket1"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("deny code = %d, stderr = %q", code, errOut.String())
	}
	var denied struct {
		OK       bool           `json:"ok"`
		Decision guest.Decision `json:"decision"`
	}
	if err := json.Unmarshal(out.Bytes(), &denied); err != nil {
		t.Fatalf("json: %v: %s", err, out.String())
	}
	if !denied.OK || denied.Decision.Allowed {
		t.Fatalf("decision = %+v", denied)
	}

	out.Reset()
	errOut.Reset()
	code = c.Run(context.Background(), []string{"guest", "snapshot"}, &out, &errOut)
	if code != 0 {
		t.Fatalf("snapshot code = %d, stderr = %q", code, errOut.String())
	}
	var snapshot struct {
		OK       bool           `json:"ok"`
		Snapshot guest.Snapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
		t.Fatalf("json: %v: %s", err, out.String())
	}
	if !snapshot.OK || len(snapshot.Snapshot.Guests) != 1 || snapshot.Snapshot.ActualMutation {
		t.Fatalf("snapshot = %+v", snapshot)
	}
}

func TestDNSCLIWorkflow(t *testing.T) {
	c, err := New("", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name, contents string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	before := write("before.json", `[{"name":"service.example.test","type":"A","value":"192.0.2.10","ttl":60}]`)
	empty := write("empty.json", `[]`)
	invalid := write("invalid.json", `[{"name":"service.example.test","typo":1}]`)
	trailing := write("trailing.json", `[] []`)
	null := write("null.json", `null`)
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"dns", "plan", before, empty}, 0, `"actual_mutation":false`},
		{[]string{"dns", "diff", before, empty}, 0, `"removed":[{"name":"service.example.test"`},
		{[]string{"dns", "diff", empty, before}, 0, `"added":[{"name":"service.example.test"`},
		{[]string{"dns", "plan", invalid}, 1, "unknown field"},
		{[]string{"dns", "plan", trailing}, 1, "extra data"},
		{[]string{"dns", "plan", null}, 1, "must contain a JSON array"},
		{[]string{"dns", "plan", dir}, 1, "must be a regular file"},
		{[]string{"dns", "plan", filepath.Join(dir, "missing.json")}, 1, `"ok":false`},
		{[]string{"dns", "diff", before}, 2, "usage:"},
	} {
		var stdout, stderr bytes.Buffer
		if code := c.Run(context.Background(), tc.args, &stdout, &stderr); code != tc.code ||
			!strings.Contains(stdout.String()+stderr.String(), tc.want) {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", tc.args, code, stdout.String(), stderr.String())
		}
	}
}

func TestIncidentTimelineCLI(t *testing.T) {
	c, err := New("", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "observations.json")
	run := func(input string, wantCode int) string {
		t.Helper()
		if err := os.WriteFile(file, []byte(input), 0600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := c.Run(context.Background(), []string{"incidents", "timeline", file}, &stdout, &stderr); code != wantCode {
			t.Fatalf("exit %d, want %d: stdout=%s stderr=%s", code, wantCode, &stdout, &stderr)
		}
		return stdout.String()
	}
	first := `{"kind":"service","start":"2026-01-01T10:00:00Z","cause":"health check failed"}`
	second := `{"kind":"service","start":"2026-01-01T11:00:00Z","recovered_at":"2026-01-01T12:00:00Z"}`
	out := run("["+second+","+first+"]", 0)
	if out != run("["+first+","+second+"]", 0) || !strings.Contains(out, `"recovered_at":null`) ||
		strings.Index(out, "10:00:00Z") >= strings.Index(out, "11:00:00Z") {
		t.Fatalf("unexpected timeline: %s", out)
	}
	if out := run("[]", 0); !strings.Contains(out, `"timeline":[]`) {
		t.Fatalf("unexpected empty timeline: %s", out)
	}
	run(`[{"kind":"service","start":"2026-01-01T12:00:00Z","recovered_at":"2026-01-01T11:00:00Z"}]`, 1)
	run(`[{"kind":"service"}]`, 1)
}

func TestOfflineDiagnostics(t *testing.T) {
	c, err := New("", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "snapshot.json")
	for _, tc := range []struct {
		input string
		code  int
		want  string
	}{
		{`{"version":"example"}`, 0, "inventory: no device observations"},
		{`{"version":"example","health":{"reports":[{"result":{"ok":true}},{"result":{"ok":false}},{"result":{}},{"result":{"ok":true},"error":"no observation"}]}}`, 0, `"health":{"healthy":1,"unavailable":2,"unhealthy":1}`},
		{`null`, 1, "expected a versioned read-only snapshot"},
		{`{"version":"example","actual_mutation":true}`, 1, "expected a versioned read-only snapshot"},
		{`{"version":"example"} {}`, 1, "extra data"},
	} {
		if err := os.WriteFile(path, []byte(tc.input), 0600); err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		if code := c.Run(context.Background(), []string{"diagnose", path}, &stdout, &stderr); code != tc.code || !strings.Contains(stdout.String(), tc.want) {
			t.Fatalf("diagnose %s: exit=%d, stdout=%s, stderr=%s", tc.input, code, &stdout, &stderr)
		}
	}
}

func TestSnapshotDiff(t *testing.T) {
	dir := t.TempDir()
	before := filepath.Join(dir, "before.json")
	after := filepath.Join(dir, "after.json")
	first := `{"version":"example","inventory":{"devices":[{"id":"removed"},{"id":"changed"}]},"health":{"reports":[]}}`
	for _, tc := range []struct {
		name, input, want string
		code              int
	}{
		{"equal", first, `"devices":[],"ok":true,"services":[],"unavailable":[]`, 0},
		{"changed", `{"version":"example","inventory":{"devices":[{"id":"changed","enabled":true},{"id":"added"}]},"health":{"reports":[]}}`,
			`"devices":[{"id":"added","change":"added"},{"id":"changed","change":"changed"},{"id":"removed","change":"removed"}]`, 0},
		{"incomplete", `{"version":"example","health":{"reports":[]}}`, `"devices":[],"ok":true,"services":[],"unavailable":["after: inventory: no device observations"]`, 0},
		{"duplicate", `{"version":"example","inventory":{"devices":[{"id":"same"},{"id":"same"}]}}`, "duplicate ID", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for path, content := range map[string]string{before: first, after: tc.input} {
				if err := os.WriteFile(path, []byte(content), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var stdout bytes.Buffer
			var compact bytes.Buffer
			code := runSnapshotDiff(context.Background(), []string{before, after}, &stdout, io.Discard)
			if err := json.Compact(&compact, stdout.Bytes()); err != nil {
				t.Fatal(err)
			}
			if code != tc.code || !strings.Contains(compact.String(), tc.want) {
				t.Fatalf("exit=%d, output=%s", code, &compact)
			}
		})
	}
}
