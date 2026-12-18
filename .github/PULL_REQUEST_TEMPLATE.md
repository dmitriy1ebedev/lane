## Summary

<!-- What public-core capability does this change add or fix? -->

## Scope

- [ ] Public core only; no private credentials, inventories, certificates or client profiles.
- [ ] No traffic-circumvention logic or domain bypass lists.
- [ ] A missing optional feature returns an explicit unavailable result and performs no mutation.
- [ ] Fixtures use documentation ranges and example names only.

## Verification

- [ ] `gofmt -w .`, `go vet ./...`, `go test -race -p 1 ./...` pass locally.
- [ ] `public_audit.py` and a clean `public_export.py` pass locally.
- [ ] `git diff --check` passes.
- [ ] CI and public-audit are green on the exact commit SHA.

## Links

<!-- Issues, discussions, prior design notes. Keep them public. -->
