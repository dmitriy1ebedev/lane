// Package hostload reads host pressure from ordinary OS interfaces without
// forks: load per CPU from a proc root and per-unit CPU from cgroup v2
// cpu.stat. Callers supply the roots, so the core has no site-specific paths.
package hostload

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxCgroups = 512

// LoadPerCPU is the 1-minute load average divided by the CPU count.
func LoadPerCPU(procRoot string, cpus int) (float64, bool) {
	b, err := os.ReadFile(filepath.Join(procRoot, "loadavg"))
	if err != nil || cpus <= 0 {
		return 0, false
	}
	fields := strings.Fields(string(b))
	if len(fields) == 0 {
		return 0, false
	}
	value, err := strconv.ParseFloat(fields[0], 64)
	return value / float64(cpus), err == nil
}

// UnitCPU maps service/scope cgroups (three levels deep, so slices are
// covered) to cumulative usage_usec. A unit's children belong to that unit.
func UnitCPU(cgroupRoot string) map[string]uint64 {
	out := map[string]uint64{}
	root := filepath.Clean(cgroupRoot)
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if strings.Count(strings.TrimPrefix(path, root), string(filepath.Separator)) > 3 {
			return filepath.SkipDir
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".service") && !strings.HasSuffix(name, ".scope") {
			return nil
		}
		if len(out) >= maxCgroups {
			return filepath.SkipAll
		}
		if b, err := os.ReadFile(filepath.Join(path, "cpu.stat")); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				if value, ok := strings.CutPrefix(line, "usage_usec "); ok {
					if n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64); err == nil {
						out[name] = n
					}
				}
			}
		}
		return filepath.SkipDir
	})
	return out
}

// DockerRoot holds container configs; a docker-<id>.scope is shown by name.
// Tests replace it with a temporary directory.
var DockerRoot = "/var/lib/docker/containers"

// Name turns docker-<id>.scope into docker:<container name> when known.
func Name(unit string) string {
	id, ok := strings.CutPrefix(unit, "docker-")
	if !ok || !strings.HasSuffix(id, ".scope") {
		return unit
	}
	id = strings.TrimSuffix(id, ".scope")
	b, err := os.ReadFile(filepath.Join(DockerRoot, id, "config.v2.json"))
	if err != nil {
		return unit
	}
	var container struct{ Name string }
	if json.Unmarshal(b, &container) != nil || container.Name == "" {
		return unit
	}
	return "docker:" + strings.TrimPrefix(container.Name, "/")
}

// Share is one unit's average CPU use between two samples.
type Share struct {
	Unit string  `json:"unit"`
	CPU  float64 `json:"cpu"`
}

// Top returns the n units that burnt the most CPU between two samples.
func Top(prev, cur map[string]uint64, elapsed time.Duration, n int) []Share {
	var all []Share
	for unit, value := range cur {
		if before, ok := prev[unit]; ok && value > before && elapsed > 0 {
			all = append(all, Share{Unit: Name(unit), CPU: float64(value-before) / float64(elapsed.Microseconds())})
		}
	}
	sort.Slice(all, func(i, j int) bool {
		return all[i].CPU > all[j].CPU || (all[i].CPU == all[j].CPU && all[i].Unit < all[j].Unit)
	})
	if len(all) > n {
		all = all[:n]
	}
	return all
}
