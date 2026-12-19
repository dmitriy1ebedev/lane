# Public compatibility

The supported surface is the documented CLI syntax and JSON fields in the
command guides, plus the exported `module.Provider`, `router.Adapter` and
`core.Handler` extension contracts. Existing documented meanings, exit
codes and method signatures stay compatible across patch releases. JSON
consumers should ignore unknown output fields and distinguish missing
observations from empty lists. Do not rely on formatting or error prose.

The examples, unlisted output fields and internals are experimental. Treat
prototype interfaces as provisional until listed here. This policy covers
the public core; private deployment interfaces have their own lifecycle.

## Intentional breaking changes

First provide an opt-in replacement while retaining the existing contract.
For example, if a future snapshot format changes how unavailable observations
are encoded, ship the old output alongside a separately selectable format,
document conversion and verify both with golden fixtures. Announce the
removal and the first incompatible version in release notes; remove the old
contract only in a new minor release while the project is pre-1.0, or a new
major release after 1.0. Consumers can stay pinned while migrating.
