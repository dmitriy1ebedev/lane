# Public release evidence

Use an exact Git revision. Both CI and public audit must pass on that same
revision before treating its bundle as a release candidate.

1. Export an immutable checkout of the revision into a fresh directory
   with `python3 scripts/public_export.py --src . --dst <fresh-directory>`.
2. From the exported directory, build with
   `go build -trimpath -buildvcs=false -o lane ./cmd/lane`. Run
   `./lane version` and the [module walkthrough](MODULE_AUTHOR_GUIDE.md#run-the-example).
3. Download `lane-<revision>` from the exact CI run and verify the archives
   using `sha256sum -c SHA256SUMS`. Choose the archive for your platform:

   | Platform | Archive |
   | --- | --- |
   | Linux x64 | `lane-linux.tar.gz` |
   | Linux ARM64 | `lane-linux-arm64.tar.gz` |
   | Windows x64 | `lane-windows-amd64.tar.gz` |
   | macOS (Intel) | `lane-darwin-amd64.tar.gz` |
   | macOS (Apple silicon) | `lane-darwin-arm64.tar.gz` |

   Each archive contains the shared CLI (`lane.exe` on Windows, `lane`
   elsewhere) and `SOURCE_REVISION`. Verify that the revision matches both
   workflow runs. The checksum verifies archive integrity; the trusted GitHub
   run ties the bundle to source.
4. Preserve the revision, both run links and the verified checksum if
   promoting the candidate. A CI bundle alone does not establish installation
   or operational acceptance.
