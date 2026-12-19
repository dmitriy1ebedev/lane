package core

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
