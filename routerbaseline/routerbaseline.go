// Package routerbaseline holds driver-neutral evidence primitives. It does
// not know any router model, vendor or site-specific device. Callers supply
// facts and management paths; the package only validates and compares them.
package routerbaseline

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"sort"
	"strings"
	"time"
)

type Confidence string

const (
	Unknown      Confidence = "UNKNOWN"
	UserReported Confidence = "USER_REPORTED"
	Observed     Confidence = "OBSERVED"
	Verified     Confidence = "VERIFIED"
)

type Fact struct {
	Key        string     `json:"key"`
	Value      string     `json:"value,omitempty"`
	Confidence Confidence `json:"confidence"`
	Evidence   string     `json:"evidence,omitempty"`
}

type Baseline struct {
	Router   string   `json:"router"`
	Firmware Fact     `json:"firmware"`
	DHCP     []Fact   `json:"dhcp"`
	Features []Fact   `json:"features"`
	Client   []Fact   `json:"client"`
	Recovery []Fact   `json:"recovery"`
	Required []string `json:"required,omitempty"`
	Blockers []string `json:"blockers"`
}

// DefaultRequired are the generic facts a neutral core needs before it may
// consider a mutation. Overlays can add their own keys through Required.
var DefaultRequired = []string{"independent_management", "dhcp_pool", "router_readback"}

func New(router string) Baseline {
	return Baseline{
		Router:   router,
		Firmware: Fact{Key: "firmware", Confidence: Unknown},
		DHCP:     []Fact{},
		Features: []Fact{},
		Client:   []Fact{},
		Recovery: []Fact{},
		Blockers: []string{"independent_management_unverified", "router_readback_unverified"},
	}
}

func ValidateFact(f Fact) error {
	if strings.TrimSpace(f.Key) == "" {
		return errors.New("empty fact key")
	}
	switch f.Confidence {
	case Unknown:
		if f.Value != "" {
			return errors.New("unknown fact cannot assert value")
		}
	case UserReported:
		if f.Value == "" {
			return errors.New("reported fact missing value")
		}
	case Observed, Verified:
		if f.Value == "" || f.Evidence == "" {
			return errors.New("observed fact requires evidence")
		}
	default:
		return errors.New("invalid confidence")
	}
	return nil
}

func (b Baseline) facts() []Fact {
	all := []Fact{b.Firmware}
	all = append(all, b.DHCP...)
	all = append(all, b.Features...)
	all = append(all, b.Client...)
	all = append(all, b.Recovery...)
	return all
}

func (b Baseline) Validate() error {
	if _, err := netip.ParseAddr(b.Router); err != nil {
		return err
	}
	for _, f := range b.facts() {
		if err := ValidateFact(f); err != nil {
			return err
		}
	}
	return nil
}

// ReadyForMutation is fail-closed: unknown facts, open blockers or a missing
// verified recovery path keep the baseline unusable for changes.
func (b Baseline) ReadyForMutation() bool {
	if b.Validate() != nil || len(b.Blockers) > 0 || b.Firmware.Confidence != Verified {
		return false
	}
	required := b.Required
	if len(required) == 0 {
		required = DefaultRequired
	}
	facts := b.facts()
	for _, key := range required {
		found := false
		for _, f := range facts {
			if f.Key == key && f.Confidence == Verified {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func Diff(a, b Baseline) []string {
	toMap := func(x Baseline) map[string]Fact {
		m := map[string]Fact{"firmware": x.Firmware}
		for _, group := range [][]Fact{x.DHCP, x.Features, x.Client, x.Recovery} {
			for _, f := range group {
				m[f.Key] = f
			}
		}
		return m
	}
	x, y := toMap(a), toMap(b)
	keys := map[string]bool{}
	for k := range x {
		keys[k] = true
	}
	for k := range y {
		keys[k] = true
	}
	out := []string{}
	for k := range keys {
		if x[k] != y[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

type Capability struct {
	Name       string     `json:"name"`
	Supported  bool       `json:"supported"`
	Confidence Confidence `json:"confidence"`
	Evidence   string     `json:"evidence,omitempty"`
	ReadOnly   bool       `json:"read_only"`
}

type Matrix struct {
	Firmware string       `json:"firmware"`
	Features []Capability `json:"features"`
	Unknown  []string     `json:"unknown"`
}

func BuildMatrix(firmware string, items []Capability) (Matrix, error) {
	seen := map[string]bool{}
	m := Matrix{Firmware: firmware, Features: []Capability{}, Unknown: []string{}}
	for _, c := range items {
		c.Name = strings.TrimSpace(c.Name)
		if c.Name == "" || seen[c.Name] {
			return Matrix{}, errors.New("empty or duplicate capability")
		}
		seen[c.Name] = true
		if c.Confidence == Unknown {
			if c.Supported {
				return Matrix{}, errors.New("unknown capability asserted supported")
			}
			m.Unknown = append(m.Unknown, c.Name)
		} else if c.Confidence == Verified && c.Evidence == "" {
			return Matrix{}, errors.New("verified capability lacks readback")
		}
		m.Features = append(m.Features, c)
	}
	sort.Slice(m.Features, func(i, j int) bool { return m.Features[i].Name < m.Features[j].Name })
	sort.Strings(m.Unknown)
	return m, nil
}

func (m Matrix) CanUse(name string) bool {
	for _, c := range m.Features {
		if c.Name == name {
			return c.Supported && c.Confidence == Verified && !c.ReadOnly
		}
	}
	return false
}

type ManagementPath struct {
	Name            string    `json:"name"`
	TransportOnline bool      `json:"transport_online"`
	Authenticated   bool      `json:"authenticated"`
	Independent     bool      `json:"independent"`
	LastVerified    time.Time `json:"last_verified"`
	Evidence        string    `json:"evidence"`
}

type ManagementAssessment struct {
	Safe     bool     `json:"safe"`
	Verified []string `json:"verified"`
	Blockers []string `json:"blockers"`
}

func AssessManagement(paths []ManagementPath, now time.Time, maxAge time.Duration) ManagementAssessment {
	a := ManagementAssessment{Verified: []string{}, Blockers: []string{}}
	for _, p := range paths {
		if p.TransportOnline && p.Authenticated && p.Independent && p.Evidence != "" &&
			!p.LastVerified.IsZero() && !p.LastVerified.After(now) && now.Sub(p.LastVerified) <= maxAge {
			a.Verified = append(a.Verified, p.Name)
		}
	}
	sort.Strings(a.Verified)
	if len(a.Verified) == 0 {
		a.Blockers = append(a.Blockers, "no_independent_authenticated_recovery")
	}
	a.Safe = len(a.Blockers) == 0
	return a
}

type Snapshot struct {
	Schema     int       `json:"schema"`
	CapturedAt time.Time `json:"captured_at"`
	Baseline   Baseline  `json:"baseline"`
	Digest     string    `json:"digest"`
}

func Seal(b Baseline, at time.Time) (Snapshot, error) {
	if at.IsZero() {
		return Snapshot{}, errors.New("missing capture time")
	}
	if err := b.Validate(); err != nil {
		return Snapshot{}, err
	}
	raw, err := json.Marshal(b)
	if err != nil {
		return Snapshot{}, err
	}
	sum := sha256.Sum256(raw)
	return Snapshot{Schema: 1, CapturedAt: at.UTC(), Baseline: b, Digest: hex.EncodeToString(sum[:])}, nil
}

func (s Snapshot) Verify() error {
	if s.Schema != 1 || s.Digest == "" || s.CapturedAt.IsZero() {
		return errors.New("invalid snapshot metadata")
	}
	copy, err := Seal(s.Baseline, s.CapturedAt)
	if err != nil {
		return err
	}
	if copy.Digest != s.Digest {
		return errors.New("snapshot digest mismatch")
	}
	return nil
}
