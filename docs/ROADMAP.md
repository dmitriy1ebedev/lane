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

## Remaining public-core work

These are the gaps between the toolkit above and the complete Lane workflows.
Finish these before starting the final native-app phase. Verify each workflow
with synthetic inputs and a clean public export.

1. **Approval device integration.** Both sides of the HTTPS approval protocol
   are verified together with a synthetic prompt, guarded DHCP reservation and
   separately approved rollback across TLS. Connect an enrolled physical device and
   verify the protected workflow through its trusted approval UI.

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

## Final phase — native apps

Start this phase only after all Lane functionality is complete. Native apps
will expose the completed Lane workflows on these platforms:

- **Linux:** include a tested build for the Debian-based set-top box.
- **Windows:** Windows 10 and newer.
- **Android TV:** install and verify on a Xiaomi TV Box as a reference device.
- **Android mobile:** phones and tablets, separately from Android TV.
- **macOS:** native desktop app.
