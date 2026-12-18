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
