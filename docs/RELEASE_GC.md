# Release generation GC

`releasegc` plans and applies removal of unused release generations. It is
driver-neutral and host-neutral: the caller supplies a sandbox `Root`, the
managed release stores, the install pointers to protect, the directories whose
contents may reference a generation, and an optional process directory.

The dry-run plan keeps a generation if an install pointer resolves to it, if a
reference file names it, or if it is not a regular directory. Apply rechecks
pointers, references and file identity immediately before deletion. A
generation promoted between plan and apply is left alone and the caller is
asked to rerun the dry-run.

Nothing under the release stores other than generation directories is deleted,
and runtime data is never a candidate. `StageDirForExecutable` is a separate
read-only helper that finds a source checkout's staging directory; an installed
package beside its manifest has none.
