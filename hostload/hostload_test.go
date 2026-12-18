package hostload

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func putUsage(t *testing.T, root, rel string, usec uint64) {
	t.Helper()
	dir := filepath.Join(root, rel)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cpu.stat"), []byte("usage_usec "+strconv.FormatUint(usec, 10)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTopNamesTheBurner(t *testing.T) {
	cgroup := t.TempDir()
	putUsage(t, cgroup, "system.slice/core-dns.service", 1000)
	putUsage(t, cgroup, "heavy.slice/core-gate.service", 0)
	putUsage(t, cgroup, "heavy.slice/core-gate.service/child.scope", 99)
	before := UnitCPU(cgroup)
	putUsage(t, cgroup, "system.slice/core-dns.service", 2000)
	putUsage(t, cgroup, "heavy.slice/core-gate.service", 30_000_000)
	top := Top(before, UnitCPU(cgroup), 15*time.Second, 2)
	if len(top) != 2 || top[0].Unit != "core-gate.service" || top[0].CPU < 1.99 || top[0].CPU > 2.01 {
		t.Fatalf("%+v", top)
	}
	if _, ok := before["child.scope"]; ok {
		t.Fatal("descended into a unit")
	}
}

func TestLoadPerCPU(t *testing.T) {
	proc := t.TempDir()
	if err := os.WriteFile(filepath.Join(proc, "loadavg"), []byte("8.40 3.0 2.0 2/300 9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if value, ok := LoadPerCPU(proc, 4); !ok || value != 2.1 {
		t.Fatal(value, ok)
	}
	if _, ok := LoadPerCPU(proc, 0); ok {
		t.Fatal("zero CPUs accepted")
	}
}

func TestDockerScopeByName(t *testing.T) {
	dir := t.TempDir()
	DockerRoot = dir
	t.Cleanup(func() { DockerRoot = "/var/lib/docker/containers" })
	if err := os.MkdirAll(filepath.Join(dir, "sample"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sample", "config.v2.json"), []byte(`{"Name":"/example/service"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if Name("docker-sample.scope") != "docker:example/service" || Name("docker-missing.scope") != "docker-missing.scope" || Name("core-dns.service") != "core-dns.service" {
		t.Fatal(Name("docker-sample.scope"))
	}
}
