# Lane public core / private modules split

## Goal
Keep Lane development fast: core patches and module patches can be built, tested, and rolled out independently.

## Repositories
- `lane` (public): clean-history core. No secrets, no private addresses, no customer data.
- `lane-ci` (private): CI/CD, deploy overlay, host-specific config, secrets, release wiring.

## Core (public)
Core must not include bypass/censorship-circumvention features by default.

Core scope:
- CLI/API/Web framework, auth/session handling, mutation/rollback/gates.
- Device inventory, profiles, DHCP reservation model, diagnostics/status.
- Router abstraction via `RouterAdapter` (any router). No vendor default in core.
- MCP port publish/watch plumbing (generic).
- Guest proxy/PAC control plane (isolation/accounting/limit/switch) without DPI bypass logic.
- Release/install machinery interfaces.

## Modules (private or optional)
- Router adapters (e.g. BE900) as plugins/adapters.
- Bypass/DPI engines, exit pools (xray/sing-box), subscriptions/providers, AWG.
- DNS policy bypass lists, realtime UDP/QUIC bypass.
- Telegram/relay real secrets and operator-specific publish config.
- Deploy/private overlay (real inventory, certs, keys, tailscale/host data).

## Build rule
Public core builds/tests without private modules (build tags / no-op adapters). Private CI composes core + selected modules.

## Publication rule
Only audited export trees are pushed to public repo. Run:

```bash
python3 scripts/public_audit.py .
```

CI blocks pushes when audit fails.
