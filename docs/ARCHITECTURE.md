# Architecture: core and private modules

The public core is deliberately small and driver-neutral. It provides shared
contracts, state machines, journals and the CLI/API shell. It does not decide
which router vendor, tunnel provider or site policy is in use.

## Core

- Generic router adapter: explicit driver name, read/plan/apply/verify/rollback.
- Device inventory, profiles, reservations and guest access contracts.
- Health checks and status export for ordinary self-hosted services such as a
  home automation hub.
- Mutation receipts, rollback gates and release metadata.

## Private modules

- Router drivers for specific hardware and firmware.
- Tunnel and egress providers, subscriptions and site routing policies.
- Real credentials, certificates, client profiles, inventories and addresses.
- Any traffic-shaping or circumvention logic.

## Rules

1. Core has no default router driver and imports no private driver.
2. A driver is selected by explicit name and registered by the overlay.
3. Public exports come from a clean tree without private git history.
4. The audit blocks secrets and owner identifiers before publication.
