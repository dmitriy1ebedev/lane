package releasegc

import (
	"os"
	"path/filepath"
	"testing"
)

func newTree(t *testing.T) (string, Config) {
	t.Helper()
	root := t.TempDir()
	for _, dir := range []string{"releases", "etc/systemd", "proc"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := Config{
		Root:       root,
		Releases:   []string{"releases"},
		Links:      []Link{{Path: "current"}, {Path: "previous", Optional: true}},
		References: []string{"etc/systemd"},
		Proc:       "proc",
	}
	return root, cfg
}

func generation(t *testing.T, root, name string) string {
	t.Helper()
	path := filepath.Join(root, "releases", name)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "binary"), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func actionByBase(report Report) map[string]Entry {
	out := map[string]Entry{}
	for _, entry := range report.Entries {
		out[filepath.Base(entry.Path)] = entry
	}
	return out
}

func TestPlanKeepsProtectedAndReferenced(t *testing.T) {
	root, cfg := newTree(t)
	generation(t, root, "r1")
	generation(t, root, "r2")
	generation(t, root, "r3")
	if err := os.Symlink(filepath.Join(root, "releases", "r1"), filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(root, "etc", "systemd", "app.service")
	if err := os.WriteFile(unit, []byte("ExecStart="+filepath.Join(root, "releases", "r2", "binary")), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := Run(cfg, false)
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK || !report.DryRun {
		t.Fatal(report)
	}
	actions := actionByBase(report)
	if actions["r1"].Action != "keep" || actions["r1"].Reason != "current/previous" {
		t.Fatalf("protected generation: %+v", actions["r1"])
	}
	if actions["r2"].Action != "keep" || actions["r2"].Reason != "systemd/process reference" {
		t.Fatalf("referenced generation: %+v", actions["r2"])
	}
	if actions["r3"].Action != "delete" || report.ReclaimableBytes == 0 {
		t.Fatalf("unused generation: %+v %+v", actions["r3"], report)
	}
}

func TestApplyDeletesOnlyUnreferenced(t *testing.T) {
	root, cfg := newTree(t)
	generation(t, root, "r1")
	generation(t, root, "r2")
	generation(t, root, "r3")
	if err := os.Symlink(filepath.Join(root, "releases", "r1"), filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "etc", "systemd", "app.service"), []byte("release r2"), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := Run(cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK || report.DryRun || report.DeletedBytes == 0 {
		t.Fatal(report)
	}
	if _, err = os.Stat(filepath.Join(root, "releases", "r3")); !os.IsNotExist(err) {
		t.Fatalf("unused generation still present: %v", err)
	}
	for _, name := range []string{"r1", "r2"} {
		if _, err = os.Stat(filepath.Join(root, "releases", name)); err != nil {
			t.Fatalf("protected generation removed: %s: %v", name, err)
		}
	}
}

func TestDanglingReferenceTolerated(t *testing.T) {
	root, cfg := newTree(t)
	generation(t, root, "r1")
	if err := os.Symlink(filepath.Join(root, "releases", "r1"), filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/missing/target", filepath.Join(root, "etc", "systemd", "old.service")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(cfg, false); err != nil {
		t.Fatalf("dangling link broke scan: %v", err)
	}
}

func TestPointerMustStayInsideReleaseStore(t *testing.T) {
	root, cfg := newTree(t)
	generation(t, root, "r1")
	outside := filepath.Join(root, "runtime")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(cfg, false); err == nil {
		t.Fatal("pointer outside managed releases accepted")
	}
}

func TestStageDirForExecutable(t *testing.T) {
	repo := t.TempDir()
	bin := filepath.Join(repo, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(bin, "app")
	want := filepath.Join(repo, "runtime", "release-staging")
	if got := StageDirForExecutable(exe, "release-manifest.json", "runtime/release-staging"); got != want {
		t.Fatalf("staging = %q, want %q", got, want)
	}
	if err := os.WriteFile(filepath.Join(bin, "release-manifest.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := StageDirForExecutable(exe, "release-manifest.json", "runtime/release-staging"); got != "" {
		t.Fatalf("installed package has staging: %q", got)
	}
}
