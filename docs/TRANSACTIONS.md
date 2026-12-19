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

## Walk through success and recovery

From a clean checkout, run both paths against an in-memory fake driver:

```sh
go run ./examples/recovery success
go run ./examples/recovery recover
```

Both show the preview, pass preflight using fixture evidence, arm recovery
before applying and verify the resulting journal. The success path verifies
the new state and disarms the ticket. The recovery path deliberately leaves a
mixed state, reconciles it to `RESTORE_OLD`, and checks that the old state was
restored. The journal and deadline exist only in the simulation. The example
does not demonstrate independent live rollback or durable host recovery.

## Operator approval

Use `transaction.WithApproval` at a protected operation's entry point. Supply
an operator session from the authenticated session store, the prepared plan,
and the explicit action and target. The approval provider sees all of that
context. An absent provider, refusal, cancellation or expiry stops the
operation before execution. The session and plan deadlines are checked again
after approval. The callback remains responsible for durable transaction
execution, idempotency and recovery.

### Authenticated sessions and device signatures

An embedding application supplies an identity backend to
`NewOperatorSessions`. After authentication, `Login` issues an opaque bearer
credential. The bounded session store retains only its digest and forgets
all sessions on restart. Use `Execute` or `ReservationPlan.ApplyAuthenticated`
to resolve the bearer and recheck expiry and revocation after approval.
The application owns credential transport and authentication rate limits.

Enroll an operator's public key with `NewSignedDeviceApproval` and supply
an `ApprovalDevice` transport. The device displays the request and signs
`SigningBytes` only after consent. Each request includes a fresh nonce and
binds the session, operator, action, target and plan. An invalid or replayed
signature cannot approve a different challenge. Enrollment, trusted device
UI and key lifecycle belong to the embedding application.

### HTTPS device transport

`NewHTTPSApprovalDevice` connects the verifier to an explicitly enrolled HTTPS
endpoint. Supply a transport that verifies the device identity; the device must
authenticate the requesting Lane instance before presenting a prompt. It
receives a JSON `DeviceApprovalChallenge` in a POST. Return 204 on refusal, or
200 with the raw signature of `challenge.SigningBytes()` after explicit user
approval. Private keys stay on the device. Redirects fail closed, and the
caller context and plan deadline bound the request. The loopback TLS test
verifies the wire contract; physical-device UI acceptance is separate.

On the device, `NewDeviceApprovalHandler` validates the request and its
deadline before invoking the local prompt/signing adapter.
`NewPromptApprovalDevice` binds the locally held signing key to an explicit
operator decision. It does not sign on refusal, prompt failure or cancellation.
The prompt implementation renders the complete request as inert text and must
require an affirmative action. Mount the handler
on a TLS listener and supply an authenticator for the calling Lane instance.
The full TLS round-trip test covers a signed operation, operator refusal, and
a rejected caller that never reaches the prompt.

### Acceptance on an enrolled device

Use an isolated driver and a documentation-range DHCP reservation. Enroll the
device public key and configure the HTTPS endpoints to authenticate each other.
The prompt must show the operator, action, target and before/after state.

1. Refuse the reservation and verify the driver revision is unchanged.
2. Approve a fresh request and verify the returned receipt and driver state.
3. Sign a rollback in a separate prompt and verify the original state returns.
4. Revoke the operator session while a prompt is pending; even a valid device
   signature must leave the driver unchanged.

Record outcomes and revision transitions without logging bearer credentials,
keys or signatures. The automated TLS fixture runs the reservation and rollback
with a fake driver, including replay and revocation. Record physical-device
acceptance separately.

For a terminal-based device, `NewTerminalApprovalPrompt` renders the complete
request and accepts only an explicit `approve` line. Provide a dedicated trusted
terminal handle per request whose close interrupts I/O, and pair the prompt
with `NewPromptApprovalDevice`. The adapter serializes prompts and escapes
control characters before displaying request text.
