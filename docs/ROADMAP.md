# Lane core — public roadmap

This roadmap covers only the public core and its public module interfaces.
It is a living document. Private site configuration, real credentials,
provider subscriptions, circumvention engines and operator-specific acceptance
proofs are tracked outside this repository.

## Principles

- The core is driver-neutral and has no default router.
- Concrete drivers and overlays are selected by explicit name.
- The core contains no traffic-circumvention logic.
- Public fixtures use documentation ranges and example names only.
- Every change must pass the secret/identifier audit and the clean export.
- Missing optional features return an explicit unavailable result; they never
  report a false success or a weaker health check.

## Done — public core

- Driver-neutral router adapter and registry (`router/`).
- Neutral module registry (`module/`).
- Guarded mutation primitives: plans, replay, journal, preflight, rollback and
  reconciliation (`transaction/`).
- Durable JSON Lines journal with rotation and partial-write repair
  (`journal/`).
- Host pressure reader from caller-supplied proc/cgroup roots (`hostload/`).
- Read-only Linux IPv4 route and DNS snapshots with drift reports (`hostread/`).
- Outage summaries from supplied event logs and release records (`incidents/`).
- Phase gates over supplied evidence, rollback and baseline (`migrationgate/`).
- Driver-neutral facts, capabilities, management and snapshots
  (`routerbaseline/`).
- Root-scoped, fail-closed release generation cleanup (`releasegc/`).
- Minimal public CLI entrypoint with extension handlers and explicit unavailable
  results (`core/`, `cmd/lane/`).
- Secret/identifier audit and clean export scripts.
- Device and profile contracts with read-only inventory snapshots and fake adapter tests.
- Caller-driven health-check contracts with synthetic probe tests (`health/`).
- CI and audit on both `push` and `pull_request`, with SHA-256 checkout support.

## In progress

- Read-only status API composing inventory, host and health summaries with
  explicit unavailable results.

## Planned — public

- Guest access contracts: isolation, accounting and limits without DPI bypass.
- Read-only status API with explicit unavailable/no-mutation results.
- Release metadata and rollback-ticket API integration.
- Module author guide with small, audited examples.

## Explicitly outside public scope

- Router vendor or firmware defaults: concrete drivers live in private modules.
- VPN/tunnel/egress providers, subscriptions and site routing policies.
- Traffic circumvention, DPI engines and domain bypass lists.
- Real credentials, certificates, client profiles, inventories, addresses and
  operator-specific network identifiers.
- Operator-specific acceptance proofs such as live rollbacks, long soaks or
  phone-based acceptance.

## Contributing

See `CONTRIBUTING.md`. Use issues and discussions for proposals; keep examples
synthetic. External contributors normally work in a fork and open a pull
request. Trusted collaborators may push branches to this repository, but
`main` is protected: changes enter through reviewed pull requests with green
CI and audit checks.
