package core_test

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FastR-D/FastCAS/internal/core"
)

func TestTelemetryCustomMetrics(t *testing.T) {
	s, u, _ := fixture(t)
	ctx := context.Background()
	if err := s.RegisterClient(ctx, core.Client{ID: "read", Name: "FastRead", Development: true, Redirects: []string{"http://127.0.0.1:3004/callback"}, Scopes: []string{"openid"}}, "second-client-secret-at-least-32-characters"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for client, events := range map[string][]core.ActivityEventInput{
		"write": {
			{IdempotencyKey: "compile", Subject: u.ID, Module: "editor", MetricType: "latex_compiles", Value: 4},
			{IdempotencyKey: "compile-again", Subject: u.ID, Module: "preview", MetricType: "latex_compiles", Value: 7, OccurredAt: now.AddDate(0, 0, -1)},
			{IdempotencyKey: "other-user", Subject: "external", MetricType: "latex_compiles", Value: 2},
			{IdempotencyKey: "unknown", Subject: u.ID, MetricType: "future_metric", Value: 0},
			{IdempotencyKey: "old", Subject: u.ID, MetricType: "latex_compiles", Value: 100, OccurredAt: now.AddDate(0, 0, -10)},
			{IdempotencyKey: "standard", Subject: u.ID, MetricType: "edits_count", Value: 9},
		},
		"read": {
			{IdempotencyKey: "compile", Subject: u.ID, MetricType: "latex_compiles", Value: 3},
			{IdempotencyKey: "reading", Subject: u.ID, MetricType: "reading_minutes", Value: 25},
		},
	} {
		if _, err := s.IngestActivityEvents(ctx, client, append(events, events[0])); err != nil {
			t.Fatal(err)
		}
	}
	assertMetrics := func(got, want map[string]int64) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("custom metrics = %v, want %v", got, want)
		}
	}
	overview, err := s.MonitoringOverview(ctx, core.MonitoringFilter{Range: "7d"})
	if err != nil {
		t.Fatal(err)
	}
	assertMetrics(overview.Summary.CustomMetrics, map[string]int64{"latex_compiles": 16, "reading_minutes": 25, "future_metric": 0})
	if overview.Summary.TotalEvents != 7 || overview.Summary.TotalEdits != 9 {
		t.Fatal(overview.Summary)
	}
	assertMetrics(overview.ByApp[0].CustomMetrics, map[string]int64{"latex_compiles": 3, "reading_minutes": 25})
	assertMetrics(overview.ByApp[1].CustomMetrics, map[string]int64{"latex_compiles": 13, "future_metric": 0})
	assertMetrics(overview.TopUsers[0].CustomMetrics, map[string]int64{"latex_compiles": 14, "reading_minutes": 25, "future_metric": 0})
	assertMetrics(overview.TopUsers[1].CustomMetrics, map[string]int64{"latex_compiles": 2})
	for _, tc := range []struct {
		filter core.MonitoringFilter
		want   map[string]int64
	}{
		{core.MonitoringFilter{Range: "7d", ClientID: "read", Subject: u.ID}, map[string]int64{"latex_compiles": 3, "reading_minutes": 25}},
		{core.MonitoringFilter{Range: "7d", Query: "ALICE"}, map[string]int64{"latex_compiles": 14, "reading_minutes": 25, "future_metric": 0}},
		{core.MonitoringFilter{Range: "30d", ClientID: "write", Subject: u.ID}, map[string]int64{"latex_compiles": 111, "future_metric": 0}},
		{core.MonitoringFilter{Subject: "missing"}, nil},
	} {
		got, err := s.MonitoringOverview(ctx, tc.filter)
		if err != nil {
			t.Fatal(err)
		}
		assertMetrics(got.Summary.CustomMetrics, tc.want)
	}
	detail, err := s.MonitoringUserDetail(ctx, u.ID, "7d")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"latex_compiles": 14, "reading_minutes": 25, "future_metric": 0}
	assertMetrics(detail.CustomMetrics, want)
	assertMetrics(detail.User.CustomMetrics, want)
	assertMetrics(detail.Summary.CustomMetrics, want)
	empty, err := s.MonitoringUserDetail(ctx, "missing", "7d")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(empty)
	if err != nil || strings.Contains(string(raw), "custom_metrics") {
		t.Fatalf("empty custom metrics should be omitted: %s, %v", raw, err)
	}
}

func TestTelemetryIngestRollupAndMonitoring(t *testing.T) {
	s, u, _ := fixture(t)
	ctx := context.Background()
	if err := s.RegisterClient(ctx, core.Client{ID: "read", Name: "FastRead", Development: true, Redirects: []string{"http://127.0.0.1:3004/callback"}, Scopes: []string{"openid"}}, "second-client-secret-at-least-32-characters"); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	yesterday := now.Add(-24 * time.Hour)
	events := []core.ActivityEventInput{
		{IdempotencyKey: "duration", Subject: u.ID, Module: "editor", MetricType: "active_seconds", Value: 120, OccurredAt: yesterday},
		{IdempotencyKey: "duration2", Subject: u.ID, Module: "editor", MetricType: "active_seconds", Value: 60, OccurredAt: yesterday.Add(time.Second)},
		{IdempotencyKey: "edits", Subject: u.ID, Module: "editor", MetricType: "edits_count", Value: 7, OccurredAt: now},
		{IdempotencyKey: "ai", Subject: u.ID, Module: "assistant", MetricType: "ai_runs", Value: 2, OccurredAt: now},
	}
	result, err := s.IngestActivityEvents(ctx, "write", append(events, events[0]))
	if err != nil || result.Accepted != 4 || result.Duplicates != 1 {
		t.Fatal(result, err)
	}
	result, err = s.IngestActivityEvents(ctx, "write", events)
	if err != nil || result.Accepted != 0 || result.Duplicates != 4 {
		t.Fatal(result, err)
	}
	var total, count int64
	var last time.Time
	err = s.DB.QueryRow(ctx, `SELECT total_value,event_count,last_occurred_at FROM project_activity_daily WHERE client_id='write' AND metric_type='active_seconds'`).Scan(&total, &count, &last)
	if err != nil || total != 180 || count != 2 || last.Sub(yesterday.Add(time.Second)).Abs() > time.Microsecond {
		t.Fatal(total, count, last, err)
	}
	_, err = s.IngestActivityEvents(ctx, "read", []core.ActivityEventInput{{IdempotencyKey: "duration", Subject: u.ID, Module: "reader", MetricType: "papers_read", Value: 3}, {IdempotencyKey: "unknown", Subject: "external-subject", MetricType: "custom_metric", Value: 1}})
	if err != nil {
		t.Fatal(err)
	}
	status, err := s.ClientTelemetryStatus(ctx, "write")
	if err != nil || status.TotalEvents != 4 || status.Events24h != 4 || status.LastSyncAt == nil {
		t.Fatal(status, err)
	}
	overview, err := s.MonitoringOverview(ctx, core.MonitoringFilter{Range: "7d"})
	if err != nil {
		t.Fatal(err)
	}
	if overview.Summary.ActiveUsers != 2 || overview.Summary.ActiveApps != 2 || overview.Summary.TotalEvents != 6 || overview.Summary.TotalDurationSeconds != 180 || overview.Summary.TotalPapersRead != 3 || overview.Summary.TotalEdits != 7 || overview.Summary.TotalAIRuns != 2 || len(overview.DailySeries) != 7 || len(overview.RecentEvents) != 6 {
		t.Fatalf("overview %+v", overview)
	}
	if overview.DailySeries[5].DurationSeconds != 180 || overview.DailySeries[0].TotalEvents != 0 || overview.DailySeries[6].ActiveUsers != 2 {
		t.Fatal(overview.DailySeries)
	}
	for _, filter := range []core.MonitoringFilter{{ClientID: "read", Subject: u.ID}, {ClientID: "read", Query: "ALICE"}, {ClientID: "read", Query: u.Email}} {
		got, err := s.MonitoringOverview(ctx, filter)
		if err != nil || got.Summary.TotalEvents != 1 || got.Summary.TotalPapersRead != 3 || len(got.ByApp) != 1 {
			t.Fatal(got, err)
		}
	}
	empty, err := s.MonitoringOverview(ctx, core.MonitoringFilter{Query: "%"})
	if err != nil || empty.Summary.TotalEvents != 0 || len(empty.DailySeries) != 30 {
		t.Fatal(empty, err)
	}
	detail, err := s.MonitoringUserDetail(ctx, u.ID, "7d")
	if err != nil || detail.User.Name != "Alice" || detail.User.ActiveApps != 2 || detail.Summary.TotalEvents != 5 || len(detail.RecentEvents) != 5 {
		t.Fatal(detail, err)
	}
	if len(detail.ByApp[1].Modules) != 2 || detail.ByApp[1].Modules[1].DurationSeconds != 180 {
		t.Fatal(detail.ByApp)
	}
	// Invalid batch members and database failures leave no partial inserts.
	_, err = s.IngestActivityEvents(ctx, "write", []core.ActivityEventInput{{IdempotencyKey: "valid", Subject: u.ID, MetricType: "papers_read", Value: 1}, {IdempotencyKey: "invalid", Subject: u.ID, MetricType: "papers_read", Value: -1}})
	if err == nil {
		t.Fatal("invalid batch accepted")
	}
	if _, err = s.IngestActivityEvents(ctx, "missing", events); err == nil {
		t.Fatal("missing client accepted")
	}

	// A database error after an earlier event and rollup also rolls everything back.
	if _, err = s.DB.Exec(ctx, `ALTER TABLE project_activity_events ADD CONSTRAINT telemetry_test_failure CHECK(idempotency_key <> 'rollback-z')`); err != nil {
		t.Fatal(err)
	}
	rolledBack, err := s.IngestActivityEvents(ctx, "write", []core.ActivityEventInput{
		{IdempotencyKey: "rollback-a", Subject: u.ID, MetricType: "papers_read", Value: 5},
		{IdempotencyKey: "rollback-z", Subject: u.ID, MetricType: "papers_read", Value: 5},
	})
	if err == nil || rolledBack.Accepted != 0 {
		t.Fatal(rolledBack, err)
	}
	if _, err = s.DB.Exec(ctx, `ALTER TABLE project_activity_events DROP CONSTRAINT telemetry_test_failure`); err != nil {
		t.Fatal(err)
	}
	var rolledUp int64
	if err = s.DB.QueryRow(ctx, `SELECT count(*) FROM project_activity_daily WHERE client_id='write' AND metric_type='papers_read'`).Scan(&rolledUp); err != nil || rolledUp != 0 {
		t.Fatal(rolledUp, err)
	}
	status, _ = s.ClientTelemetryStatus(ctx, "write")
	if status.TotalEvents != 4 {
		t.Fatal(status)
	}
}
func TestTelemetryConcurrentDeduplicationAndLimits(t *testing.T) {
	s, u, _ := fixture(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	for n := 0; n < 8; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.IngestActivityEvents(ctx, "write", []core.ActivityEventInput{{IdempotencyKey: "shared", Subject: u.ID, MetricType: "edits_count", Value: 5}})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	events := make([]core.ActivityEventInput, 200)
	for i := range events {
		events[i] = core.ActivityEventInput{IdempotencyKey: fmt.Sprint(i), Subject: u.ID, MetricType: "exports_count", Value: 1}
	}
	result, err := s.IngestActivityEvents(ctx, "write", events)
	if err != nil || result.Accepted != 200 {
		t.Fatal(result, err)
	}
	got, err := s.MonitoringOverview(ctx, core.MonitoringFilter{IncludeAnalytics: true})
	if err != nil || got.Summary.TotalEvents != 201 || got.Summary.TotalEdits != 5 || got.Summary.TotalExports != 200 || len(got.RecentEvents) != 50 {
		t.Fatal(got, err)
	}
	groups := got.Analytics.EventGroups
	if len(groups) != 2 || groups[0].MetricType != "exports_count" || groups[0].EventCount != 200 || groups[0].Value != 200 {
		t.Fatal(groups)
	}
	detail, err := s.MonitoringUserDetail(ctx, u.ID, "90d")
	if err != nil || len(detail.DailySeries) != 90 || len(detail.RecentEvents) != 30 {
		t.Fatal(detail, err)
	}
}

func TestTelemetryRankingEmptyStatusAndUTCBuckets(t *testing.T) {
	s, u, _ := fixture(t)
	ctx := context.Background()
	status, err := s.ClientTelemetryStatus(ctx, "write")
	if err != nil || status.LastSyncAt != nil || status.TotalEvents != 0 || status.Events24h != 0 {
		t.Fatal(status, err)
	}
	detail, err := s.MonitoringUserDetail(ctx, u.ID, "")
	if err != nil || detail.User.Name != "Alice" || detail.User.LastActiveAt != nil || len(detail.RecentEvents) != 0 {
		t.Fatal(detail, err)
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	when := today.Add(-30 * time.Minute).In(time.FixedZone("UTC+8", 8*3600))
	events := []core.ActivityEventInput{{IdempotencyKey: "utc", Subject: u.ID, MetricType: "comments_count", Value: 3, OccurredAt: when}}
	for n := 0; n < 55; n++ {
		events = append(events, core.ActivityEventInput{IdempotencyKey: fmt.Sprint(n), Subject: fmt.Sprint(n), MetricType: "active_seconds", Value: int64(n + 1)})
	}
	if _, err = s.IngestActivityEvents(ctx, "write", events); err != nil {
		t.Fatal(err)
	}
	overview, err := s.MonitoringOverview(ctx, core.MonitoringFilter{Range: "7d", IncludeAnalytics: true})
	if err != nil || len(overview.TopUsers) != 50 || overview.TopUsers[0].DurationSeconds != 55 || overview.TopUsers[49].DurationSeconds != 6 || overview.Summary.ActiveUsers != 56 {
		t.Fatal(overview, err)
	}
	if overview.DailySeries[5].CommentsCount != 3 || overview.DailySeries[6].CommentsCount != 0 {
		t.Fatal(overview.DailySeries)
	}
	if len(overview.Analytics.DurationByUser) != 55 || len(overview.Analytics.EventGroups) != 50 {
		t.Fatal(overview.Analytics)
	}
}

func TestTelemetryIncrementalBucketsPreserveTotalsAndRetryKeys(t *testing.T) {
	s, u, _ := fixture(t)
	ctx := context.Background()
	if err := s.RegisterClient(ctx, core.Client{ID: "read", Name: "FastRead", Development: true, Redirects: []string{"http://127.0.0.1:3004/callback"}, Scopes: []string{"openid"}}, "second-client-secret-at-least-32-characters"); err != nil {
		t.Fatal(err)
	}
	day := time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)
	first := core.ActivityEventInput{IdempotencyKey: "first", Subject: u.ID, Module: "editor", MetricType: "active_seconds", ResourceID: "doc-1", Value: 3, OccurredAt: day.Add(5 * time.Minute)}
	second := first
	second.IdempotencyKey, second.Value, second.OccurredAt = "second", 7, day.Add(time.Minute)
	legacy := first
	legacy.IdempotencyKey, legacy.Value = "legacy", 2
	if _, err := s.IngestActivityEvents(ctx, "write", []core.ActivityEventInput{legacy}); err != nil {
		t.Fatal(err)
	}
	result, err := s.IncrementActivityEvents(ctx, "write", []core.ActivityEventInput{first, legacy, first})
	if err != nil || result.Accepted != 1 || result.Duplicates != 2 {
		t.Fatal(result, err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.IncrementActivityEvents(ctx, "write", []core.ActivityEventInput{second}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	result, err = s.IngestActivityEvents(ctx, "write", []core.ActivityEventInput{second})
	if err != nil || result.Accepted != 0 || result.Duplicates != 1 {
		t.Fatal(result, err)
	}
	differentResource, nextDay, otherSubject := first, first, first
	differentResource.IdempotencyKey, differentResource.ResourceID = "resource", "doc-2"
	nextDay.IdempotencyKey, nextDay.OccurredAt = "next-day", day.Add(24*time.Hour).In(time.FixedZone("UTC-8", -8*3600))
	otherSubject.IdempotencyKey, otherSubject.Subject = "other", "external"
	if _, err := s.IncrementActivityEvents(ctx, "write", []core.ActivityEventInput{differentResource, nextDay, otherSubject}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IncrementActivityEvents(ctx, "read", []core.ActivityEventInput{first}); err != nil {
		t.Fatal(err)
	}
	var bucketRows, value, updates int64
	var latest time.Time
	if err := s.DB.QueryRow(ctx, `SELECT count(*), COALESCE(sum(value),0), COALESCE(sum(update_count),0), max(occurred_at)
		FROM project_activity_events WHERE client_id='write' AND subject=$1 AND resource_id='doc-1' AND aggregation_day=$2`, u.ID, day.Format("2006-01-02")).Scan(&bucketRows, &value, &updates, &latest); err != nil || bucketRows != 1 || value != 10 || updates != 2 || !latest.Equal(first.OccurredAt) {
		t.Fatal(bucketRows, value, updates, latest, err)
	}
	status, err := s.ClientTelemetryStatus(ctx, "write")
	if err != nil || status.TotalEvents != 6 || status.Events24h != 6 {
		t.Fatal(status, err)
	}
	overview, err := s.MonitoringOverview(ctx, core.MonitoringFilter{Range: "7d", IncludeAnalytics: true})
	if err != nil || overview.Summary.TotalEvents != 7 || overview.Summary.TotalDurationSeconds != 24 || len(overview.Analytics.DurationByUser) != 2 || len(overview.Analytics.DurationByApp) != 2 {
		t.Fatal(overview, err)
	}
	key := day.Format("2006-01-02")
	if overview.Analytics.DurationByApp[0].Seconds[key] != 3 || overview.Analytics.DurationByApp[1].Seconds[key] != 18 {
		t.Fatal(overview.Analytics.DurationByApp)
	}
	personal, err := s.MonitoringOverview(ctx, core.MonitoringFilter{Range: "7d", ClientID: "write", Subject: u.ID, IncludeAnalytics: true})
	if err != nil || len(personal.Analytics.DurationByUser) != 0 || len(personal.Analytics.EventGroups) != 2 {
		t.Fatal(personal, err)
	}
	group := personal.Analytics.EventGroups[1]
	if group.EventCount != 4 || group.Value != 15 || !group.OccurredAt.Equal(first.OccurredAt) {
		t.Fatal(group)
	}
}
