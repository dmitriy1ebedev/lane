package hostread

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type testReader map[string]string

func (r testReader) ReadFile(_ context.Context, path string) ([]byte, error) {
	value, ok := r[path]
	if !ok {
		return nil, errors.New("missing")
	}
	return []byte(value), nil
}

func TestParseIPv4Routes(t *testing.T) {
	input := "Iface Destination Gateway Flags RefCnt Use Metric Mask MTU Window IRTT\n" +
		"eth0 00000000 010200C0 0003 0 0 0 00000000 0 0 0\n" +
		"eth0 000200C0 00000000 0001 0 0 0 00FFFFFF 0 0 0\n"
	routes, err := ParseIPv4Routes(strings.NewReader(input))
	if err != nil || len(routes) != 2 {
		t.Fatal(routes, err)
	}
	if routes[0].Gateway != "192.0.2.1" || routes[1].Destination != "192.0.2.0/24" {
		t.Fatal(routes)
	}
	if routes[0].Flags != 3 || routes[0].Interface != "eth0" {
		t.Fatal(routes[0])
	}
	if _, err := ParseIPv4Routes(strings.NewReader("bad header\n")); err == nil {
		t.Fatal("invalid header accepted")
	}
}

func TestParseIPv4RoutesRejectsNoncontiguousMask(t *testing.T) {
	input := "Iface Destination Gateway Flags RefCnt Use Metric Mask MTU Window IRTT\n" +
		"eth0 000200C0 00000000 0001 0 0 0 00FF00FF 0 0 0\n"
	if _, err := ParseIPv4Routes(strings.NewReader(input)); err == nil {
		t.Fatal("noncontiguous mask accepted")
	}
}

func TestParseResolver(t *testing.T) {
	input := "# generated fixture\nnameserver 192.0.2.53\nsearch example.test internal\n"
	resolver, err := ParseResolver(strings.NewReader(input))
	if err != nil || len(resolver.Nameservers) != 1 || len(resolver.Search) != 2 {
		t.Fatal(resolver, err)
	}
	if resolver.Nameservers[0] != "192.0.2.53" || resolver.Search[0] != "example.test" {
		t.Fatal(resolver)
	}
	if _, err := ParseResolver(strings.NewReader("nameserver not-an-address\n")); err == nil {
		t.Fatal("invalid resolver address accepted")
	}
}

func TestCaptureHostIsReadOnly(t *testing.T) {
	reader := testReader{
		"/proc/net/route":  "Iface Destination Gateway Flags RefCnt Use Metric Mask MTU Window IRTT\n",
		"/etc/resolv.conf": "nameserver 198.51.100.53\n",
	}
	baseline := CaptureHost(context.Background(), reader, time.Now().UTC())
	if baseline.ActualMutation || len(baseline.Unknown) != 0 || len(baseline.DNS.Nameservers) != 1 {
		t.Fatal(baseline)
	}
	if len(reader) != 2 {
		t.Fatal("capture modified its reader")
	}
}

func TestCaptureHostRecordsUnknownEvidence(t *testing.T) {
	baseline := CaptureHost(context.Background(), testReader{}, time.Now().UTC())
	if len(baseline.Unknown) != 2 || baseline.ActualMutation {
		t.Fatal(baseline)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	baseline = CaptureHost(ctx, testReader{}, time.Now().UTC())
	if len(baseline.Unknown) != 1 || baseline.Unknown[0] != "context_cancelled" {
		t.Fatal(baseline)
	}
}

func TestOSReaderChecksCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := (OSReader{}).ReadFile(ctx, "/dev/null"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCompareHost(t *testing.T) {
	first := HostBaseline{
		IPv4Routes: []Route{{Interface: "eth0", Destination: "0.0.0.0/0", Gateway: "192.0.2.1"}},
		DNS:        DNS{Nameservers: []string{"192.0.2.53"}, Search: []string{"example.test"}},
	}
	second := HostBaseline{
		IPv4Routes: []Route{{Interface: "eth0", Destination: "0.0.0.0/0", Gateway: "198.51.100.1"}},
		DNS:        DNS{Nameservers: []string{"192.0.2.53"}, Search: []string{"example.test"}},
	}
	diff := CompareHost(first, second)
	if !diff.Changed || len(diff.Changes) != 1 || diff.Changes[0].Kind != "route" || diff.ActualMutation {
		t.Fatal(diff)
	}
	if CompareHost(first, first).Changed {
		t.Fatal("false drift")
	}
	second.Unknown = []string{"resolver_unavailable"}
	diff = CompareHost(first, second)
	if len(diff.Unknown) != 1 || diff.Unknown[0] != "after:resolver_unavailable" {
		t.Fatal(diff)
	}
	if len(diff.Changes) != 1 {
		t.Fatal("unknown evidence changed the diff count")
	}
}

func TestSnapshotKeepsCallerObservations(t *testing.T) {
	snapshot := Snapshot{
		At:      time.Now().UTC(),
		Entries: []Observation{{Name: "service", Value: "active", Error: ""}},
	}
	if len(snapshot.Entries) != 1 || snapshot.Entries[0].Name != "service" {
		t.Fatal(snapshot)
	}
}
