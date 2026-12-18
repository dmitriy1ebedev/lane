// Package dns holds the neutral DNS record compiler. It never starts a
// resolver, chooses upstreams or applies zone files: callers supply sources and
// a renderer. The core has no default domains and no bypass lists.
package dns

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strings"
)

// Type is the small set of record kinds the neutral compiler understands.
type Type string

const (
	TypeA     Type = "A"
	TypeAAAA  Type = "AAAA"
	TypeCNAME Type = "CNAME"
)

// Record is one caller-owned DNS record. Values contain no secrets.
type Record struct {
	Name  string `json:"name"`
	Type  Type   `json:"type"`
	Value string `json:"value"`
	TTL   int    `json:"ttl"`
}

func normalizeName(s string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".")
}

func validName(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if len(label) < 1 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' {
				continue
			}
			return false
		}
	}
	return true
}

// Normalize returns a comparable copy. It does not mutate the caller's record.
func (r Record) Normalize() Record {
	r.Name = normalizeName(r.Name)
	if r.Type == TypeCNAME {
		r.Value = normalizeName(r.Value)
	} else {
		r.Value = strings.TrimSpace(r.Value)
	}
	return r
}

// Validate rejects malformed names, values, TTLs and unsupported record kinds.
func (r Record) Validate() error {
	if !validName(r.Name) {
		return fmt.Errorf("dns: invalid record name %q", r.Name)
	}
	switch r.Type {
	case TypeA:
		addr, err := netip.ParseAddr(r.Value)
		if err != nil || !addr.Is4() || addr.IsUnspecified() {
			return fmt.Errorf("dns: invalid A value %q", r.Value)
		}
	case TypeAAAA:
		addr, err := netip.ParseAddr(r.Value)
		if err != nil || !addr.Is6() || addr.Is4In6() || addr.IsUnspecified() || addr.Zone() != "" {
			return fmt.Errorf("dns: invalid AAAA value %q", r.Value)
		}
	case TypeCNAME:
		if !validName(r.Value) {
			return fmt.Errorf("dns: invalid CNAME value %q", r.Value)
		}
	default:
		return fmt.Errorf("dns: unsupported record type %q", r.Type)
	}
	if r.TTL < 1 || r.TTL > 86400 {
		return errors.New("dns: ttl out of range")
	}
	return nil
}

// Source supplies records from a caller-owned registry. The core never reads
// files, network locations or provider APIs by itself. A nil record slice means
// unavailable; an empty non-nil slice reports an observed empty source.
type Source interface {
	Records(ctx context.Context) ([]Record, error)
}

// SourceFunc adapts a function to Source.
type SourceFunc func(ctx context.Context) ([]Record, error)

// Records implements Source.
func (f SourceFunc) Records(ctx context.Context) ([]Record, error) { return f(ctx) }

// Plan is a deterministic, read-only view of all supplied records.
type Plan struct {
	Records        []Record `json:"records"`
	Digest         string   `json:"digest"`
	Unavailable    []string `json:"unavailable,omitempty"`
	ActualMutation bool     `json:"actual_mutation"`
}

// Compiler merges explicit sources without applying the result.
type Compiler struct {
	sources []Source
}

// New keeps only non-nil sources. An empty compiler reports unavailable; it
// never invents a default source.
func New(sources ...Source) *Compiler {
	c := &Compiler{}
	for _, s := range sources {
		if s != nil {
			c.sources = append(c.sources, s)
		}
	}
	return c
}

func uniqueSorted(items []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

// Compile validates and sorts all records and returns their SHA-256 digest.
// An empty source set is reported in Unavailable; a source error, invalid
// record or conflict fails the whole plan. No zone file is written.
func (c *Compiler) Compile(ctx context.Context) (Plan, error) {
	if ctx == nil {
		return Plan{}, errors.New("dns: nil context")
	}
	plan := Plan{Records: []Record{}, Unavailable: []string{}, ActualMutation: false}
	if len(c.sources) == 0 {
		plan.Unavailable = append(plan.Unavailable, "sources: none registered")
		return plan, nil
	}
	firstByName := map[string]Record{}
	type recordSet struct {
		name string
		kind Type
	}
	ttls := map[recordSet]int{}
	seen := map[Record]bool{}
	for i, source := range c.sources {
		if err := ctx.Err(); err != nil {
			return Plan{}, err
		}
		records, err := source.Records(ctx)
		if err != nil {
			return Plan{}, fmt.Errorf("dns: source %d: %w", i, err)
		}
		if records == nil {
			plan.Unavailable = append(plan.Unavailable, fmt.Sprintf("source %d: no records", i))
			continue
		}
		for _, record := range records {
			record = record.Normalize()
			if err := record.Validate(); err != nil {
				return Plan{}, fmt.Errorf("dns: source %d: %w", i, err)
			}
			if record.Type == TypeAAAA {
				record.Value = netip.MustParseAddr(record.Value).String()
			}
			if first, ok := firstByName[record.Name]; ok {
				if first.Type != record.Type && (first.Type == TypeCNAME || record.Type == TypeCNAME) {
					return Plan{}, fmt.Errorf("dns: conflicting record types for %q", record.Name)
				}
				if record.Type == TypeCNAME && first.Value != record.Value {
					return Plan{}, fmt.Errorf("dns: conflicting CNAME targets for %q", record.Name)
				}
			} else {
				firstByName[record.Name] = record
			}
			set := recordSet{record.Name, record.Type}
			if ttl, ok := ttls[set]; ok && ttl != record.TTL {
				return Plan{}, fmt.Errorf("dns: conflicting ttl for %q", record.Name)
			}
			ttls[set] = record.TTL
			if seen[record] {
				continue
			}
			seen[record] = true
			plan.Records = append(plan.Records, record)
		}
	}
	sortRecords(plan.Records)
	if err := validateAliases(plan.Records, firstByName); err != nil {
		return Plan{}, err
	}
	data, err := json.Marshal(plan.Records)
	if err != nil {
		return Plan{}, err
	}
	sum := sha256.Sum256(data)
	plan.Digest = hex.EncodeToString(sum[:])
	plan.Unavailable = uniqueSorted(plan.Unavailable)
	if err := ctx.Err(); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

func validateAliases(records []Record, firstByName map[string]Record) error {
	// Each walk marks the aliases it visits with its own starting name.
	// Encountering a mark from an earlier walk means that suffix is acyclic.
	visited := make(map[string]string)
	for _, record := range records {
		if record.Type != TypeCNAME {
			continue
		}
		for alias := record; alias.Type == TypeCNAME; alias = firstByName[alias.Value] {
			if origin, ok := visited[alias.Name]; ok {
				if origin == record.Name {
					return fmt.Errorf("dns: CNAME cycle at %q", alias.Name)
				}
				break
			}
			visited[alias.Name] = record.Name
		}
	}
	return nil
}

func sortRecords(records []Record) {
	sort.Slice(records, func(i, j int) bool {
		a, b := records[i], records[j]
		if a.Name != b.Name {
			return a.Name < b.Name
		}
		if a.Type != b.Type {
			return a.Type < b.Type
		}
		if a.Value != b.Value {
			return a.Value < b.Value
		}
		return a.TTL < b.TTL
	})
}

// Delta describes record changes between two complete compiled plans.
type Delta struct {
	Added   []Record `json:"added"`
	Removed []Record `json:"removed"`
}

// Diff compares complete compiled plans without applying or modifying either.
// A TTL change is represented as removal of the old record and addition of the new.
func Diff(before, after Plan) (Delta, error) {
	if before.Digest == "" || after.Digest == "" || len(before.Unavailable) != 0 || len(after.Unavailable) != 0 {
		return Delta{}, errors.New("dns: diff requires two complete compiled plans")
	}
	return Delta{
		Added:   recordsMissingFrom(after.Records, before.Records),
		Removed: recordsMissingFrom(before.Records, after.Records),
	}, nil
}

func recordsMissingFrom(records, other []Record) []Record {
	seen := make(map[Record]bool, len(other))
	for _, record := range other {
		seen[record] = true
	}
	missing := []Record{}
	for _, record := range records {
		if !seen[record] {
			missing = append(missing, record)
			seen[record] = true
		}
	}
	sortRecords(missing)
	return missing
}
