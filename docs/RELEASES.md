# Release metadata and rollback assessment

`releases/` is a read-only contract layer. It does not install, activate or
delete anything. A caller supplies:

- `Metadata`: a generation ID, version, SHA-256 artifact digest, transaction
  identity and expected SHA-256 rollback snapshot digest.
- `Observed`: the generation and digest an independent verifier saw, and when.
- `transaction.RollbackTicket`: independent evidence that the prior state can
  be restored inside its deadline.
- `releasegc.Report`: a dry-run cleanup report for protected generations.

`Assess` returns `INSTALL` only when the observed generation and digest match
the candidate, the observation timestamp is valid, and the ticket is armed,
independent, bound to the same transaction and snapshot digest, and unexpired.
Missing observation, a missing ticket or a missing clock is reported in
`Unavailable`; a mismatch or an expired ticket is a `HOLD` with reasons. Empty
or invalid metadata is an error. `Ready()` is false for every non-install
result, and `ActualMutation` is always false.

`AssessCleanup` checks that every protected generation path is still marked `keep`
in a dry-run `releasegc.Report`. A failed report or empty protection set is
never treated as ready.

The core has no release paths, service names, signed URLs or site policies.
Concrete installers and overlays decide where artifacts live and how a rollback
is performed; they must supply their own evidence.
