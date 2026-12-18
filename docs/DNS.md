# DNS record compiler

The public `dns` package is a deterministic record compiler, not a resolver. It
never starts a server, selects an upstream, writes a zone file or reads a
provider API. Callers supply explicit record sources and a separate renderer.
The core has no default domains, no bypass lists and no address tables.

## Rules

- A `Record` has a name, an explicit `Type` (`A` or `CNAME`), a value and a TTL.
  Names are normalized (lowercase, trimmed, one trailing dot removed) into a
  copy; the caller's record is never mutated.
- `Validate` accepts documentation or real A IPv4 values and CNAME targets, a
  TTL from 1 to 86400, and rejects malformed names, unsupported types and
  unspecified or non-IPv4 A values.
- `Compile` reads each source once through the caller's context. It validates
  and sorts by name, type and value, drops exact duplicates and returns a
  SHA-256 digest over the sorted records. A repeated or reordered compile of the
  same records yields the same digest.
- A conflicting type, a conflicting TTL for the same record, a source error or a
  cancelled context fails the whole plan; there is no partial or weakened view.
- An empty compiler reports `sources: none registered`; an empty source is
  listed in `Unavailable`. Neither is reported as an empty healthy result.
- `ActualMutation` is always `false`. Applying records to a resolver is an
  overlay concern; fixtures use documentation names and addresses only.
