package routerbaseline

import (
	"reflect"
	"testing"
	"time"
)

func readyBaseline() Baseline {
	b := New("192.0.2.1")
	b.Blockers = nil
	b.Firmware = Fact{Key: "firmware", Value: "1.0", Confidence: Verified, Evidence: "readback:1"}
	b.DHCP = []Fact{{Key: "dhcp_pool", Value: "192.0.2.10-192.0.2.20", Confidence: Verified, Evidence: "readback:2"}}
	b.Features = []Fact{{Key: "router_readback", Value: "confirmed", Confidence: Verified, Evidence: "readback:3"}}
	b.Recovery = []Fact{{Key: "independent_management", Value: "session", Confidence: Verified, Evidence: "receipt:1"}}
	return b
}

func TestUnknownCannotBecomeFact(t *testing.T) {
	b := New("192.0.2.1")
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	if b.ReadyForMutation() {
		t.Fatal("unsafe baseline ready")
	}
	b.Firmware.Value = "made-up"
	if b.Validate() == nil {
		t.Fatal("unknown asserted value")
	}
	b.Firmware.Confidence = Verified
	if b.Validate() == nil {
		t.Fatal("verified without evidence")
	}
	b.Firmware.Evidence = "readback:1"
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestReadyForMutationUsesGenericRequiredFacts(t *testing.T) {
	b := readyBaseline()
	if !b.ReadyForMutation() {
		t.Fatal("fully verified baseline rejected")
	}
	b.Recovery = nil
	if b.ReadyForMutation() {
		t.Fatal("missing independent recovery accepted")
	}
	b = readyBaseline()
	b.Required = []string{"client_identity"}
	b.Client = []Fact{{Key: "client_identity", Value: "device-1", Confidence: Verified, Evidence: "lease:1"}}
	if !b.ReadyForMutation() {
		t.Fatal("custom required fact rejected")
	}
}

func TestDiffStable(t *testing.T) {
	a := New("192.0.2.1")
	b := a
	b.Features = []Fact{{Key: "vpn_client", Confidence: Unknown}, {Key: "dhcp_reservations", Confidence: Unknown}}
	if got := Diff(a, b); !reflect.DeepEqual(got, []string{"dhcp_reservations", "vpn_client"}) {
		t.Fatal(got)
	}
}

func TestCapabilityUnknown(t *testing.T) {
	m, err := BuildMatrix("", []Capability{
		{Name: "vpn_client", Confidence: Unknown},
		{Name: "dhcp", Supported: true, Confidence: Verified, Evidence: "readback"},
	})
	if err != nil || m.CanUse("vpn_client") || !m.CanUse("dhcp") {
		t.Fatal(m, err)
	}
	if _, err = BuildMatrix("", []Capability{{Name: "vpn_client", Supported: true, Confidence: Unknown}}); err == nil {
		t.Fatal("unsupported assertion")
	}
}

func TestAssessManagementFreshness(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	good := ManagementPath{Name: "session-a", TransportOnline: true, Authenticated: true,
		Independent: true, LastVerified: now.Add(-time.Minute), Evidence: "receipt:1"}
	if !AssessManagement([]ManagementPath{good}, now, 5*time.Minute).Safe {
		t.Fatal("fresh independent path rejected")
	}
	stale := good
	stale.LastVerified = now.Add(-time.Hour)
	if AssessManagement([]ManagementPath{stale}, now, 5*time.Minute).Safe {
		t.Fatal("stale path accepted")
	}
	shared := good
	shared.Independent = false
	if AssessManagement([]ManagementPath{shared}, now, 5*time.Minute).Safe {
		t.Fatal("dependent path accepted")
	}
}

func TestSnapshotSealAndVerify(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	b := readyBaseline()
	s, err := Seal(b, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Verify(); err != nil {
		t.Fatal(err)
	}
	s.Digest = "0"
	if s.Verify() == nil {
		t.Fatal("tampered digest accepted")
	}
}
