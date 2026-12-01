package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/FastR-D/FastCAS/internal/core"
)

func TestTelemetryHTTPAuthIsolationAndMonitoring(t *testing.T) {
	store, b := setup(t)
	ctx := context.Background()
	if err := store.RegisterClient(ctx, core.Client{ID: "read", Name: "Read", Development: true, Redirects: []string{"http://127.0.0.1:3004/callback"}, Scopes: []string{"openid"}}, clientSecret); err != nil {
		t.Fatal(err)
	}
	call := func(method, path, client, secret, token string, body any) (int, []byte) {
		t.Helper()
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(method, b.issuer+path, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if client != "" {
			req.SetBasicAuth(client, secret)
		}
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "fastcas_session", Value: token})
		}
		res, err := b.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, data
	}
	events := map[string]any{"events": []map[string]any{{"idempotency_key": "same", "subject": "alice", "metric_type": "papers_read", "value": 3}}}
	for _, credentials := range [][2]string{{"", ""}, {"write", "wrong"}} {
		status, _ := call("POST", "/api/v1/telemetry/events", credentials[0], credentials[1], "", events)
		if status != 401 {
			t.Fatal(status)
		}
	}
	for _, client := range []string{"write", "read"} {
		status, raw := call("POST", "/api/v1/telemetry/events", client, clientSecret, "", events)
		if status != 200 || !bytes.Contains(raw, []byte(`"accepted":1`)) {
			t.Fatal(status, string(raw))
		}
	}
	status, raw := call("POST", "/api/v1/telemetry/events", "write", clientSecret, "", events)
	if status != 200 || !bytes.Contains(raw, []byte(`"duplicates":1`)) {
		t.Fatal(status, string(raw))
	}
	status, raw = call("GET", "/api/v1/telemetry/status?client_id=read", "write", clientSecret, "", nil)
	var sync core.ClientTelemetryStatus
	if err := json.Unmarshal(raw, &sync); err != nil || status != 200 || sync.ClientID != "write" || sync.TotalEvents != 1 {
		t.Fatal(status, string(raw), err)
	}
	for _, body := range []any{map[string]any{"events": []any{}}, map[string]any{"client_id": "read", "events": events["events"]}, map[string]any{"events": []any{map[string]any{"idempotency_key": "bad", "subject": "alice", "metric_type": "papers_read", "value": -1}}}} {
		status, raw = call("POST", "/api/v1/telemetry/events", "write", clientSecret, "", body)
		if status != 400 {
			t.Fatal(status, string(raw))
		}
	}
	paths := []string{"/api/v1/admin/monitoring/overview", "/api/v1/admin/monitoring/users/alice"}
	for _, path := range paths {
		status, _ = call("GET", path, "write", clientSecret, "", nil)
		if status != 401 {
			t.Fatal(status)
		}
	}
	member, err := store.CreateIdentity(ctx, "telemetry-member@example.test", "Member", "correct horse battery staple", "member")
	if err != nil {
		t.Fatal(err)
	}
	memberToken, _, err := store.NewSession(ctx, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := store.CreateIdentity(ctx, "telemetry-admin@example.test", "Admin", "correct horse battery staple", "admin")
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := store.NewSession(ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		status, _ = call("GET", path, "", "", memberToken, nil)
		if status != 403 {
			t.Fatal(status)
		}
		status, raw = call("GET", path, "", "", token, nil)
		if status != 403 || !bytes.Contains(raw, []byte("admin_mfa_required")) {
			t.Fatal(status, string(raw))
		}
	}
	if _, err = store.DB.Exec(ctx, `UPDATE identities SET mfa_secret='\x01'::bytea WHERE id=$1`, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.DB.Exec(ctx, `UPDATE browser_sessions SET mfa_at=now() WHERE identity_id=$1`, admin.ID); err != nil {
		t.Fatal(err)
	}
	status, raw = call("GET", paths[0]+"?range=7d&client_id=read&subject=alice", "", "", token, nil)
	var overview core.MonitoringOverview
	if err = json.Unmarshal(raw, &overview); err != nil || status != 200 || overview.Summary.TotalPapersRead != 3 || overview.Summary.TotalEvents != 1 || len(overview.DailySeries) != 7 {
		t.Fatal(status, string(raw), err)
	}
	status, raw = call("GET", paths[1]+"?range=90d", "", "", token, nil)
	var detail core.MonitoringUserDetail
	if err = json.Unmarshal(raw, &detail); err != nil || status != 200 || detail.User.Subject != "alice" || detail.User.ActiveApps != 2 || detail.User.PapersRead != 6 {
		t.Fatal(status, string(raw), err)
	}
	status, _ = call("GET", paths[0]+"?range=invalid", "", "", token, nil)
	if status != 400 {
		t.Fatal(status)
	}
	if _, err = store.DB.Exec(ctx, `UPDATE browser_sessions SET mfa_at=now()-interval '1 hour' WHERE identity_id=$1`, admin.ID); err != nil {
		t.Fatal(err)
	}
	status, _ = call("GET", paths[0], "", "", token, nil)
	if status != 403 {
		t.Fatal("stale MFA accepted", status)
	}
	// Confidential clients can read across projects; browser sessions cannot
	// substitute for client authentication, even when the session is an admin.
	for _, credentials := range [][3]string{{"", "", ""}, {"write", "wrong", ""}, {"write", "", ""}, {"", "", memberToken}, {"", "", token}} {
		status, raw = call("GET", "/api/v1/telemetry/overview", credentials[0], credentials[1], credentials[2], nil)
		if status != 401 {
			t.Fatal(status, string(raw))
		}
	}
	if _, err = store.IngestActivityEvents(ctx, "read", []core.ActivityEventInput{
		{IdempotencyKey: "custom-alice", Subject: "alice", MetricType: "latex_compiles", Value: 5},
		{IdempotencyKey: "custom-bob", Subject: "bob", MetricType: "latex_compiles", Value: 2},
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query                    string
		days                     int
		events, papers, compiles int64
	}{
		{"", 30, 4, 6, 7},
		{"?range=7d&client_id=read&subject=alice", 7, 2, 3, 5},
		{"?range=90d&subject=alice", 90, 3, 6, 5},
		{"?range=30d&client_id=write", 30, 1, 3, 0},
		{"?subject=missing", 30, 0, 0, 0},
	} {
		status, raw = call("GET", "/api/v1/telemetry/overview"+tc.query, "write", clientSecret, "", nil)
		var got core.MonitoringOverview
		if err := json.Unmarshal(raw, &got); err != nil || status != 200 || got.Summary.TotalEvents != tc.events || got.Summary.TotalPapersRead != tc.papers || got.Summary.CustomMetrics["latex_compiles"] != tc.compiles || len(got.DailySeries) != tc.days {
			t.Fatal(tc.query, status, string(raw), err)
		}
	}
	status, raw = call("GET", "/api/v1/telemetry/overview?range=14d", "write", clientSecret, "", nil)
	if status != 400 || !bytes.Contains(raw, []byte(`"invalid_activity"`)) {
		t.Fatal(status, string(raw))
	}
	if _, err = store.DB.Exec(ctx, `UPDATE applications SET active=false WHERE id='write'`); err != nil {
		t.Fatal(err)
	}
	status, _ = call("GET", "/api/v1/telemetry/overview", "write", clientSecret, "", nil)
	if status != 401 {
		t.Fatal("inactive client accepted", status)
	}
	if _, err = store.DB.Exec(ctx, `UPDATE applications SET config=config || '{"public":true}'::jsonb WHERE id='read'`); err != nil {
		t.Fatal(err)
	}
	status, _ = call("GET", "/api/v1/telemetry/overview", "read", clientSecret, "", nil)
	if status != 401 {
		t.Fatal("public client accepted", status)
	}
}

func TestTelemetryHTTPMaximumBatch(t *testing.T) {
	store, b := setup(t)
	events := make([]core.ActivityEventInput, 200)
	for i := range events {
		events[i] = core.ActivityEventInput{IdempotencyKey: fmt.Sprintf("%03d", i) + strings.Repeat("界", 125), Subject: strings.Repeat("界", 128), ResourceID: strings.Repeat("界", 128), MetricType: "papers_read", Value: 1, Metadata: json.RawMessage(`"` + strings.Repeat("x", 4094) + `"`)}
	}
	body, err := json.Marshal(map[string]any{"events": events})
	if err != nil {
		t.Fatal(err)
	}
	if len(body) <= 1<<20 {
		t.Fatal("fixture must exceed generic body limit")
	}
	req, err := http.NewRequest("POST", b.issuer+"/api/v1/telemetry/events", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.SetBasicAuth("write", clientSecret)
	req.Header.Set("Content-Type", "application/json")
	response, err := b.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var result core.IngestActivityResult
	if err = json.NewDecoder(response.Body).Decode(&result); err != nil || response.StatusCode != 200 || result.Accepted != 200 {
		t.Fatal(response.StatusCode, result, err)
	}
	status, err := store.ClientTelemetryStatus(context.Background(), "write")
	if err != nil || status.TotalEvents != 200 {
		t.Fatal(status, err)
	}
}

func TestTelemetryHTTPIncrementAndAnalyticsOptIn(t *testing.T) {
	_, b := setup(t)
	call := func(method, path, aggregation, body string, out any) int {
		t.Helper()
		req, err := http.NewRequest(method, b.issuer+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.SetBasicAuth("write", clientSecret)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-FastCAS-Activity-Aggregation", aggregation)
		response, err := b.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if out != nil {
			if err := json.NewDecoder(response.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
		return response.StatusCode
	}
	const endpoint = "/api/v1/telemetry/events"
	const body = `{"events":[{"idempotency_key":"short-a","subject":"alice","metric_type":"active_seconds","value":3},{"idempotency_key":"short-b","subject":"alice","metric_type":"active_seconds","value":5}]}`
	if status := call(http.MethodPost, endpoint, "invalid", body, nil); status != 400 {
		t.Fatal(status)
	}
	var result core.IngestActivityResult
	if status := call(http.MethodPost, endpoint, "daily", body, &result); status != 200 || result.Accepted != 2 {
		t.Fatal(status, result)
	}
	if status := call(http.MethodPost, endpoint, "daily", body, &result); status != 200 || result.Duplicates != 2 {
		t.Fatal(status, result)
	}
	var baseline, personal core.MonitoringOverview
	if status := call(http.MethodGet, "/api/v1/telemetry/overview", "", "", &baseline); status != 200 || baseline.Analytics != nil {
		t.Fatal(status, baseline.Analytics)
	}
	if status := call(http.MethodGet, "/api/v1/telemetry/overview?include_analytics=true&subject=alice", "", "", &personal); status != 200 || personal.Analytics == nil || len(personal.Analytics.DurationByUser) != 0 || len(personal.Analytics.DurationByApp) != 1 || len(personal.Analytics.EventGroups) != 1 {
		t.Fatal(status, personal.Analytics)
	}
	group := personal.Analytics.EventGroups[0]
	if group.Value != 8 || group.EventCount != 2 || len(personal.RecentEvents) != 1 || personal.RecentEvents[0].EventCount == nil || *personal.RecentEvents[0].EventCount != 2 {
		t.Fatal(group, personal.RecentEvents)
	}
}
