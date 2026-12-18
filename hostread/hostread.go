// Package hostread reads a host's routing and resolver baseline without
// changing it. Callers supply a Reader, so the public core has no site paths
// and tests use in-memory fixtures only.
package hostread

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Route is one parsed IPv4 route entry.
type Route struct {
	Interface   string `json:"interface"`
	Destination string `json:"destination"`
	Gateway     string `json:"gateway"`
	Flags       uint64 `json:"flags"`
}

// DNS is the resolver state from a resolver configuration file.
type DNS struct {
	Nameservers []string `json:"nameservers"`
	Search      []string `json:"search"`
}

// HostBaseline is a read-only snapshot used for guarded changes.
type HostBaseline struct {
	CapturedAt     time.Time `json:"captured_at"`
	IPv4Routes     []Route   `json:"ipv4_routes"`
	DNS            DNS       `json:"dns"`
	Unknown        []string  `json:"unknown"`
	ActualMutation bool      `json:"actual_mutation"`
}

// Reader reads one host file by path. It must not mutate.
type Reader interface {
	ReadFile(context.Context, string) ([]byte, error)
}

// OSReader reads from the local filesystem.
type OSReader struct{}

// ReadFile checks cancellation before opening the path.
func (OSReader) ReadFile(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}

// Observation is one extra caller-supplied observation.
type Observation struct {
	Name  string
	Value string
	Error string
}

// Snapshot groups observations taken at one time.
type Snapshot struct {
	At      time.Time
	Entries []Observation
}

// ParseIPv4Routes parses the Linux proc route table format. Input is capped
// to one MiB and any malformed entry is rejected.
func ParseIPv4Routes(r io.Reader) ([]Route, error) {
	scan := bufio.NewScanner(io.LimitReader(r, 1<<20))
	out := []Route{}
	header := false
	for scan.Scan() {
		fields := strings.Fields(scan.Text())
		if len(fields) == 0 {
			continue
		}
		if !header {
			if len(fields) < 8 || fields[0] != "Iface" {
				return nil, errors.New("invalid route header")
			}
			header = true
			continue
		}
		if len(fields) < 8 {
			return nil, errors.New("truncated route entry")
		}
		destination, err := decodeIPv4Hex(fields[1])
		if err != nil {
			return nil, err
		}
		gateway, err := decodeIPv4Hex(fields[2])
		if err != nil {
			return nil, err
		}
		flags, err := strconv.ParseUint(fields[3], 16, 32)
		if err != nil {
			return nil, err
		}
		mask, err := decodeIPv4Hex(fields[7])
		if err != nil {
			return nil, err
		}
		prefix, err := netip.ParsePrefix(destination + "/" + maskToBits(mask))
		if err != nil {
			return nil, err
		}
		out = append(out, Route{
			Interface:   fields[0],
			Destination: prefix.Masked().String(),
			Gateway:     gateway,
			Flags:       flags,
		})
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if !header {
		return nil, errors.New("missing route header")
	}
	return out, nil
}

func decodeIPv4Hex(raw string) (string, error) {
	if len(raw) != 8 {
		return "", errors.New("invalid IPv4 route hex")
	}
	value, err := strconv.ParseUint(raw, 16, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d.%d.%d.%d", byte(value), byte(value>>8), byte(value>>16), byte(value>>24)), nil
}

func maskToBits(raw string) string {
	address, err := netip.ParseAddr(raw)
	if err != nil {
		return "invalid"
	}
	octets := address.As4()
	count := 0
	seenZero := false
	for _, octet := range octets {
		for bit := 7; bit >= 0; bit-- {
			if octet&(1<<uint(bit)) != 0 {
				if seenZero {
					return "invalid"
				}
				count++
			} else {
				seenZero = true
			}
		}
	}
	return strconv.Itoa(count)
}

// ParseResolver parses nameserver and search lines. Comments are ignored and
// invalid addresses are rejected.
func ParseResolver(r io.Reader) (DNS, error) {
	scan := bufio.NewScanner(io.LimitReader(r, 1<<20))
	result := DNS{Nameservers: []string{}, Search: []string{}}
	for scan.Scan() {
		fields := strings.Fields(strings.SplitN(scan.Text(), "#", 2)[0])
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "nameserver":
			address, err := netip.ParseAddr(fields[1])
			if err != nil {
				return result, err
			}
			result.Nameservers = append(result.Nameservers, address.String())
		case "search":
			result.Search = append(result.Search, fields[1:]...)
		}
	}
	return result, scan.Err()
}

// CaptureHost reads route and resolver files through r. Unavailable or
// malformed evidence is recorded in Unknown; nothing is mutated.
func CaptureHost(ctx context.Context, r Reader, at time.Time) HostBaseline {
	baseline := HostBaseline{
		CapturedAt: at.UTC(),
		IPv4Routes: []Route{},
		DNS:        DNS{Nameservers: []string{}, Search: []string{}},
		Unknown:    []string{},
	}
	if err := ctx.Err(); err != nil {
		baseline.Unknown = append(baseline.Unknown, "context_cancelled")
		return baseline
	}
	if data, err := r.ReadFile(ctx, "/proc/net/route"); err != nil {
		baseline.Unknown = append(baseline.Unknown, "route_unavailable")
	} else if routes, err := ParseIPv4Routes(strings.NewReader(string(data))); err != nil {
		baseline.Unknown = append(baseline.Unknown, "route_parse_failed")
	} else {
		baseline.IPv4Routes = routes
	}
	if data, err := r.ReadFile(ctx, "/etc/resolv.conf"); err != nil {
		baseline.Unknown = append(baseline.Unknown, "resolver_unavailable")
	} else if resolver, err := ParseResolver(strings.NewReader(string(data))); err != nil {
		baseline.Unknown = append(baseline.Unknown, "resolver_parse_failed")
	} else {
		baseline.DNS = resolver
	}
	return baseline
}

// HostDrift is one difference between two host baselines.
type HostDrift struct {
	Kind   string `json:"kind"`
	Key    string `json:"key"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// HostDiff is a sorted, read-only report of host drift.
type HostDiff struct {
	Changed        bool        `json:"changed"`
	Changes        []HostDrift `json:"changes"`
	Unknown        []string    `json:"unknown"`
	ActualMutation bool        `json:"actual_mutation"`
}

// CompareHost reports route and resolver differences. Missing evidence is
// carried through as Unknown and never treated as equality.
func CompareHost(before, after HostBaseline) HostDiff {
	diff := HostDiff{Changes: []HostDrift{}, Unknown: []string{}}
	if len(before.Unknown) > 0 {
		diff.Unknown = append(diff.Unknown, "before:"+strings.Join(before.Unknown, ","))
	}
	if len(after.Unknown) > 0 {
		diff.Unknown = append(diff.Unknown, "after:"+strings.Join(after.Unknown, ","))
	}
	routeMap := func(baseline HostBaseline) map[string]string {
		out := map[string]string{}
		for _, route := range baseline.IPv4Routes {
			out[route.Interface+"|"+route.Destination] = route.Gateway
		}
		return out
	}
	oldRoutes, newRoutes := routeMap(before), routeMap(after)
	keys := map[string]bool{}
	for key := range oldRoutes {
		keys[key] = true
	}
	for key := range newRoutes {
		keys[key] = true
	}
	for key := range keys {
		if oldRoutes[key] != newRoutes[key] {
			diff.Changes = append(diff.Changes, HostDrift{
				Kind: "route", Key: key, Before: oldRoutes[key], After: newRoutes[key],
			})
		}
	}
	oldNameservers := strings.Join(before.DNS.Nameservers, ",")
	newNameservers := strings.Join(after.DNS.Nameservers, ",")
	if oldNameservers != newNameservers {
		diff.Changes = append(diff.Changes, HostDrift{
			Kind: "resolver", Key: "nameservers", Before: oldNameservers, After: newNameservers,
		})
	}
	oldSearch := strings.Join(before.DNS.Search, ",")
	newSearch := strings.Join(after.DNS.Search, ",")
	if oldSearch != newSearch {
		diff.Changes = append(diff.Changes, HostDrift{
			Kind: "resolver", Key: "search", Before: oldSearch, After: newSearch,
		})
	}
	sort.Slice(diff.Changes, func(i, j int) bool {
		if diff.Changes[i].Kind == diff.Changes[j].Kind {
			return diff.Changes[i].Key < diff.Changes[j].Key
		}
		return diff.Changes[i].Kind < diff.Changes[j].Kind
	})
	diff.Changed = len(diff.Changes) > 0
	return diff
}
