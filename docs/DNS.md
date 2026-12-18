# DNS record compiler

The public `dns` package is a deterministic record compiler, not a resolver. It
never starts a server, selects an upstream, writes a zone file or reads a
provider API. Callers supply explicit record sources and a separate renderer.
The core has no default domains, no bypass lists and no address tables.

## Rules

- A `Record` has a name, an explicit `Type` (`A`, `AAAA` or `CNAME`), a value and a TTL.
  Names are normalized (lowercase, trimmed, one trailing dot removed) into a
  copy; the caller's record is never mutated.
- `Validate` accepts documentation or real A IPv4 values, AAAA IPv6 values and CNAME targets, a
  TTL from 1 to 86400, and rejects malformed names, unsupported types and
  unspecified addresses, addresses of the wrong family, IPv4-mapped IPv6
  addresses and IPv6 zone identifiers. IPv6 text is canonicalized in the plan.
- `Compile` reads each source once through the caller's context. It validates
  and sorts by name, type and value, drops exact duplicates and returns a
  SHA-256 digest over the sorted records. A repeated or reordered compile of the
  same records yields the same digest.
- Records of the same name and type must share a TTL. A and AAAA can coexist.
  A CNAME name can have only one target and cannot coexist with address records. Alias cycles within the submitted records are rejected.
  Targets outside those records are allowed. Conflicts, source errors and
  cancellation fail the whole plan.
- An empty compiler reports `sources: none registered`; an empty source is
  listed in `Unavailable`. Neither is reported as an empty healthy result.
- `ActualMutation` is always `false`. Applying records to a resolver is an
  overlay concern; fixtures use documentation names and addresses only.

## Comparing plans

`Diff(before, after)` returns sorted added and removed records. A TTL change
appears in both lists. Both plans must come from successful, complete compiles:
an unavailable source might hide records and must not be interpreted as a
deletion. Comparing plans performs no DNS operations.
