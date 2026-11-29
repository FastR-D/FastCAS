package core

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTelemetryNormalization(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	base := ActivityEventInput{IdempotencyKey: "key", Subject: "subject", MetricType: "active_seconds", Value: 12}
	got, err := normalizeActivity(base, now)
	if err != nil || got.Module != "general" || got.Unit != "seconds" || !got.OccurredAt.Equal(now) || string(got.Metadata) != "{}" {
		t.Fatalf("normalization: %+v %v", got, err)
	}
	tests := []struct {
		name   string
		change func(*ActivityEventInput)
	}{
		{"empty key", func(e *ActivityEventInput) { e.IdempotencyKey = "" }},
		{"long key", func(e *ActivityEventInput) { e.IdempotencyKey = strings.Repeat("x", 129) }},
		{"empty subject", func(e *ActivityEventInput) { e.Subject = "" }},
		{"long subject", func(e *ActivityEventInput) { e.Subject = strings.Repeat("人", 129) }},
		{"invalid utf8", func(e *ActivityEventInput) { e.Subject = string([]byte{0xff}) }},
		{"nul", func(e *ActivityEventInput) { e.Subject = "a\x00b" }},
		{"module uppercase", func(e *ActivityEventInput) { e.Module = "Editor" }},
		{"module length", func(e *ActivityEventInput) { e.Module = strings.Repeat("m", 65) }},
		{"metric prefix", func(e *ActivityEventInput) { e.MetricType = "_edits" }},
		{"metric short", func(e *ActivityEventInput) { e.MetricType = "a" }},
		{"metric length", func(e *ActivityEventInput) { e.MetricType = strings.Repeat("a", 49) }},
		{"negative", func(e *ActivityEventInput) { e.Value = -1 }},
		{"overflow", func(e *ActivityEventInput) { e.Value = 1_000_000_001 }},
		{"unit", func(e *ActivityEventInput) { e.Unit = "minutes" }},
		{"resource", func(e *ActivityEventInput) { e.ResourceID = strings.Repeat("x", 129) }},
		{"metadata invalid", func(e *ActivityEventInput) { e.Metadata = json.RawMessage(`{`) }},
		{"metadata size", func(e *ActivityEventInput) { e.Metadata = json.RawMessage(`"` + strings.Repeat("x", 4095) + `"`) }},
		{"future", func(e *ActivityEventInput) { e.OccurredAt = now.Add(24*time.Hour + time.Second) }},
		{"past", func(e *ActivityEventInput) { e.OccurredAt = now.Add(-365*24*time.Hour - time.Second) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := base
			tt.change(&e)
			if _, err := normalizeActivity(e, now); !errors.Is(err, ErrInvalidActivity) {
				t.Fatalf("expected validation error: %v", err)
			}
		})
	}
	for _, when := range []time.Time{now.Add(24 * time.Hour), now.Add(-365 * 24 * time.Hour)} {
		e := base
		e.OccurredAt = when
		e.Value = 1_000_000_000
		e.Module = strings.Repeat("m", 64)
		e.Subject = strings.Repeat("人", 128)
		e.MetricType = "custom_bytes"
		e.Unit = "bytes"
		e.Metadata = json.RawMessage(`"` + strings.Repeat("x", 4094) + `"`)
		if _, err := normalizeActivity(e, now); err != nil {
			t.Fatal(err)
		}
	}
	base.MetricType = "papers_read"
	got, err = normalizeActivity(base, now)
	if err != nil || got.Unit != "count" {
		t.Fatal(got, err)
	}
	var s Store
	for _, events := range [][]ActivityEventInput{nil, make([]ActivityEventInput, 201), {base, {}}} {
		if _, err := s.IngestActivityEvents(context.Background(), "app", events); !errors.Is(err, ErrInvalidActivity) {
			t.Fatal(err)
		}
	}
}
func TestTelemetryAggregationAndWindow(t *testing.T) {
	var m ActivityMetrics
	for _, metric := range []string{"active_seconds", "papers_read", "edits_count", "ai_runs", "exports_count", "documents_created", "comments_count", "custom_metric"} {
		m.add(metric, 9, 2)
	}
	if m.TotalEvents != 16 || m.DurationSeconds != 9 || m.PapersRead != 9 || m.EditsCount != 9 || m.AIRuns != 9 || m.ExportsCount != 9 || m.DocumentsCreated != 9 || m.CommentsCount != 9 {
		t.Fatal(m)
	}
	now := time.Date(2026, 1, 1, 1, 0, 0, 0, time.FixedZone("east", 8*3600))
	for input, days := range map[string]int{"": 30, "7d": 7, "30d": 30, "90d": 90} {
		r, start, n, err := monitoringWindow(input, now)
		if err != nil || r == "" || n != days || start.Location() != time.UTC || start.Hour() != 0 || start.AddDate(0, 0, n).Format("2006-01-02") != "2026-01-01" {
			t.Fatal(r, start, n, err)
		}
	}
	if _, _, _, err := monitoringWindow("14d", now); err == nil {
		t.Fatal("invalid range accepted")
	}
}
