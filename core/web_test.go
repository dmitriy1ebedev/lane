package core

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dmitriy1ebedev/lane/health"
	"github.com/dmitriy1ebedev/lane/status"
)

func TestReadOnlyHandler(t *testing.T) {
	dir := t.TempDir()
	snapshot := filepath.Join(dir, "snapshot.json")
	incidents := filepath.Join(dir, "incidents.json")
	if err := os.WriteFile(snapshot, []byte(`{"version":"example","unavailable":["host: <missing>"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(incidents, []byte("[]"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	h, err := NewReadOnlyHandler(ctx, snapshot, incidents)
	if err != nil {
		t.Fatal(err)
	}
	var cli, stderr bytes.Buffer
	if code := runOfflineDiagnostics(ctx, []string{snapshot}, &cli, &stderr); code != 0 {
		t.Fatalf("diagnose exit %d: %s", code, stderr.String())
	}
	if err := os.Remove(snapshot); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{http.MethodGet, "/", "host: &lt;missing&gt;", http.StatusOK},
		{http.MethodGet, "/api/v1/snapshot", `"version":"example"`, http.StatusOK},
		{http.MethodGet, "/api/v1/diagnostics", strings.TrimSpace(cli.String()), http.StatusOK},
		{http.MethodHead, "/", "", http.StatusOK},
		{http.MethodPost, "/", "method not allowed", http.StatusMethodNotAllowed},
		{http.MethodGet, "/unknown", "404", http.StatusNotFound},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, nil))
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.body) ||
			(tc.method == http.MethodHead && rec.Body.Len() != 0) || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: %d %q", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
	if _, err := NewReadOnlyHandler(ctx, snapshot, incidents); err == nil {
		t.Fatal("accepted a missing snapshot")
	}
}

func TestOverviewHomeAssistantFixture(t *testing.T) {
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dashboard" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer fixture.Close()

	checker := health.New(func(ctx context.Context, endpoint health.Endpoint) (health.Result, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.Target, nil)
		if err != nil {
			return health.Result{}, err
		}
		resp, err := fixture.Client().Do(req)
		if err != nil {
			return health.Result{}, err
		}
		defer resp.Body.Close()
		return health.Result{OK: resp.StatusCode == http.StatusOK}, nil
	})
	link := fixture.URL + "/dashboard"
	for _, endpoint := range []health.Endpoint{
		{ID: "home-assistant", Name: "Home Assistant fixture", Kind: health.KindHTTP, Target: link},
		{ID: "unavailable-dashboard", Name: "Unavailable dashboard", Kind: health.KindHTTP, Target: fixture.URL + "/missing"},
	} {
		if err := checker.Register(endpoint); err != nil {
			t.Fatal(err)
		}
	}
	report, err := checker.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(status.Snapshot{Version: "example", Health: report})
	if err != nil {
		t.Fatal(err)
	}
	var saved savedSnapshot
	if err := json.Unmarshal(encoded, &saved); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := renderOverview(&out, &saved, nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`href="` + link + `" rel="noreferrer">home-assistant</a> — healthy`,
		`>unavailable-dashboard</a> — unhealthy`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in overview: %s", want, out.String())
		}
	}
	for _, target := range []string{"javascript:alert(1)", "//example.test", "https://example.test/?value=example", "https://user@example.test/"} {
		if got := serviceLink(health.Endpoint{Kind: health.KindHTTP, Target: target}); got != "" {
			t.Fatalf("unexpected link for %q: %q", target, got)
		}
	}
}
