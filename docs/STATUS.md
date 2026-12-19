# Status snapshot contract

`status` composes read-only views from the neutral core. It never opens a
connection, chooses a target, reads a site-specific path or changes a router,
a service or the host. `ActualMutation` is always `false`.

A `Service` requires an explicit version, an inventory service and a health
checker. A host source is optional; when absent it produces
`host: no source` in `Unavailable`. A `Snapshot` reads each source once:

- inventory: local device/profile records plus optional devices from an
  explicitly named router driver;
- health: one caller-supplied probe result per registered endpoint;
- host: one caller-supplied host observation (route/DNS baseline, load and top
  units).

Missing layers are listed in the sorted, deduplicated `Unavailable` array. They
are never reported as empty healthy results. A source error fails the whole
snapshot, so no partial view can look complete. Probe errors stay attached to
their individual health reports.

Fixtures use documentation addresses and example names. Real credentials,
routers, service URLs and host paths belong in private overlays.

## CLI

`lane-core snapshot` exposes a composed read-only snapshot. An overlay must
first attach a service with `core.SetStatusService`; without it the command
returns code 2 and an explicit `status_snapshot: no status service registered`
unavailable item. The CLI passes a nil router config, so `router: no driver
specified` stays in `Unavailable` rather than selecting a default driver. The
command never mutates the host, a router or a service.

## Offline diagnostics

Build the binary and summarize the `snapshot` object from a saved `lane snapshot` response.
This synthetic example supplies that object directly:

```sh
go build -o lane ./cmd/lane
cat > snapshot.json <<'EOF'
{
  "version": "example",
  "inventory": {"devices": [{"id":"demo","name":"Demo device","enabled":true}]},
  "health": {"reports": [
    {"result":{"ok":true}},
    {"result":{"ok":false}},
    {"error":"probe unavailable"}
  ]}
}
EOF
./lane diagnose snapshot.json
```

The report lists the observed devices and counts healthy, unhealthy and
unavailable endpoint observations separately. A probe error or missing result
counts as unavailable. Missing device or endpoint observations are listed
under `unavailable`. Existing inventory and health availability notes are
preserved. The command reads a local JSON file of at most 1 MiB and makes no
live probes or changes.

## Compare saved snapshots

Pass two bare snapshot objects (the same input as for `diagnose`), oldest
first. For example, from a clean checkout:

```sh
go build -o lane ./cmd/lane
cat > before.json <<'EOF'
{"version":"example","inventory":{"devices":[{"id":"demo","enabled":true}]},"health":{"reports":[{"endpoint":{"id":"web"},"result":{"ok":true}}]}}
EOF
cat > after.json <<'EOF'
{"version":"example","inventory":{"devices":[{"id":"demo","enabled":false}]},"health":{"reports":[{"endpoint":{"id":"web"},"result":{"ok":false}}]}}
EOF
./lane snapshot diff before.json after.json
```

The example reports `changed` for device `demo` and service `web`. Each
list is sorted by ID and distinguishes `added`, `removed` and `changed`.
Service comparisons use endpoint configuration and health outcome; changing
probe latency alone is ignored. Missing or null lists suppress comparisons for
that category and are reported under `unavailable`. An explicit empty list
is a known empty observation. Probe errors and missing outcomes are also
listed under `unavailable`. Duplicate or blank IDs are input errors. This
command reads only the two local files.

## Read-only HTML overview

Render a saved snapshot and incident list to a local HTML file, then open it in a
browser. For a synthetic first run, reuse the snapshot from the diagnostics
example and create an incident list:

```sh
cat > incidents.json <<'EOF'
[{"kind":"Example outage","start":"2026-01-01T12:00:00Z","recovered_at":null}]
EOF
./lane overview snapshot.json incidents.json > overview.html
```

The page displays inventory, health outcomes, incident times and availability
notes. Missing observation lists and probe outcomes are shown as unavailable;
an incident without a recovery timestamp is shown as recovery unknown. The
page is static HTML: it starts no server and includes no scripts, live requests,
credentials or controls. Keep rendered reports containing real data private.

## Read-only HTTP API and web shell

Embed `core.NewReadOnlyHandler(ctx, snapshotPath, incidentsPath)` with the same
local files used by `lane overview`. It validates and loads both files before
returning the handler. Mount it at the root of an operator-controlled HTTP
server; the caller owns the listener and access control. Requests never read
files or trigger probes or changes. To refresh the data, construct a new handler.

- `GET /` renders the overview, including unavailable observations.
- `GET /api/v1/snapshot` returns the saved snapshot as JSON.
- `GET /api/v1/diagnostics` returns the same JSON report as `lane diagnose`.

These routes also support HEAD. Responses are marked no-store.

### Service links and Home Assistant fixture

The overview links HTTP health observations to explicitly supplied absolute
HTTP(S) targets without credentials, queries or fragments. Other targets
remain plain text. The overview renders saved observations without probing.
To reproduce the Home Assistant fixture, run
`go test ./core -run TestOverviewHomeAssistantFixture`. It uses a local
synthetic endpoint and an explicitly supplied probe.

## Mesh observations

Use `Service.WithMesh` with an explicit read-only source, clock and maximum
observation age. Mesh is optional in saved snapshots. Each row has an ID,
reachability, path, observation time and an optional public-safe error. Stale
rows display unknown reachability and path; saved views preserve freshness as
computed at capture time. No configured mesh source means no mesh section.
