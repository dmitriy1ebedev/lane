# Module author guide

Lane core publishes only neutral plumbing. A module is separate code that
registers an implementation with the core at application startup. The core never
imports a module by default.

## Rules

- No traffic-circumvention logic, DPI engines, bypass lists or country/ISP
  routing policy in the public tree.
- No real credentials, certificates, client profiles, inventories, addresses or
  operator identifiers in public files or fixtures.
- A module is selected by an explicit name. Empty names and implicit defaults
  are errors.
- Missing or unavailable features must be reported explicitly. Do not replace
  them with a success stub or a weaker health check.
- A module owns its secrets. The public core never reads or prints them.

## Smallest public module

`examples/moduleprovider/` is a tiny audited example. It implements
`module.Provider`, exposes an explicit `Register(registry)` helper, and does not
self-register in `init()`:

```go
type Provider struct{}

func (Provider) Descriptor() module.Descriptor {
	return module.Descriptor{
		Name:    "example-module",
		Kind:    module.KindService,
		Version: "0.0.0",
	}
}
```

Its test registers the example into a fresh core, checks `status` output, and
confirms that the router driver remains explicitly unavailable. No private
values, network calls or host mutations appear.

## Run the example

From a clean checkout, run:

```sh
go run ./examples/moduleprovider/cmd/module-demo status
go run ./cmd/lane status
```

The first command reports `example-module`; the stock command has no modules.
Both use the same public command runner and neither selects a router.
See the [compatibility policy](COMPATIBILITY.md) before publishing extensions.

## Router drivers

A concrete router driver implements `router.Adapter` and is registered through
`core.RegisterRouterDriver(name, factory)` or `router.Registry.Register`. Supply
all endpoints and credentials from the private overlay. The core supplies no
default driver and never guesses one from the host.

## Registration in a private overlay

```go
c, _ := core.New(core.Version, module.NewRegistry(), router.NewRegistry())
_ = moduleprovider.Register(c.Modules())
_ = c.RegisterRouterDriver("example-driver", exampleFactory)
```

Register only what the deployment actually uses. Keep site-specific commands
behind `core.Handler` additions instead of changing the public command set.

## Before publishing

1. Keep public examples synthetic and documentation-only.
2. Add new public files to `export_files` in `.mcpshka/opencore.json`.
3. Run the local checks:

```sh
gofmt -w .
go vet ./...
go test -race -p 1 ./...
python3 scripts/public_audit.py . --config .mcpshka/opencore.json --max-findings 0
```

4. Verify a clean export into a new directory:

```sh
python3 scripts/public_export.py --src . --dst /tmp/opencode/lane-export-module-guide
```

5. Open a pull request. Both `ci` and `public-audit` must be green on the exact
   commit before the change is announced.

See `CONTRIBUTING.md` for the fork/branch/PR workflow and `docs/MODULES.md` for
the module categories and boundary rules.

## Check a read-only driver

Call `router.CheckReadOnlyContract` from your module tests with a synthetic
factory and an explicitly named `router.Config`. The fixture must return at
least one device and must not connect to a real router. A read-only adapter
returns `router.ErrUnsupported` (or wraps it) for plan, apply and rollback.
The check also verifies that capability and device reads honor an already
cancelled context. Writable drivers need separate apply and recovery tests.
