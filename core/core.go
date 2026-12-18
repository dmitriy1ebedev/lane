// Package core wires the neutral Lane packages into a small, testable
// command entrypoint. It has no default router driver and no private commands.
// Concrete overlays add drivers, modules and handlers explicitly at startup.
package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/dmitriy1ebedev/lane/module"
	"github.com/dmitriy1ebedev/lane/router"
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
	"inventory", "health", "status", "guest", "releases",
}

// Core composes the public registries and the command router.
type Core struct {
	mu       sync.RWMutex
	version  string
	modules  *module.Registry
	routers  *router.Registry
	handlers []Handler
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
	default:
		fmt.Fprintf(stderr, "lane-core: unknown command %q\n", args[0])
		c.usage(stderr)
		return 2
	}
}

func (c *Core) usage(out io.Writer) {
	fmt.Fprintln(out, "lane-core <command> [args]")
	fmt.Fprintln(out)
	fmt.Fprintln(out, "commands:")
	fmt.Fprintln(out, "  version   print core version")
	fmt.Fprintln(out, "  modules   list registered modules")
	fmt.Fprintln(out, "  drivers   list registered router drivers")
	fmt.Fprintln(out, "  status    report registered adapters and libraries")
	fmt.Fprintln(out, "  help      show this help")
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
