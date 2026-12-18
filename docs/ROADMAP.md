# Lane core roadmap

Lane brings device inventory, service health, guest access and operational
diagnostics into one self-hosted toolkit. The public core gives users a way to
inspect their setup and gives module authors reusable interfaces. Drivers are
selected explicitly.

This is a plan, not a release calendar. **Now** is ready for scoped proposals,
**Next** builds on those results, and **Later** needs design feedback first.
Everything here should be demonstrable with synthetic fixtures.

## Now — useful workflows from a clean checkout

| Work | What users get | Acceptance |
| --- | --- | --- |
| [Offline diagnostic report](https://github.com/dmitriy1ebedev/lane/issues/1) | Review a saved snapshot, including device inventory and service health, with one CLI command. | A documented example runs from a clean checkout; invalid input fails and missing observations are identified explicitly. |
| [Incident timeline](https://github.com/dmitriy1ebedev/lane/issues/4) | Read a synthetic incident log and see what changed, when service degraded, and when it recovered. | Output is ordered and reproducible; an unknown recovery time stays unknown; a binary smoke test exercises the example. |
| [Compare snapshots](https://github.com/dmitriy1ebedev/lane/issues/3) | Compare two saved observations to see which devices and service states changed. | Equal snapshots yield no changes; additions, removals and changed states are distinct; incomplete input cannot produce a clean bill of health. |
| [First-run walkthrough](https://github.com/dmitriy1ebedev/lane/issues/2) | Go from building Lane to planning and comparing DNS records using sample files. | Every command is exercised by an existing or added smoke check; no hardware or credentials are required. **Good first contribution.** |

## Next — make modules easier to build and maintain

| Work | What module authors get | Acceptance |
| --- | --- | --- |
| Driver contract checks | A reusable suite for verifying a driver against the public interfaces. | A fake driver passes; fixtures verify explicit selection, unsupported operations and cancellation. |
| Module author path | A small example that registers a module and exercises it through the public entrypoint. | An author can follow the guide from a clean checkout and run the example without access to another repository. |
| Compatibility rules | Published expectations for commands, JSON output and module interfaces. | The guide distinguishes stable and experimental interfaces and shows how to migrate an intentional breaking change. |
| Release evidence | A public release checklist that ties artifacts back to source. | A clean export and documented build produce a smoke-tested binary; published artifacts identify the source revision and carry checksums; both required workflows pass on that revision. |

## Later — proposals welcome

- **Read-only web overview.** Explore a lightweight view for inventory, health
  and incidents using the same snapshot contracts as the CLI. Start with a
  fixture-backed prototype and a proposal describing how missing data appears.
- **Plan and recovery walkthrough.** Demonstrate preview, preflight, journal
  and rollback as one workflow with a fake driver. A proposed walkthrough
  should show failure and recovery as well as a successful run.

## Available today

- **CLI:** status and guest commands, plus offline DNS plan and diff.
- **Observations:** [inventory](INVENTORY.md), [health](HEALTH.md),
  [status snapshots](STATUS.md), host pressure, route and DNS drift, and
  incident summaries.
- **Safe changes and releases:** [transaction primitives](TRANSACTIONS.md),
  a durable journal, phase gates, [release and rollback metadata](RELEASES.md),
  and [release cleanup](RELEASE_GC.md).
- **Extensions:** driver and module registries, explicit capabilities, and a
  [module author guide](MODULE_AUTHOR_GUIDE.md) with a working example.
- **Publication checks:** CI, secret and identifier audit, and a clean export.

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
