# Lane (public core)

Public-safe core workspace for Lane.

Status: bootstrap skeleton. The full source is being split from a private working repository into:
- **lane** (public): core control plane / adapters / non-bypass modules, no secrets.
- **lane-ci** (private): CI/deploy overlay, private configs, secrets, host-specific data.

## Core principles
- No secrets, tokens, certificates, private IPs, tailnet names, or customer data in git history.
- Router support is adapter-based (`RouterAdapter`); BE900 is not a core default.
- Bypass/DPI/exit-pool/private infra modules are separate private modules.

## Security checks
Run before any push:

```bash
python3 scripts/public_audit.py .
```

The audit blocks secret-shaped strings and private identifiers (private IPs, `*.ts.net`, home paths, tokens/keys, Telegram links, MAC identifiers in sensitive files).
