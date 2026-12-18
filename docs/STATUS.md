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
