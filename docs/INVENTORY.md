# Inventory contracts

`inventory/` is the driver-neutral device and profile layer of the public Lane
core. It is deliberately small: no host discovery, no vendor defaults, no
addresses and no credentials.

## Rules

- A store starts empty. Callers supply every device and profile.
- `Device` has an identity, an optional neutral class, an optional profile name
  and a source label. Source is `local` or the exact name of the router driver
  that supplied the record.
- `Profile` holds non-secret settings. Keys that normally carry credentials are
  refused. Callers must keep secrets out of profile values.
- `Service.Snapshot` is read-only. It keeps local records and, only when a
  driver is named explicitly, adds devices from that driver's adapter.
- Local records win when a router driver reports the same device ID.
- A missing driver is reported in `unavailable`; it is not an empty success.
- An unknown driver, an adapter read error or an invalid adapter record fails
  the whole snapshot. No partial result is returned.

## Fake adapter tests

Tests register an `example-driver` adapter that implements only the read path
used by inventory. Mutation calls on that adapter return explicit errors; they
are never treated as success. This keeps the test independent from any real
router, firmware or private overlay.

## Resumable device events

An explicitly selected `inventory.EventSource` returns an ordered page after
a stream-specific sequence cursor. `ReadEventPage` rejects oversized, invalid
and out-of-order pages without returning a checkpoint. Persist `Next` only
after processing the entire page, then reuse it with the same stream. A
valid empty page keeps the cursor. The source owns storage, publication,
retention and detection of obsolete cursors; the core opens no subscription.

`NewEventLog` supplies an in-memory publisher and source with explicit bounded
retention. `Publish` assigns a sequence; `Watch` waits for the next page or
context cancellation. The log rejects obsolete and future cursors. After a
restart or retention gap, consumers must resync from a fresh device snapshot
and obtain a checkpoint from the embedding application. This log is intended
for process-local observation; it is not persistent across restarts.

## DHCP reservation plans

A driver can opt in by implementing `inventory.ReservationDriver`. The core
prepares a read-only plan from the current revision, then applies the mutation
only after operator approval. A driver must compare the expected revision
atomically and return verified state; a stale plan cannot overwrite a newer
reservation. Use an invalid (zero) address to remove a reservation.

The apply receipt can prepare an inverse plan. Rollback needs its own approval
and matches the exact revision returned by the original write. A timeout or
ambiguous result requires reading and reconciling driver state; the core does
not retry or report an unverified write as success. Receipts are process-local.

## Driver observations and reservation watch

Pass the explicitly selected adapter to `NewObservationRelay` if it also
implements `EventSource`. The caller schedules `Pull`; the relay validates
each driver page and publishes it atomically to its bounded local log. If a
page exceeds local retention, retry with a smaller limit; a failed pull does
not advance the upstream cursor. The relay does not own the adapter lifetime.

Consumers resume with `Watch` using the previous local `Next`. Driver and
local checkpoints are independent. If the driver reports a retention gap,
resync with a fresh snapshot and create a new relay at a driver checkpoint.
If only the local cursor expires, resync through the embedding application.

Reservation receipts certify verified writes, while watch reports observations
supplied by the adapter. A real adapter controls when a reservation change
becomes observable. The synthetic workflow verifies denial, approved apply,
separately approved rollback and resumed watch without a router connection:
`go test ./inventory -run TestReservationAndDriverObservationWatch`.
