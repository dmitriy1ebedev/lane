# Lane core roadmap

Lane brings device inventory, service health, guest access and operational
diagnostics into one self-hosted toolkit. The public core gives users a way to
inspect their setup and gives module authors reusable interfaces. Drivers are
selected explicitly.

The workflows under Available today are implemented and demonstrable with synthetic fixtures.

## Available today

- [Read-only HTTP API and web shell](STATUS.md#read-only-http-api-and-web-shell) for saved observations.
- [Read-only HTML overview](STATUS.md#read-only-html-overview).
- [Plan and recovery walkthrough](TRANSACTIONS.md#walk-through-success-and-recovery).
- [Offline diagnostics from saved snapshots](STATUS.md#offline-diagnostics).
- [Compare two saved snapshots](STATUS.md#compare-saved-snapshots) ([#3](https://github.com/dmitriy1ebedev/lane/issues/3)).

- **CLI:** status and guest commands, plus [offline DNS plan and diff](DNS.md#first-run-plan-and-compare-dns-records) and [incident timelines](../README.md#offline-incident-timeline).
- **Observations:** [inventory](INVENTORY.md), [health](HEALTH.md),
  [status snapshots](STATUS.md), host pressure, route and DNS drift, and
  incident summaries.
- **Safe changes and releases:** [transaction primitives](TRANSACTIONS.md),
  a durable journal, phase gates, [release and rollback metadata](RELEASES.md),
  and [release cleanup](RELEASE_GC.md).
- [Read-only driver contract checks](MODULE_AUTHOR_GUIDE.md#check-a-read-only-driver).
- **Extensions:** driver and module registries, explicit capabilities, and a
  [module author guide](MODULE_AUTHOR_GUIDE.md) with a working example.
- [Runnable module example](MODULE_AUTHOR_GUIDE.md#run-the-example).
- [Authenticated operator sessions and signed device approvals](TRANSACTIONS.md#authenticated-sessions-and-device-signatures) for protected reservation plans.
- [Revision-guarded DHCP reservation and rollback plans](INVENTORY.md#dhcp-reservation-plans) for opt-in drivers.
- [Driver observation relay and resumable watch](INVENTORY.md#driver-observations-and-reservation-watch), verified together with the reservation and rollback workflow.
- [Compatibility policy](COMPATIBILITY.md).
- [Authenticated HTTP guest proxy, atomic quota charging and PAC configuration](GUEST.md#authenticated-http-proxy), verified with a loopback client and upstream.
- [Isolated release install and rollback](RELEASES.md#isolated-install-and-rollback).
- [Service links and Home Assistant health fixture](STATUS.md#service-links-and-home-assistant-fixture).
- [Release evidence and downloadable CI bundles](RELEASE_EVIDENCE.md).

- [HTTPS approval with a local terminal prompt](TRANSACTIONS.md#https-device-transport), exercised with a test driver through reservation and separate rollback.

## Contribute

Start with the [open issues](https://github.com/dmitriy1ebedev/lane/issues)
and the [contribution guide](../CONTRIBUTING.md). If an item has no issue,
open one with the intended user outcome, the smallest useful change and
a concrete way to verify it. Use a short design proposal for changes that
span multiple packages or affect public compatibility. Discuss the scope
before implementing those changes.

A pull request should link its issue, show how to reproduce the result with
synthetic inputs, and pass CI and public audit. Update this roadmap when an
outcome ships or its priority changes.

## Planned — mesh between Lane nodes

Connect enrolled Lane instances across sites so operators can see node health
and selectively share named services. Keep the public core provider-neutral:
operators choose and configure an existing transport explicitly. No default
provider, internet gateway, default route or automatic LAN export.

### What informs the design

- [Tailscale status](https://github.com/tailscale/tailscale/blob/main/cmd/tailscale/cli/status.go):
  show whether a connection is direct, relayed or unknown, independently of
  whether a node is online.
- [Headscale registration and policy](https://headscale.net/development/ref/policy/):
  make self-hosted coordination an option; test supported policy capabilities
  instead of assuming parity with another controller.
- [NetBird groups and policies](https://docs.netbird.io/manage/access-control/manage-network-access):
  let operators describe who can reach which named service and port, and
  preview the result before applying it.

### Delivery order

1. **Read-only node inventory and diagnostics.** Define a transport adapter and
   a fake implementation. Compose mesh status into the existing overview and
   saved diagnostics: node identity, freshness, path, and last error. Verify
   direct, relayed, offline and unknown observations with a three-node fixture.
2. **Enrollment and explicit service access.** Add expiring enrollment and
   revocation, scoped node groups and deny-by-default service rules. Reuse
   Lane approvals and plan/diff for policy changes. Verify allowed access,
   denied cross-group access, revocation and rollback without logging secrets.
3. **Provider interoperability and recovery.** Pick one reference adapter after
   a capability review, then verify a second adapter against the same contract.
   Test controller and relay outages, stale observations and recovery; document
   what happens to existing sessions and new requests when policy cannot be
   refreshed. No change may widen permissions on failure.
4. **Native views and final acceptance.** Surface node state and policy preview
   in the native apps as the mesh capabilities land. Keep physical acceptance
   in the final phase: validate enrollment, direct/relay reporting, service
   isolation and recovery on separate enrolled test nodes.

## Native apps

Implement the native apps and run automated build and workflow checks before
the final manual acceptance phase. Release CI packages the shared CLI for
Linux ARM64, Windows x64 and macOS (Intel and Apple silicon), with source
revision and archive checksums. Native apps will expose Lane workflows on
these platforms:

- **Linux:** include a build for the Debian-based set-top box.
- **Windows:** Windows 10 and newer.
- **Android TV:** use Xiaomi TV Box as the reference device.
- **Android mobile:** phones and tablets, separately from Android TV.
- **macOS:** native desktop app.

## Final phase — manual acceptance

Run all manual acceptance after implementation and automated verification.

- Verify the trusted approval interface on an enrolled physical device using
  [the isolated reservation and rollback procedure](TRANSACTIONS.md#acceptance-on-an-enrolled-device).
- Install and exercise the native apps on the reference Debian set-top box,
  Windows 10+, Xiaomi TV Box, Android phone or tablet, and macOS.
