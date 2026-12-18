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
- An empty compiler reports `sources: none registered`; a source returning a nil slice is
  listed in `Unavailable`. A non-nil empty slice records an observed empty set.
- `ActualMutation` is always `false`. Applying records to a resolver is an
  overlay concern; fixtures use documentation names and addresses only.

## Comparing plans

`Diff(before, after)` returns sorted added and removed records. A TTL change
appears in both lists. Both plans must come from successful, complete compiles:
an unavailable source might hide records and must not be interpreted as a
deletion. Comparing plans performs no DNS operations.

## First run: plan and compare DNS records

From a clean checkout, build the public binary and create two synthetic inputs:

<!-- dns-walkthrough -->
```sh
go build -o lane ./cmd/lane
cat > before.json <<'EOF'
[
  {"name":"service.example.test","type":"A","value":"192.0.2.10","ttl":60},
  {"name":"service.example.test","type":"AAAA","value":"2001:db8::10","ttl":60}
]
EOF
cat > after.json <<'EOF'
[
  {"name":"service.example.test","type":"A","value":"192.0.2.20","ttl":60},
  {"name":"service.example.test","type":"AAAA","value":"2001:db8::10","ttl":60}
]
EOF
./lane dns plan before.json
./lane dns diff before.json before.json
./lane dns diff before.json after.json
```
<!-- /dns-walkthrough -->

Read the JSON output:

| Command | Expected result |
| --- | --- |
| `plan before.json` | `plan.records` contains both records and `plan.digest` identifies the compiled set. |
| `diff before.json before.json` | `delta.added` and `delta.removed` are both empty arrays. |
| `diff before.json after.json` | `delta.removed` contains `192.0.2.10`; `delta.added` contains `192.0.2.20`. The unchanged AAAA record appears in neither list. |

All three commands exit with status 0. A non-empty diff is a valid result, so
check the arrays to detect changes. No resolver or hardware is needed.

`plan` accepts multiple files and merges them, checking for conflicts across
files. For `diff`, each file represents one complete view. An explicit `[]`
means there are no records: it can represent deleting all records when used as
the after file. Missing, invalid or oversized files stop the command before
a result is returned. Each input must be a regular file of at most 1 MiB;
unknown fields, `null` and extra JSON values are rejected.

Results and errors are JSON on stdout. Exit status is 0 for a valid result,
1 for an input or processing error, and 2 for incorrect command usage. Neither
command writes configuration or contacts a resolver.
