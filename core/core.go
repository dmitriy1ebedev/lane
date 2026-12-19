// Package core wires the neutral Lane packages into a small, testable
// command entrypoint. It has no default router driver and no private commands.
// Concrete overlays add drivers, modules and handlers explicitly at startup.
package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/dmitriy1ebedev/lane/dns"
	"github.com/dmitriy1ebedev/lane/guest"
	"github.com/dmitriy1ebedev/lane/health"
	"github.com/dmitriy1ebedev/lane/incidents"
	"github.com/dmitriy1ebedev/lane/inventory"
	"github.com/dmitriy1ebedev/lane/module"
	"github.com/dmitriy1ebedev/lane/router"
	"github.com/dmitriy1ebedev/lane/status"
)

// Version is the version of the public core. Overlays may pass their own
// version string to New when they build a product on top of this core.
const Version = "0.0.2"

// Handler extends the command set. It returns handled=false when the command
// belongs to another handler or to the built-in set. Handlers are tried in
// registration order before built-in commands.
type Handler func(ctx context.Context, args []string, stdout io.Writer) (handled bool, code int)

// Unavailable names a feature that has no implementation registered in this
// process. Absent features are reported, never replaced by success stubs.
type Unavailable struct {
	Feature string `json:"feature"`
	Reason  string `json:"reason"`
}

// Status is the read-only overview returned by the status command.
type Status struct {
	Version       string              `json:"version"`
	Modules       []module.Descriptor `json:"modules"`
	RouterDrivers []string            `json:"router_drivers"`
	Libraries     []string            `json:"libraries"`
	Unavailable   []Unavailable       `json:"unavailable,omitempty"`
}

var coreLibraries = []string{
	"transaction", "journal", "migrationgate", "routerbaseline",
	"releasegc", "hostload", "hostread", "incidents",
	"inventory", "health", "status", "guest", "releases", "dns",
}

// Core composes the public registries and the command router.
type Core struct {
	mu            sync.RWMutex
	version       string
	modules       *module.Registry
	routers       *router.Registry
	handlers      []Handler
	statusService *status.Service
	guestService  *guest.Service
}

// New builds a core with empty registries when none are supplied. Empty
// registries are intentional: the core never selects a driver by itself.
func New(version string, modules *module.Registry, routers *router.Registry) (*Core, error) {
	if version == "" {
		version = Version
	}
	if modules == nil {
		modules = module.NewRegistry()
	}
	if routers == nil {
		routers = router.NewRegistry()
	}
	return &Core{version: version, modules: modules, routers: routers}, nil
}

// Version returns the version reported by the core.
func (c *Core) Version() string { return c.version }

// Modules returns the module registry for overlay registration.
func (c *Core) Modules() *module.Registry { return c.modules }

// Routers returns the router registry for overlay registration.
func (c *Core) Routers() *router.Registry { return c.routers }

// RegisterModule adds a public metadata provider under its explicit name.
func (c *Core) RegisterModule(p module.Provider) error {
	if c.modules == nil {
		return errors.New("core: module registry is missing")
	}
	return c.modules.Register(p)
}

// RegisterRouterDriver adds a router factory under an explicit driver name.
func (c *Core) RegisterRouterDriver(name string, factory router.Factory) error {
	if c.routers == nil {
		return errors.New("core: router registry is missing")
	}
	return c.routers.Register(name, factory)
}

// SetStatusService installs the read-only status composer used by `snapshot`.
// Without it the command reports an explicit unavailable result.
func (c *Core) SetStatusService(s *status.Service) error {
	if s == nil {
		return errors.New("core: status service required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.statusService = s
	return nil
}

// SetGuestService installs the read-only guest decision service used by
// `guest snapshot` and `guest authorize`. Without it both report unavailable.
func (c *Core) SetGuestService(s *guest.Service) error {
	if s == nil {
		return errors.New("core: guest service required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.guestService = s
	return nil
}

// AddHandler installs an extension command handler. Nil handlers are refused.
// It is not safe to call AddHandler concurrently with Run.
func (c *Core) AddHandler(h Handler) error {
	if h == nil {
		return errors.New("core: nil handler")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.handlers = append(c.handlers, h)
	return nil
}

// Status reports what is actually registered in this process.
func (c *Core) Status() Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	st := Status{
		Version:       c.version,
		Modules:       []module.Descriptor{},
		RouterDrivers: []string{},
		Libraries:     append([]string(nil), coreLibraries...),
		Unavailable:   []Unavailable{},
	}
	if c.modules != nil {
		st.Modules = c.modules.Descriptors()
	}
	if c.routers != nil {
		st.RouterDrivers = c.routers.Names()
	}
	if len(st.Modules) == 0 {
		st.Unavailable = append(st.Unavailable, Unavailable{Feature: "modules", Reason: "no module registered"})
	}
	if len(st.RouterDrivers) == 0 {
		st.Unavailable = append(st.Unavailable, Unavailable{Feature: "router", Reason: "no driver registered"})
	}
	if c.statusService == nil {
		st.Unavailable = append(st.Unavailable, Unavailable{Feature: "status_snapshot", Reason: "no status service registered"})
	}
	if c.guestService == nil {
		st.Unavailable = append(st.Unavailable, Unavailable{Feature: "guest", Reason: "no guest service registered"})
	}
	return st
}

// Run dispatches one command. It never mutates the host, router or network.
func (c *Core) Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if ctx == nil {
		ctx = context.Background()
	}
	if stdout == nil || stderr == nil {
		return 2
	}
	if len(args) == 0 {
		c.usage(stderr)
		return 2
	}

	c.mu.RLock()
	handlers := append([]Handler(nil), c.handlers...)
	c.mu.RUnlock()
	for _, h := range handlers {
		handled, code := h(ctx, args, stdout)
		if handled {
			return code
		}
	}

	switch args[0] {
	case "help", "-h", "--help":
		c.usage(stdout)
		return 0
	case "version":
		return writeJSON(stdout, stderr, map[string]any{"ok": true, "version": c.version})
	case "modules":
		descriptors := []module.Descriptor{}
		if c.modules != nil {
			descriptors = c.modules.Descriptors()
		}
		return writeJSON(stdout, stderr, map[string]any{"ok": true, "modules": descriptors})
	case "drivers":
		names := []string{}
		if c.routers != nil {
			names = c.routers.Names()
		}
		return writeJSON(stdout, stderr, map[string]any{"ok": true, "drivers": names})
	case "status":
		return writeJSON(stdout, stderr, c.Status())
	case "snapshot":
		if len(args) > 1 && args[1] == "diff" {
			return runSnapshotDiff(ctx, args[2:], stdout, stderr)
		}
		return c.runSnapshot(ctx, stdout, stderr)
	case "overview":
		return runOverview(ctx, args[1:], stdout, stderr)
	case "diagnose":
		return runOfflineDiagnostics(ctx, args[1:], stdout, stderr)
	case "incidents":
		return runIncidentTimeline(ctx, args[1:], stdout, stderr)
	case "dns":
		return runDNS(ctx, args[1:], stdout, stderr)
	case "guest":
		return c.runGuest(ctx, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "lane-core: unknown command %q\n", args[0])
		c.usage(stderr)
		return 2
	}
}

func (c *Core) runSnapshot(ctx context.Context, stdout, stderr io.Writer) int {
	c.mu.RLock()
	svc := c.statusService
	c.mu.RUnlock()
	if svc == nil {
		return writeUnavailable(stdout, stderr, Unavailable{Feature: "status_snapshot", Reason: "no status service registered"})
	}
	snap, err := svc.Snapshot(ctx, nil)
	if err != nil {
		return writeCommandError(stdout, stderr, err)
	}
	return writeJSON(stdout, stderr, map[string]any{"ok": true, "snapshot": snap})
}

func (c *Core) runGuest(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		c.guestUsage(stderr)
		return 2
	}
	c.mu.RLock()
	svc := c.guestService
	c.mu.RUnlock()
	switch args[0] {
	case "snapshot":
		if len(args) != 1 {
			c.guestUsage(stderr)
			return 2
		}
		if svc == nil {
			return writeUnavailable(stdout, stderr, Unavailable{Feature: "guest", Reason: "no guest service registered"})
		}
		snap, err := svc.Snapshot()
		if err != nil {
			return writeCommandError(stdout, stderr, err)
		}
		return writeJSON(stdout, stderr, map[string]any{"ok": true, "snapshot": snap})
	case "authorize":
		if len(args) != 5 {
			c.guestUsage(stderr)
			return 2
		}
		if svc == nil {
			return writeUnavailable(stdout, stderr, Unavailable{Feature: "guest", Reason: "no guest service registered"})
		}
		amount, err := strconv.ParseInt(args[3], 10, 64)
		if err != nil {
			return writeCommandError(stdout, stderr, fmt.Errorf("guest: invalid bytes %q", args[3]))
		}
		req := guest.Request{Guest: args[1], Zone: guest.Zone(args[2]), Bytes: amount, Day: args[4]}
		decision, err := svc.Authorize(ctx, req)
		if err != nil {
			return writeCommandError(stdout, stderr, err)
		}
		return writeJSON(stdout, stderr, map[string]any{"ok": true, "decision": decision})
	default:
		c.guestUsage(stderr)
		return 2
	}
}

func writeUnavailable(stdout, stderr io.Writer, item Unavailable) int {
	if code := writeJSON(stdout, stderr, map[string]any{"ok": false, "unavailable": []Unavailable{item}}); code != 0 {
		return code
	}
	return 2
}

func writeCommandError(stdout, stderr io.Writer, err error) int {
	if code := writeJSON(stdout, stderr, map[string]any{"ok": false, "error": err.Error()}); code != 0 {
		return code
	}
	return 1
}

func (c *Core) usage(out io.Writer) {
	fmt.Fprintln(out, "lane-core <command> [args]")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "commands:")
	fmt.Fprintln(out, "  version   print core version")
	fmt.Fprintln(out, "  modules   list registered modules")
	fmt.Fprintln(out, "  drivers   list registered router drivers")
	fmt.Fprintln(out, "  status    report registered adapters and libraries")
	fmt.Fprintln(out, "  snapshot  read live status or diff two saved snapshots")
	fmt.Fprintln(out, "  guest     guest snapshot and authorization (requires a guest service)")
	fmt.Fprintln(out, "  dns       compile or compare DNS record files")
	fmt.Fprintln(out, "  incidents order saved incident observations")
	fmt.Fprintln(out, "  overview  render a read-only HTML overview from saved observations")
	fmt.Fprintln(out, "  diagnose  summarize an offline status snapshot")
	fmt.Fprintln(out, "  help      show this help")
}

func (c *Core) guestUsage(out io.Writer) {
	fmt.Fprintln(out, "lane-core guest <subcommand> [args]")
	fmt.Fprintln(out, "  snapshot                         show read-only guest records")
	fmt.Fprintln(out, "  authorize <name> <zone> <bytes> <day>")
	fmt.Fprintln(out, "                                   return an explicit allow/deny decision")
}

func writeJSON(stdout, stderr io.Writer, value any) int {
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(value); err != nil {
		fmt.Fprintln(stderr, "lane-core: encode response:", err)
		return 1
	}
	return 0
}

func runDNS(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	switch {
	case len(args) >= 2 && args[0] == "plan":
		plan, err := compileDNSFiles(ctx, args[1:])
		if err != nil {
			return writeCommandError(stdout, stderr, err)
		}
		return writeJSON(stdout, stderr, map[string]any{"ok": true, "plan": plan})
	case len(args) == 3 && args[0] == "diff":
		before, err := compileDNSFiles(ctx, args[1:2])
		if err != nil {
			return writeCommandError(stdout, stderr, err)
		}
		after, err := compileDNSFiles(ctx, args[2:])
		if err != nil {
			return writeCommandError(stdout, stderr, err)
		}
		delta, err := dns.Diff(before, after)
		if err != nil {
			return writeCommandError(stdout, stderr, err)
		}
		return writeJSON(stdout, stderr, map[string]any{"ok": true, "delta": delta})
	default:
		fmt.Fprintln(stderr, "usage: lane dns plan <records.json> [more.json ...]")
		fmt.Fprintln(stderr, "       lane dns diff <before.json> <after.json>")
		return 2
	}
}

func compileDNSFiles(ctx context.Context, paths []string) (dns.Plan, error) {
	sources := make([]dns.Source, 0, len(paths))
	for _, path := range paths {
		sources = append(sources, dns.SourceFunc(func(ctx context.Context) ([]dns.Record, error) {
			return readJSONArray[dns.Record](ctx, path, "dns")
		}))
	}
	return dns.New(sources...).Compile(ctx)
}

func readJSONArray[T any](ctx context.Context, path, feature string) ([]T, error) {
	var records []T
	if err := readJSONFile(ctx, path, feature, &records); err != nil {
		return nil, err
	}
	if records == nil {
		return nil, fmt.Errorf("%s: %q must contain a JSON array", feature, path)
	}
	return records, nil
}

func readJSONFile(ctx context.Context, path, feature string, target any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s: %q must be a regular file", feature, path)
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()

	const maxBytes = 1 << 20
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return fmt.Errorf("%s: read %q: %w", feature, path, err)
	}
	if len(data) > maxBytes {
		return fmt.Errorf("%s: %q exceeds the 1 MiB input limit", feature, path)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("%s: decode %q: %w", feature, path, err)
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return fmt.Errorf("%s: extra data after the JSON value in %q", feature, path)
	}
	return ctx.Err()
}

func runIncidentTimeline(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 || args[0] != "timeline" {
		fmt.Fprintln(stderr, "usage: lane incidents timeline <observations.json>")
		return 2
	}
	entries, err := readJSONArray[incidents.TimelineEntry](ctx, args[1], "incidents")
	if err != nil {
		return writeCommandError(stdout, stderr, err)
	}
	timeline, err := incidents.Timeline(entries)
	if err != nil {
		return writeCommandError(stdout, stderr, err)
	}
	if err := ctx.Err(); err != nil {
		return writeCommandError(stdout, stderr, err)
	}
	return writeJSON(stdout, stderr, map[string]any{"ok": true, "timeline": timeline})
}

type savedHealthReport struct {
	health.Report
	Result *struct {
		health.Result
		OK *bool `json:"ok"`
	} `json:"result"`
}

type savedSnapshot struct {
	status.Snapshot
	Health struct {
		Reports     []savedHealthReport `json:"reports"`
		Unavailable []string            `json:"unavailable,omitempty"`
	} `json:"health"`
}

func readSavedSnapshot(ctx context.Context, path, feature string) (*savedSnapshot, error) {
	var saved *savedSnapshot
	if err := readJSONFile(ctx, path, feature, &saved); err != nil {
		return nil, err
	}
	if saved == nil || strings.TrimSpace(saved.Version) == "" || saved.ActualMutation {
		return nil, fmt.Errorf("%s: expected a versioned read-only snapshot", feature)
	}
	return saved, nil
}

func savedHealthState(report savedHealthReport) string {
	switch {
	case report.Error != "" || report.Result == nil || report.Result.OK == nil:
		return "unavailable"
	case *report.Result.OK:
		return "healthy"
	default:
		return "unhealthy"
	}
}

func runOfflineDiagnostics(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: lane diagnose <snapshot.json>")
		return 2
	}
	saved, err := readSavedSnapshot(ctx, args[0], "diagnose")
	if err != nil {
		return writeCommandError(stdout, stderr, err)
	}

	return writeJSON(stdout, stderr, savedDiagnostics(saved))
}

func savedDiagnostics(saved *savedSnapshot) map[string]any {
	devices := saved.Inventory.Devices
	unavailable := append([]string{}, saved.Unavailable...)
	unavailable = append(unavailable, saved.Inventory.Unavailable...)
	unavailable = append(unavailable, saved.Health.Unavailable...)
	if devices == nil {
		unavailable = append(unavailable, "inventory: no device observations")
	}
	if len(saved.Health.Reports) == 0 {
		unavailable = append(unavailable, "health: no endpoint observations")
	}
	counts := map[string]int{"healthy": 0, "unhealthy": 0, "unavailable": 0}
	for _, report := range saved.Health.Reports {
		counts[savedHealthState(report)]++
	}
	slices.Sort(unavailable)
	result := map[string]any{
		"ok": true, "version": saved.Version, "devices": devices,
		"health": counts, "unavailable": slices.Compact(unavailable),
		"actual_mutation": false,
	}
	if saved.Mesh != nil {
		result["mesh"] = saved.Mesh
	}
	return result
}

type snapshotChange struct {
	ID     string `json:"id"`
	Change string `json:"change"`
}

func diffRows[T any](before, after []T, id func(T) string, equal func(T, T) bool) ([]snapshotChange, error) {
	index := func(rows []T) (map[string]T, error) {
		out := make(map[string]T, len(rows))
		for _, row := range rows {
			key := id(row)
			_, exists := out[key]
			if strings.TrimSpace(key) == "" || exists {
				return nil, fmt.Errorf("missing or duplicate ID %q", key)
			}
			out[key] = row
		}
		return out, nil
	}
	left, err := index(before)
	if err != nil {
		return nil, err
	}
	right, err := index(after)
	if err != nil {
		return nil, err
	}
	changes := []snapshotChange{}
	if before == nil || after == nil {
		return changes, nil
	}
	for key, prev := range left {
		next, exists := right[key]
		switch {
		case !exists:
			changes = append(changes, snapshotChange{key, "removed"})
		case !equal(prev, next):
			changes = append(changes, snapshotChange{key, "changed"})
		}
	}
	for key := range right {
		if _, exists := left[key]; !exists {
			changes = append(changes, snapshotChange{key, "added"})
		}
	}
	slices.SortFunc(changes, func(a, b snapshotChange) int { return strings.Compare(a.ID, b.ID) })
	return changes, nil
}

func runSnapshotDiff(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(stderr, "usage: lane snapshot diff <before.json> <after.json>")
		return 2
	}
	before, err := readSavedSnapshot(ctx, args[0], "snapshot diff")
	if err != nil {
		return writeCommandError(stdout, stderr, err)
	}
	after, err := readSavedSnapshot(ctx, args[1], "snapshot diff")
	if err != nil {
		return writeCommandError(stdout, stderr, err)
	}
	unavailable := []string{}
	for idx, saved := range []*savedSnapshot{before, after} {
		side := [2]string{"before: ", "after: "}[idx]
		for _, group := range [][]string{saved.Unavailable, saved.Inventory.Unavailable, saved.Health.Unavailable} {
			for _, reason := range group {
				unavailable = append(unavailable, side+reason)
			}
		}
		if saved.Inventory.Devices == nil {
			unavailable = append(unavailable, side+"inventory: no device observations")
		}
		if saved.Health.Reports == nil {
			unavailable = append(unavailable, side+"health: no endpoint observations")
		}
		for _, report := range saved.Health.Reports {
			if savedHealthState(report) == "unavailable" {
				unavailable = append(unavailable, side+"health: no outcome for "+report.Endpoint.ID)
			}
		}
	}
	devices, err := diffRows(before.Inventory.Devices, after.Inventory.Devices,
		func(d inventory.Device) string { return d.ID },
		func(a, b inventory.Device) bool { return a == b })
	if err != nil {
		return writeCommandError(stdout, stderr, fmt.Errorf("snapshot diff: devices: %w", err))
	}
	services, err := diffRows(before.Health.Reports, after.Health.Reports,
		func(r savedHealthReport) string { return r.Endpoint.ID },
		func(a, b savedHealthReport) bool {
			return a.Endpoint == b.Endpoint && savedHealthState(a) == savedHealthState(b)
		})
	if err != nil {
		return writeCommandError(stdout, stderr, fmt.Errorf("snapshot diff: services: %w", err))
	}
	slices.Sort(unavailable)
	return writeJSON(stdout, stderr, map[string]any{
		"ok": true, "devices": devices, "services": services,
		"unavailable": slices.Compact(unavailable), "actual_mutation": false,
	})
}
