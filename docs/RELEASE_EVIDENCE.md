# Public release evidence

Use an exact Git revision. Both CI and public audit must pass on that same
revision before treating its bundle as a release candidate.

1. Export an immutable checkout of the revision into a fresh directory
   with `python3 scripts/public_export.py --src . --dst <fresh-directory>`.
2. From the exported directory, build with
   `go build -trimpath -buildvcs=false -o lane ./cmd/lane`. Run
   `./lane version` and the [module walkthrough](MODULE_AUTHOR_GUIDE.md#run-the-example).
3. CI publishes a Linux bundle after the build and smoke checks. Download
   `lane-<revision>` from the exact CI run, verify the outer
   `SHA256SUMS` using `sha256sum -c SHA256SUMS`, then unpack
   `lane-linux.tar.gz`. Check that its `SOURCE_REVISION` equals the
   revision shown in both workflow runs. The checksum verifies integrity;
   the trusted GitHub run ties the bundle to source.
4. Preserve the revision, both run links and the verified checksum if
   promoting the candidate. A CI bundle alone does not establish installation
   or operational acceptance.
