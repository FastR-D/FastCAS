package fastcas

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

type telemetryTransport struct {
	t        *testing.T
	requests int
	fail     bool
	mode     string
}

func (tr *telemetryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.requests++
	id, secret, ok := req.BasicAuth()
	if !ok || id != url.QueryEscape("app:id") || secret != url.QueryEscape("secret:with spaces") {
		tr.t.Fatal("missing encoded Basic Auth", id, secret)
	}
	raw := `{"client_id":"app:id","last_sync_at":null,"events_24h":1,"total_events":2}`
	if req.URL.Path == "/api/v1/telemetry/events" {
		if req.Method != "POST" || req.Header.Get("Content-Type") != "application/json" {
			tr.t.Fatal("incorrect request")
		}
		if mode := req.Header.Get("X-FastCAS-Activity-Aggregation"); mode != tr.mode {
			tr.t.Fatal("incorrect activity mode", mode)
		}
		var body struct {
			Events []map[string]any `json:"events"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			tr.t.Fatal(err)
		}
		if len(body.Events) != 1 || body.Events[0]["idempotency_key"] != "retry-key" || body.Events[0]["value"] != float64(4) {
			tr.t.Fatal(body)
		}
		if _, ok := body.Events[0]["occurred_at"]; ok {
			tr.t.Fatal("default time should be omitted")
		}
		raw = `{"accepted":1,"duplicates":0}`
	} else if req.URL.Path != "/api/v1/telemetry/status" || req.Method != "GET" {
		tr.t.Fatal(req.URL, req.Method)
	}
	status := 200
	if tr.fail {
		status = 400
		raw = `{"code":"invalid_activity","message":"bad event"}`
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(raw)), Request: req}, nil
}
func TestTelemetryHelpers(t *testing.T) {
	tr := &telemetryTransport{t: t}
	cfg := Config{Issuer: "https://cas.example", ClientID: "app:id", ClientSecret: "secret:with spaces", RedirectURI: "https://app.example/callback", HTTPClient: &http.Client{Transport: tr}}
	c, err := New(cfg, &pathTransactions{})
	if err != nil {
		t.Fatal(err)
	}
	events := []ActivityEvent{{IdempotencyKey: "retry-key", Subject: "user", MetricType: "papers_read", Value: 4}}
	result, err := c.SyncActivity(context.Background(), events)
	if err != nil || result.Accepted != 1 || result.Duplicates != 0 {
		t.Fatal(result, err)
	}
	tr.mode = "daily"
	if result, err = c.IncrementActivity(context.Background(), events); err != nil || result.Accepted != 1 {
		t.Fatal(result, err)
	}
	tr.mode = ""
	status, err := c.TelemetryStatus(context.Background())
	if err != nil || status.TotalEvents != 2 || status.LastSyncAt != nil || status.ClientID != "app:id" {
		t.Fatal(status, err)
	}
	tr.fail = true
	if _, err = c.SyncActivity(context.Background(), events); err == nil {
		t.Fatal("server error ignored")
	}
	if _, err = c.TelemetryStatus(context.Background()); err == nil {
		t.Fatal("status error ignored")
	}
	cfg.ClientSecret = ""
	public, err := New(cfg, &pathTransactions{})
	if err != nil {
		t.Fatal(err)
	}
	before := tr.requests
	if _, err = public.SyncActivity(context.Background(), events); err == nil {
		t.Fatal("public client accepted")
	}
	if _, err = public.TelemetryStatus(context.Background()); err == nil {
		t.Fatal("public client status accepted")
	}
	if tr.requests != before {
		t.Fatal("public client sent request")
	}
}
