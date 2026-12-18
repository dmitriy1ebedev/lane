# Transactions

The public core provides small primitives for guarded changes. A driver or a
private module decides what an operation means; the core only records state and
refuses unsafe transitions.

- `Plan` carries an id, before/after labels, a deadline and a state.
- `IdempotencyIndex` recognizes an exact replay and rejects key conflicts.
- `Event`/`AppendEvent` build an append-only SHA-256 chain; `VerifyJournal`
  detects tampering, gaps and mixed transactions.
- `Preflight` treats missing required evidence as unknown and an empty check
  set as not ready.
- `RollbackTicket` is valid only while armed, independent, digest-bound and
  inside its window; `Disarm` requires verification.
- `Reconcile` keeps old state, verifies only confirmed new state, restores
  mixed state and holds unknown state.

These helpers perform no I/O and apply nothing. They are safe to use in public
tests with example names; real operations, evidence and secrets stay private.
