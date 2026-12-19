package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/dmitriy1ebedev/lane/incidents"
)

// NewReadOnlyHandler prepares a fixed view from local files supplied by the
// operator. It does not open a listener or read files during HTTP requests.
// The caller controls where the handler is mounted and who can access it.
func NewReadOnlyHandler(ctx context.Context, snapshotPath, incidentsPath string) (http.Handler, error) {
	snapshot, err := readSavedSnapshot(ctx, snapshotPath, "web")
	if err != nil {
		return nil, err
	}
	entries, err := readJSONArray[incidents.TimelineEntry](ctx, incidentsPath, "web")
	if err != nil {
		return nil, err
	}
	timeline, err := incidents.Timeline(entries)
	if err != nil {
		return nil, err
	}
	var page bytes.Buffer
	if err := renderOverview(&page, snapshot, timeline); err != nil {
		return nil, err
	}
	snapshotJSON, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	var diagnostics, diagnosticsError bytes.Buffer
	if writeJSON(&diagnostics, &diagnosticsError, savedDiagnostics(snapshot)) != 0 {
		return nil, fmt.Errorf("web diagnostics: %s", diagnosticsError.String())
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	type response struct {
		contentType string
		body        []byte
	}
	routes := map[string]response{
		"/":                   {"text/html; charset=utf-8", page.Bytes()},
		"/api/v1/snapshot":    {"application/json", snapshotJSON},
		"/api/v1/diagnostics": {"application/json", diagnostics.Bytes()},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'")
		view, ok := routes[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", view.contentType)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(view.body)
	}), nil
}
