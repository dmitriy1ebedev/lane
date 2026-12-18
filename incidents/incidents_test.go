package incidents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestJournalFailoverAndOverload(t *testing.T) {
	j := strings.Join([]string{
		`{"type":"host.priority","timestamp":"2026-12-08T07:00:00Z"}`,
		`{"type":"dns.watchdog","state":"FAILOVER","timestamp":"2026-12-08T07:40:59Z"}`,
		`{"type":"dns.watchdog","state":"RESTORED","timestamp":"2026-12-08T07:51:16Z"}`,
		`{"type":"gateway.overloaded","culprit_unit":"example-gateway.service","timestamp":"2026-12-08T09:00:00Z"}`,
		`{"type":"dns.watchdog","state":"FAILOVER","timestamp":"2026-12-08T10:00:00Z"}`,
	}, "\n")
	now := time.Date(2026, 12, 8, 10, 5, 0, 0, time.UTC)
	got := FromJournal(strings.NewReader(j), now.Add(-30*24*time.Hour), now)
	if len(got) != 3 || got[0].Kind != "dns_failover" || got[0].Minutes != 10.3 || got[1].Kind != "gateway_overloaded" || got[2].Minutes != 5 {
		t.Fatalf("%+v", got)
	}
}

func TestRouteEpisodesFoldRetries(t *testing.T) {
	var lines []string
	start := time.Date(2026, 12, 8, 11, 0, 34, 0, time.FixedZone("UTC+3", 3*3600))
	for s := 0; s <= 595; s += 1 {
		lines = append(lines, start.Add(time.Duration(s)*time.Second).Format("2006-01-02T15:04:05-07:00")+" example-host systemd[1]: example-route.service: Failed with result 'exit-code'.")
	}
	lines = append(lines, start.Add(5*time.Hour).Format("2006-01-02T15:04:05-07:00")+" example-host systemd[1]: example-route.service: Failed with result 'exit-code'.")
	ep := RouteEpisodes(ParseFailures(strings.Join(lines, "\n")))
	if len(ep) != 2 || ep[0].Minutes < 9.8 || ep[0].Minutes > 10 || ep[1].Minutes != 0 {
		t.Fatalf("%+v", ep)
	}
}

func TestUpgradesRolledBack(t *testing.T) {
	d := t.TempDir()
	os.WriteFile(filepath.Join(d, "upgrade-a.upgrade.json"), []byte(`{"state":"ROLLED_BACK","created_at":"2026-12-08T08:14:45Z","updated_at":"2026-12-08T08:15:46Z","error":"VPN DNS"}`), 0o600)
	os.WriteFile(filepath.Join(d, "upgrade-b.upgrade.json"), []byte(`{"state":"COMMITTED","created_at":"2026-12-08T08:31:25Z","updated_at":"2026-12-08T08:33:00Z"}`), 0o600)
	got := FromUpgrades(d, time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC))
	if len(got) != 1 || got[0].Minutes != 1 {
		t.Fatalf("%+v", got)
	}
	s := Summary(got)
	if s["count"] != 1 {
		t.Fatal(s)
	}
}

func TestRollbackAndRouteOutageAreOne(t *testing.T) {
	msk := time.FixedZone("UTC+3", 3*3600)
	rb := Incident{Kind: "release_rollback", Start: time.Date(2026, 12, 8, 8, 0, 26, 0, time.UTC), Cause: "route table"}
	rb.close(time.Date(2026, 12, 8, 8, 1, 26, 0, time.UTC))
	rd := Incident{Kind: "route_down", Start: time.Date(2026, 12, 8, 11, 0, 37, 0, msk), Cause: "route"}
	rd.close(time.Date(2026, 12, 8, 11, 10, 29, 0, msk))
	s := Summary([]Incident{rd, rb})
	if s["count"] != 1 || s["minutes"] != 10.1 { // 08:00:26 → 08:10:29 UTC
		t.Fatal(s)
	}
}
