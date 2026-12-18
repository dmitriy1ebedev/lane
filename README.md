# Lane core (public)

Lane is a self-hosted network/home combiner: one place to manage router
connections, device inventory, guest access, service health checks and release
pipelines. This repository contains the driver-neutral core.

Concrete drivers and site-specific overlays live in separate repositories. A
driver must be named explicitly; the core will never assume one.

[Public roadmap](docs/ROADMAP.md) · [Contributing](CONTRIBUTING.md)

## Layout

- `core/` — testable command router with `snapshot` and `guest` commands that
  compose the neutral packages and report explicit unavailable results.
- `cmd/lane/` — minimal binary; overlays register drivers, modules and commands.
- `router/` — driver-neutral router adapter, config and registry.
- `inventory/` — [device and profile contracts](docs/INVENTORY.md) with read-only router snapshots.
- `health/` — [caller-driven checks](docs/HEALTH.md) for ordinary self-hosted services.
- `guest/` — [guest access contracts](docs/GUEST.md) with explicit zones, switches and usage.
- `status/` — [read-only status snapshots](docs/STATUS.md) composing inventory, health and host views.
- `releases/` — [release metadata and rollback assessment](docs/RELEASES.md).
- `module/` — neutral registry for private drivers and other modules.
- `examples/moduleprovider/` — minimal audited example module and tests.
- `migrationgate/` — phase gates over supplied evidence, rollback and baseline.
- `routerbaseline/` — driver-neutral facts, capabilities, management and snapshots.
- `releasegc/` — fail-closed cleanup of unused release generations.
- `hostload/` — host pressure from caller-supplied proc/cgroup roots.
- `hostread/` — read-only Linux IPv4 route and DNS snapshots and drift reports.
- `dns/` — [deterministic DNS record compiler](docs/DNS.md) with a [first-run walkthrough](docs/DNS.md#first-run-plan-and-compare-dns-records).
- `incidents/` — outage summaries from supplied event logs and release records.
- `transaction/` — guarded mutation primitives: plans, replay, journal,
  preflight, rollback and reconciliation.
- `journal/` — durable JSON Lines storage with rotation and recovery of
  partial writes on Linux and macOS. The caller chooses the storage path.
- `docs/ARCHITECTURE.md` — core/private split and audit rule.
- `docs/HEALTH.md` — what the health-check contract guarantees.
- `docs/GUEST.md` — what guest access includes and what stays outside the core.
- `docs/STATUS.md` — what a read-only status snapshot guarantees.
- `docs/DNS.md` — what the neutral DNS record compiler guarantees.
- `docs/RELEASES.md` — release metadata and rollback assessment rules.
- `docs/MODULES.md` — how private drivers and overlays attach to the core.
- `docs/MODULE_AUTHOR_GUIDE.md` — small example and publication checks for module authors.
- `CONTRIBUTING.md` — fork/branch/PR workflow and local checks.
- `docs/RELEASE_GC.md` — what release generation cleanup protects.
- `docs/TRANSACTIONS.md` — what the transaction primitives guarantee.
- `scripts/public_audit.py` — secret and owner-identifier audit.
- `scripts/public_export.py` — clean tree export without git history.

## Offline incident timeline

Build the public binary and give it a JSON array of saved observations:

```sh
go build -o lane ./cmd/lane
cat > observations.json <<'EOF'
[
  {"kind":"service","start":"2026-01-01T10:00:00Z","cause":"health check failed"},
  {"kind":"service","start":"2026-01-01T11:00:00Z","recovered_at":"2026-01-01T11:10:00Z"}
]
EOF
./lane incidents timeline observations.json
```

The command returns a JSON timeline ordered by start time. A missing recovery
is returned as `"recovered_at":null`; time passing does not imply recovery.
`cause` is optional context from the observation. The input must be a regular
file of at most 1 MiB. Malformed input, missing required fields, or recovery
before start returns a JSON error and a nonzero exit status.

## Policy

Every published change must pass the audit. Private credentials, certificates,
client profiles, site inventories and private addresses are never exported.
The clean export copies only `export_files` from `.mcpshka/opencore.json`.
Run `python3 scripts/public_export.py --dst /path/to/new/export` from this
repository to verify and create an export without Git history.
