# Health checks

The public `health` package is a contract, not a network client. It stores
caller-supplied endpoints and runs a caller-supplied probe over them. The core
has no default probe, no default endpoint and no knowledge of a site's URLs.

## Rules

- An endpoint needs a stable ID, a name, an explicit kind and a non-empty
  target. The target is opaque to the core; overlays keep real addresses and
  credentials private.
- `Check` is read-only. It calls the probe once per endpoint in ID order and
  records the returned result. A probe error is kept in `Report.Error`; it does
  not turn into a fake healthy result.
- No probe means `Check` fails closed with an error. No endpoints means the
  result carries `Unavailable` instead of an empty healthy list.
- Probes receive the caller's context, so cancellation reaches the overlay.
  Tests use synthetic endpoints and a fake probe; no real service is contacted.

This package is intended for ordinary self-hosted services such as a router
admin page or a home-automation link. Circumvention, provider detection and
site-specific policies belong in private modules.
