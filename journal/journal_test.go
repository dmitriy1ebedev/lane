//go:build linux || darwin

package journal

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDurablePathAndRotation(t *testing.T) {
	p := filepath.Join(t.TempDir(), "journal", "events.jsonl")
	for i := 0; i < 50; i++ {
		if e := Append(p, map[string]any{"event": i}, 80); e != nil {
			t.Fatal(e)
		}
	}
	files, e := filepath.Glob(p + "*")
	if e != nil {
		t.Fatal(e)
	}
	total := int64(0)
	for _, f := range files {
		if strings.HasSuffix(f, ".lock") {
			continue
		}
		b, e := os.ReadFile(f)
		if e != nil {
			t.Fatal(e)
		}
		total += int64(len(b))
		for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if !json.Valid([]byte(line)) {
				t.Fatal(line)
			}
		}
	}
	if total > 160 || len(files) != 3 {
		t.Fatalf("files=%v total=%d", files, total)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), `"event":49`) {
		t.Fatal(string(b))
	}
}
func TestPartialRecordAndConcurrentWriters(t *testing.T) {
	p := filepath.Join(t.TempDir(), "events.jsonl")
	if e := os.WriteFile(p, []byte("{\"old\":true}\n{\"torn\""), 0600); e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if e := Append(p, map[string]int{"i": i}, 1000); e != nil {
				t.Error(e)
			}
		}(i)
	}
	wg.Wait()
	b, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 11 {
		t.Fatal(string(b))
	}
	for _, l := range lines {
		if !json.Valid([]byte(l)) {
			t.Fatal(l)
		}
	}
}
func TestJournalRefusesUnsafeWrites(t *testing.T) {
	p := filepath.Join(t.TempDir(), "events.jsonl")
	if e := Append(p, map[string]string{"long": strings.Repeat("x", 200)}, 80); e == nil {
		t.Fatal("oversized record")
	}
	if e := Append(p, nil, MaxBytes+1); e == nil {
		t.Fatal("oversized budget")
	}
	target := filepath.Join(t.TempDir(), "original")
	if e := os.WriteFile(target, []byte("original"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(target, p); e != nil {
		t.Fatal(e)
	}
	if e := Append(p, map[string]bool{"ok": true}, 80); e == nil {
		t.Fatal("followed symlink")
	}
	b, _ := os.ReadFile(target)
	if string(b) != "original" {
		t.Fatal(string(b))
	}
}
