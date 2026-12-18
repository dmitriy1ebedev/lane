// Package incidents summarizes outages from event logs and release records.
package incidents

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

type Incident struct {
	Kind    string    `json:"kind"`
	Start   time.Time `json:"start"`
	End     time.Time `json:"end,omitempty"`
	Minutes float64   `json:"minutes"`
	Cause   string    `json:"cause,omitempty"`
}

func (i *Incident) close(end time.Time) {
	i.End = end
	i.Minutes = float64(int(end.Sub(i.Start).Minutes()*10+0.5)) / 10
}

// FromJournal: DNS watchdog FAILOVER→RESTORED (clients on the router's DNS)
// and gateway.overloaded (load starved the resolver), from Lane's journal.
func FromJournal(r io.Reader, since, now time.Time) []Incident {
	var out []Incident
	var open, mcpOpen *Incident
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		var ev struct {
			Type, State, Reason string
			Culprit             string    `json:"culprit_unit"`
			At                  time.Time `json:"timestamp"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.At.Before(since) {
			continue
		}
		switch {
		case ev.Type == "dns.watchdog" && ev.State == "FAILOVER" && open == nil:
			open = &Incident{Kind: "dns_failover", Start: ev.At, Cause: "DNS service unavailable or slow; clients used fallback DNS"}
		case ev.Type == "dns.watchdog" && ev.State == "RESTORED" && open != nil:
			open.close(ev.At)
			out = append(out, *open)
			open = nil
		case ev.Type == "mcp.port" && ev.State == "DOWN" && mcpOpen == nil:
			mcpOpen = &Incident{Kind: "mcp_port_down", Start: ev.At, Cause: "MCP endpoint unavailable"}
		case ev.Type == "mcp.port" && ev.State == "RESTORED" && mcpOpen != nil:
			mcpOpen.close(ev.At)
			out = append(out, *mcpOpen)
			mcpOpen = nil
		case ev.Type == "gateway.overloaded":
			i := Incident{Kind: "gateway_overloaded", Start: ev.At, Cause: "gateway overloaded: " + ev.Culprit}
			i.close(ev.At)
			out = append(out, i)
		}
	}
	if mcpOpen != nil {
		mcpOpen.close(now)
		mcpOpen.Cause += " (ongoing)"
		out = append(out, *mcpOpen)
	}
	if open != nil {
		open.close(now) // still on the router's DNS
		open.Cause += " (ongoing)"
		out = append(out, *open)
	}
	return out
}

// FromUpgrades: Lane releases that had to roll back (the home saw the change).
func FromUpgrades(dir string, since time.Time) []Incident {
	files, _ := filepath.Glob(filepath.Join(dir, "upgrade-*.upgrade.json"))
	var out []Incident
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var tx struct {
			State   string    `json:"state"`
			Created time.Time `json:"created_at"`
			Updated time.Time `json:"updated_at"`
			Error   string    `json:"error"`
		}
		if json.Unmarshal(b, &tx) != nil || tx.Created.Before(since) {
			continue
		}
		if tx.State == "ROLLED_BACK" || tx.State == "ROLLBACK_FAILED" {
			i := Incident{Kind: "release_rollback", Start: tx.Created, Cause: tx.Error}
			i.close(tx.Updated)
			out = append(out, i)
		}
	}
	return out
}

// RouteEpisodes folds host route failures (systemd retries them
// ~1.5 times a second) into outages: failures closer than 2 min are one.
func RouteEpisodes(failures []time.Time) []Incident {
	sort.Slice(failures, func(i, j int) bool { return failures[i].Before(failures[j]) })
	var out []Incident
	for _, t := range failures {
		if n := len(out); n > 0 && t.Sub(out[n-1].End) < 2*time.Minute {
			out[n-1].close(t)
			continue
		}
		i := Incident{Kind: "route_down", Start: t, Cause: "host route unavailable"}
		i.close(t)
		out = append(out, i)
	}
	return out
}

// ParseFailures reads `journalctl -o short-iso` lines with "Failed with result".
func ParseFailures(text string) []time.Time {
	var out []time.Time
	for _, l := range strings.Split(text, "\n") {
		if !strings.Contains(l, "Failed with result") {
			continue
		}
		f := strings.Fields(l)
		if len(f) == 0 {
			continue
		}
		if t, err := time.Parse("2006-01-02T15:04:05-07:00", f[0]); err == nil {
			out = append(out, t)
		}
	}
	return out
}

// merge folds incidents that overlap in time (±1 min) into one: a release
// rollback and the route outage it caused are one bad moment for the home.
func merge(all []Incident) []Incident {
	sort.Slice(all, func(i, j int) bool { return all[i].Start.Before(all[j].Start) })
	var out []Incident
	for _, i := range all {
		if n := len(out); n > 0 && !i.Start.After(out[n-1].End.Add(time.Minute)) {
			o := &out[n-1]
			if i.Kind != o.Kind {
				o.Kind += "+" + i.Kind
				o.Cause += "; " + i.Cause
			}
			if i.End.After(o.End) {
				o.close(i.End)
			}
			continue
		}
		out = append(out, i)
	}
	return out
}

// Summary is what lane status and MCPshka show: count, minutes, latest ten.
func Summary(all []Incident) map[string]any {
	all = merge(all)
	sort.Slice(all, func(i, j int) bool { return all[i].Start.After(all[j].Start) })
	minutes, kinds := 0.0, map[string]int{}
	for _, i := range all {
		minutes += i.Minutes
		kinds[i.Kind]++
	}
	last := all
	if len(last) > 10 {
		last = last[:10]
	}
	return map[string]any{"count": len(all), "minutes": float64(int(minutes*10+0.5)) / 10, "by_kind": kinds, "latest": last}
}

// TimelineEntry describes an observed incident in a saved timeline. A nil
// recovery timestamp means the input contains no recovery observation.
type TimelineEntry struct {
	Kind      string     `json:"kind"`
	Start     time.Time  `json:"start"`
	Recovered *time.Time `json:"recovered_at"`
	Cause     string     `json:"cause,omitempty"`
}

// Timeline validates, normalizes and orders saved observations without
// inferring recovery or causality from temporal proximity.
func Timeline(entries []TimelineEntry) ([]TimelineEntry, error) {
	out := make([]TimelineEntry, 0, len(entries))
	for i, entry := range entries {
		if strings.TrimSpace(entry.Kind) == "" || entry.Start.IsZero() {
			return nil, fmt.Errorf("incidents: entry %d requires kind and start", i+1)
		}
		entry.Start = entry.Start.UTC()
		if entry.Recovered != nil {
			recovered := entry.Recovered.UTC()
			if recovered.IsZero() || recovered.Before(entry.Start) {
				return nil, fmt.Errorf("incidents: entry %d has invalid recovery time", i+1)
			}
			entry.Recovered = &recovered
		}
		out = append(out, entry)
	}
	slices.SortFunc(out, func(a, b TimelineEntry) int {
		if order := a.Start.Compare(b.Start); order != 0 {
			return order
		}
		if order := strings.Compare(a.Kind, b.Kind); order != 0 {
			return order
		}
		if order := strings.Compare(a.Cause, b.Cause); order != 0 {
			return order
		}
		switch {
		case a.Recovered == nil && b.Recovered == nil:
			return 0
		case a.Recovered == nil:
			return -1
		case b.Recovered == nil:
			return 1
		default:
			return a.Recovered.Compare(*b.Recovered)
		}
	})
	return out, nil
}
