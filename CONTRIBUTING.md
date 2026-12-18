# Contributing to Lane core

Thanks for helping build a neutral, self-hosted network/home combiner.

## Where to work

- **External contributors:** fork the repository, create a branch and open a
  pull request. You do not need write access.
- **Trusted collaborators:** the owner may add you in repository settings with
  `Write` permission. Push a branch and open a pull request; do not push
  directly to `main`.
- `main` is protected: changes enter by reviewed pull request only.

A git `Co-authored-by` trailer credits people; it does not grant repository
access. Collaborator permissions are managed in repository settings.

## Scope

- Public core only: driver-neutral contracts, registries, read-only snapshots,
  transaction/gate/journal primitives and audited examples.
- No traffic-circumvention logic, private credentials, certificates, client
  profiles, site inventories or real network identifiers.
- A missing optional feature must return an explicit unavailable result and
  perform no mutation. Do not add a success stub or a weaker health check.

## Local checks

Before opening a pull request, run from the repository root:

```sh
gofmt -w .
go vet ./...
go test -race -p 1 ./...
python3 scripts/public_audit.py . --config .mcpshka/opencore.json --max-findings 0
python3 scripts/public_export.py --dst /tmp/lane-public-export
git diff --check
```

The export must contain only `export_files` from `.mcpshka/opencore.json` and
must pass the audit. Do not commit host-specific paths or generated artifacts.

## CI

Both `ci` and `public-audit` run on every push and pull request. This
repository uses SHA-256 Git objects; the workflows pin a checkout version that
supports them and verify `HEAD` against `GITHUB_SHA`. Do not downgrade that
checkout action. Wait for both exact-SHA runs to be green before merging.

## Proposals and roadmap

- Use issues for bugs and focused proposals; use discussions for design.
- The public roadmap lives in `docs/ROADMAP.md`.
- Keep examples synthetic: documentation IP ranges and example names only.

## Pull requests

- Describe the public-core scope and any follow-up work.
- Confirm no private data, no circumvention code and no direct `main` push.
- Link the green CI and audit runs when available.
