// Package releasegc removes unused release generations from caller-supplied
// stores. It never touches runtime data and fails closed when an install
// pointer or reference cannot be read. All paths are rooted at Config.Root,
// so the same logic works for a real host and for an isolated test tree.
package releasegc

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const maxReferenceBytes = 1 << 20

type Link struct {
	Path     string `json:"path"`
	Optional bool   `json:"optional"`
}

type Config struct {
	Root       string   `json:"root"`
	Releases   []string `json:"releases"`
	Links      []Link   `json:"links"`
	References []string `json:"references"`
	Proc       string   `json:"proc,omitempty"`
}

type Entry struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	Action string `json:"action"`
	Reason string `json:"reason,omitempty"`
}

type Report struct {
	OK               bool    `json:"ok"`
	DryRun           bool    `json:"dry_run"`
	Entries          []Entry `json:"entries"`
	ReclaimableBytes int64   `json:"reclaimable_bytes"`
	DeletedBytes     int64   `json:"deleted_bytes"`
}

func at(root, path string) string {
	return filepath.Join(root, path)
}

func inRoot(root, path string) (string, error) {
	abs, err := filepath.Abs(at(root, path))
	if err != nil {
		return "", err
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(rootAbs, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path outside root: %s", path)
	}
	return abs, nil
}

func (c Config) validate() error {
	if c.Root == "" || len(c.Releases) == 0 {
		return errors.New("root and release stores are required")
	}
	if _, err := os.Stat(c.Root); err != nil {
		return err
	}
	for _, rel := range c.Releases {
		path, err := inRoot(c.Root, rel)
		if err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("release store is not a directory: %s", rel)
		}
	}
	return nil
}

func safeStore(path string) error {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if resolved != path {
		return fmt.Errorf("symlink in managed directory: %s", path)
	}
	return nil
}

func (c Config) isReleaseDir(path string) bool {
	for _, rel := range c.Releases {
		store, err := inRoot(c.Root, rel)
		if err == nil && filepath.Dir(path) == store {
			return true
		}
	}
	return false
}

func (c Config) protected() (map[string]bool, error) {
	keep := map[string]bool{}
	for _, link := range c.Links {
		path, err := inRoot(c.Root, link.Path)
		if err != nil {
			return nil, err
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) && link.Optional {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return nil, fmt.Errorf("install pointer is not a symlink: %s", link.Path)
		}
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		if !c.isReleaseDir(target) {
			return nil, fmt.Errorf("install pointer leaves managed releases: %s", link.Path)
		}
		info, err = os.Stat(target)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("install pointer target is not a directory: %s", link.Path)
		}
		keep[filepath.Base(target)] = true
	}
	return keep, nil
}

func references(root string, dirs []string) ([]string, error) {
	var refs []string
	seen := map[string]bool{}
	var walk func(string) error
	walk = func(p string) error {
		real, err := filepath.EvalSymlinks(p)
		if os.IsNotExist(err) {
			// A dangling unit link still names the thing it would activate.
			if target, linkErr := os.Readlink(p); linkErr == nil {
				refs = append(refs, target)
				return nil
			}
		}
		if err != nil {
			return err
		}
		if seen[real] {
			return nil
		}
		seen[real] = true
		info, err := os.Stat(real)
		if err != nil {
			return err
		}
		refs = append(refs, real)
		if info.IsDir() {
			children, err := os.ReadDir(real)
			if err != nil {
				return err
			}
			for _, child := range children {
				if err := walk(filepath.Join(real, child.Name())); err != nil {
					return err
				}
			}
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if info.Size() > maxReferenceBytes {
			return fmt.Errorf("reference file too large: %s", real)
		}
		data, err := os.ReadFile(real)
		if err != nil {
			return err
		}
		refs = append(refs, string(data))
		return nil
	}

	for _, rel := range dirs {
		p := at(root, rel)
		if _, err := os.Lstat(p); os.IsNotExist(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		if err := walk(p); err != nil {
			return nil, err
		}
	}
	return refs, nil
}

func (c Config) allReferences() ([]string, error) {
	root := c.Root
	refs, err := references(root, c.References)
	if err != nil {
		return nil, err
	}
	if c.Proc == "" {
		return refs, nil
	}
	procDir, err := inRoot(root, c.Proc)
	if err != nil {
		return nil, err
	}
	procs, err := os.ReadDir(procDir)
	if err != nil {
		return nil, err
	}
	for _, proc := range procs {
		if _, err := strconv.Atoi(proc.Name()); err != nil {
			continue
		}
		dir := filepath.Join(procDir, proc.Name())
		for _, field := range []string{"exe", "cwd"} {
			value, err := os.Readlink(filepath.Join(dir, field))
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			refs = append(refs, value)
		}
		data, err := os.ReadFile(filepath.Join(dir, "cmdline"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		refs = append(refs, string(data))
	}
	return refs, nil
}

func referenced(root, path string, refs []string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return true
	}
	logical := "/" + filepath.ToSlash(rel)
	base := filepath.Base(path)
	for _, ref := range refs {
		if strings.Contains(ref, path) || strings.Contains(ref, logical) || strings.Contains(ref, base) {
			return true
		}
	}
	return false
}

func bytesIn(path string) (int64, error) {
	var size int64
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		size += info.Size()
		return nil
	})
	return size, err
}

// Run builds a deletion plan. With apply it revalidates each candidate before
// deleting it, so a generation promoted between planning and apply survives.
func Run(c Config, apply bool) (Report, error) {
	report := Report{DryRun: !apply, Entries: []Entry{}}
	if err := c.validate(); err != nil {
		return report, err
	}
	root, err := filepath.Abs(c.Root)
	if err != nil {
		return report, err
	}
	keep, err := c.protected()
	if err != nil {
		return report, err
	}
	refs, err := c.allReferences()
	if err != nil {
		return report, err
	}
	identities := map[string]os.FileInfo{}
	for _, rel := range c.Releases {
		store, err := inRoot(c.Root, rel)
		if err != nil {
			return report, err
		}
		if err = safeStore(store); err != nil {
			return report, err
		}
		children, err := os.ReadDir(store)
		if err != nil {
			return report, err
		}
		for _, child := range children {
			path := filepath.Join(store, child.Name())
			entry := Entry{Path: path, Action: "keep"}
			switch {
			case keep[child.Name()]:
				entry.Reason = "current/previous"
			case !child.IsDir() || child.Type()&os.ModeSymlink != 0:
				entry.Reason = "not a regular directory"
			case referenced(root, path, refs):
				entry.Reason = "systemd/process reference"
			default:
				entry.Action = "delete"
				info, err := os.Lstat(path)
				if err != nil {
					return report, err
				}
				identities[path] = info
			}
			size, err := bytesIn(path)
			if err != nil {
				return report, err
			}
			entry.Bytes = size
			report.Entries = append(report.Entries, entry)
			if entry.Action == "delete" {
				report.ReclaimableBytes += size
			}
		}
	}

	if apply {
		for i := range report.Entries {
			entry := &report.Entries[i]
			if entry.Action != "delete" {
				continue
			}
			freshKeep, err := c.protected()
			if err != nil {
				return report, err
			}
			freshRefs, err := c.allReferences()
			if err != nil {
				return report, err
			}
			if freshKeep[filepath.Base(entry.Path)] || referenced(root, entry.Path, freshRefs) {
				return report, errors.New("release became protected; rerun dry-run")
			}
			store, err := inRoot(c.Root, c.Releases[0])
			if err != nil {
				return report, err
			}
			for _, rel := range c.Releases {
				candidate, err := inRoot(c.Root, rel)
				if err != nil {
					return report, err
				}
				if filepath.Dir(entry.Path) == candidate {
					store = candidate
					break
				}
			}
			if err = safeStore(store); err != nil {
				return report, err
			}
			after, err := os.Lstat(entry.Path)
			if err != nil {
				return report, err
			}
			before := identities[entry.Path]
			if !after.IsDir() || after.Mode()&os.ModeSymlink != 0 || !os.SameFile(before, after) {
				return report, errors.New("release changed during gc")
			}
			if err = os.RemoveAll(entry.Path); err != nil {
				return report, err
			}
			entry.Action = "deleted"
			report.DeletedBytes += entry.Bytes
		}
	}
	report.OK = true
	return report, nil
}

// StageDirForExecutable returns the source checkout's staging directory for a
// running binary. An installed package carries manifestName beside the binary
// and has no checkout staging. Both names are supplied by the caller.
func StageDirForExecutable(exe, manifestName, stageName string) string {
	dir := filepath.Dir(exe)
	if _, err := os.Stat(filepath.Join(dir, manifestName)); err == nil {
		return ""
	}
	return filepath.Join(filepath.Dir(dir), stageName)
}
