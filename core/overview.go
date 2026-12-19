package core

import (
	"context"
	"fmt"
	"html/template"
	"io"
	"net/url"

	"github.com/dmitriy1ebedev/lane/health"
	"github.com/dmitriy1ebedev/lane/incidents"
)

var overviewPage = template.Must(template.New("overview").Parse(`<!doctype html>
<html lang="en"><meta charset="utf-8"><title>Lane overview</title>
<h1>Lane overview</h1>
<p>Saved snapshot: {{.Snapshot.Version}}</p>
<h2>Inventory</h2>
<ul>{{range .Snapshot.Inventory.Devices}}<li>{{.ID}} — {{.Name}} ({{if .Enabled}}enabled{{else}}disabled{{end}})</li>
{{else}}<li>{{if .DevicesMissing}}Device observations unavailable{{else}}No observed devices{{end}}</li>{{end}}</ul>
<h2>Service health</h2>
<ul>{{range .Health}}<li>{{if .Link}}<a href="{{.Link}}" rel="noreferrer">{{.ID}}</a>{{else}}{{.ID}}{{end}} — {{.State}}</li>
{{else}}<li>{{if .HealthMissing}}Service observations unavailable{{else}}No observed services{{end}}</li>{{end}}</ul>
{{with .Snapshot.Mesh}}<h2>Mesh nodes</h2>
<ul>{{range .Nodes}}<li>{{.ID}} — {{.State}} / {{.Path}}{{if .Stale}} (stale){{end}}; observed {{.ObservedAt.Format "2006-01-02T15:04:05Z07:00"}}{{with .LastError}}; {{.}}{{end}}</li>
{{else}}<li>No observed mesh nodes</li>{{end}}</ul>{{end}}
<h2>Incidents</h2>
<ul>{{range .Incidents}}<li>{{.Kind}} — {{.Start.Format "2006-01-02T15:04:05Z07:00"}}; {{if .Recovered}}recovered {{.Recovered.Format "2006-01-02T15:04:05Z07:00"}}{{else}}recovery unknown{{end}}</li>
{{else}}<li>No recorded incidents in supplied observations</li>{{end}}</ul>
<h2>Unavailable observations</h2>
<ul>{{range .Unavailable}}<li>{{.}}</li>{{else}}<li>No availability notes in supplied snapshot</li>{{end}}</ul>
</html>
`))

func runOverview(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) != 2 {
		fmt.Fprintln(stderr, "usage: lane overview <snapshot.json> <incidents.json>")
		return 2
	}
	snapshot, err := readSavedSnapshot(ctx, args[0], "overview")
	if err != nil {
		return writeCommandError(stdout, stderr, err)
	}
	entries, err := readJSONArray[incidents.TimelineEntry](ctx, args[1], "overview")
	if err != nil {
		return writeCommandError(stdout, stderr, err)
	}
	timeline, err := incidents.Timeline(entries)
	if err != nil {
		return writeCommandError(stdout, stderr, err)
	}
	if err := renderOverview(stdout, snapshot, timeline); err != nil {
		fmt.Fprintln(stderr, "overview:", err)
		return 1
	}
	return 0
}

func renderOverview(out io.Writer, snapshot *savedSnapshot, timeline []incidents.TimelineEntry) error {
	type outcome struct{ ID, State, Link string }
	view := struct {
		Snapshot                      *savedSnapshot
		Health                        []outcome
		Incidents                     []incidents.TimelineEntry
		Unavailable                   []string
		DevicesMissing, HealthMissing bool
	}{
		Snapshot: snapshot, Incidents: timeline,
		DevicesMissing: snapshot.Inventory.Devices == nil,
		HealthMissing:  snapshot.Health.Reports == nil,
	}
	for _, report := range snapshot.Health.Reports {
		view.Health = append(view.Health, outcome{ID: report.Endpoint.ID, State: savedHealthState(report), Link: serviceLink(report.Endpoint)})
	}
	for _, group := range [][]string{snapshot.Unavailable, snapshot.Inventory.Unavailable, snapshot.Health.Unavailable, snapshot.Host.Unavailable} {
		view.Unavailable = append(view.Unavailable, group...)
	}
	return overviewPage.Execute(out, view)
}

func serviceLink(endpoint health.Endpoint) string {
	if endpoint.Kind != health.KindHTTP {
		return ""
	}
	u, err := url.Parse(endpoint.Target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return u.String()
}
