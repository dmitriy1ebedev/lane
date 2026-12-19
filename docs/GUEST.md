# Guest access contracts

`guest/` is the public, driver-neutral model for giving a self-hosted service
access through a gateway. It contains no IP lists, no DPI engine, no bypass
policy. Its optional HTTP proxy handler makes upstream calls only to explicitly configured origins.

## What the core decides

- A guest has a stable name, an explicit enable switch and a positive daily
  limit. The opaque `Machine` field is caller-owned and is never parsed.
- Destinations arrive as a `Zone`: `public`, `private` or `local`. The caller
  classifies them; the core has no address table.
- The zero-value `Policy` allows only `public`. `private` and `local` must be
  explicitly enabled by the caller.
- `Authorize` fails closed on an unknown guest, a disabled guest, a denied
  zone, a store error, an invalid request or a cancelled context. A daily
  quota overrun is a denial, not a weaker success.
- `Account` records bytes into a caller-supplied day bucket. It does not infer
  that a network attempt happened; overlays decide when to call it.

## What the core does not do

- No LAN, tailnet, loopback or private-address table.
- No circumvention, DPI bypass, domain policy or fake-TLS logic.
- No firewall, proxy, tunnel, DHCP or router mutation.
- No clock or timezone: `Day` is an opaque bucket key supplied by the caller.

`Memory` and `UsageMemory` are empty process-local stores for tests and small
overlays. Real overlays provide durable stores and a destination classifier.

## CLI

`lane-core guest snapshot` and `lane-core guest authorize <name> <zone>
<bytes> <day>` expose the contracts. An overlay must first attach a service with
`core.SetGuestService`; without it the commands return code 2 and an explicit
unavailable item. An authorization denial is a normal `decision` with exit code
0; only invalid input or a source error is an error. Neither command mutates
network state.

## Proxy admission and PAC

`ProxyPAC` points clients to one explicit proxy address without a direct
route fallback. PAC config is optional client configuration, not enforcement.
The embedding proxy supplies the authenticated guest, day bucket, resolved
address, policy classifier and byte-limited connector to `ForwardTransfer`.
The same normalized address goes to both the classifier and the connector.
The connector must not re-resolve or follow redirects.

`AdmitTransfer` atomically charges the requested byte budget before dispatch.
An unavailable atomic store or denied request stops dispatch; a failed transfer
keeps its charge. Use a connector that enforces the admitted budget. Legacy
`Authorize` remains read-only and is not sufficient for concurrent admission.

## Authenticated HTTP proxy

`Service.NewHTTPProxy` returns a handler for an embedding server. Supply the
authenticated guest and accounting day from trusted server state, an explicit
origin-to-address mapping, a destination classifier and a bounded response-body
budget. Configure clients with `ProxyPAC` or their explicit HTTP proxy setting.
The handler supports HTTP GET with no body. It rejects tunnels, redirects and
unmapped origins and does not forward client headers or upstream headers.
The embedding server owns the listener, authentication and TLS configuration.
