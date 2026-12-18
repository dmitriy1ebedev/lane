# Modules

The public core is intentionally small and neutral. It owns only the shared
plumbing that is safe to publish: typed configuration, adapter registries,
plan/apply/rollback results, and redacted diagnostics.

A module is a separate package or repository that registers an implementation
with the core. A module is never imported by the public core by default.

See `docs/MODULE_AUTHOR_GUIDE.md` for a small audited example and publication checks.

## Rules

- The core must not assume a router vendor, country, ISP, or network policy.
- The core must not contain traffic-circumvention logic, private credentials,
  client identities, site inventories, or real addresses.
- A driver is selected explicitly by name; an empty name is an error.
- A module owns its secrets and keeps them outside the public tree.
- Public fixtures use documentation ranges and example names only.

## Module categories

- **Drivers** — concrete router/firmware adapters. They implement the core
  adapter interface and are registered by name.
- **Access modules** — guest access, service links, health checks. They may use
  the core registry but must not embed site-specific data.
- **Private overlays** — site inventories, certificates, client profiles,
  operator-specific policies and any censorship-circumvention engine. These
  never enter the public tree.

## Adding a module

1. Implement the core interface in a separate package.
2. Register it with an explicit name in the private application entrypoint.
3. Keep configuration examples in the public tree; keep real values private.
4. Run `python3 scripts/public_audit.py .` before publishing any change.
