package incidents

import (
	"strings"
	"testing"
	"time"
)

func TestMCPPortIncident(t *testing.T) {
	j := `{"type":"mcp.port","state":"DOWN","timestamp":"2026-12-08T10:00:00Z"}
{"type":"mcp.port","state":"RESTORED","timestamp":"2026-12-08T10:03:00Z"}
`
	got := FromJournal(strings.NewReader(j), time.Time{}, time.Now())
	if len(got) != 1 || got[0].Kind != "mcp_port_down" || got[0].Minutes != 3 {
		t.Fatal(got)
	}
}
