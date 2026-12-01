package fastcas

import (
	"context"
	"encoding/json"
	"net/http"
	"time"
)

// ActivityEvent is a project-reported metric. Reuse IdempotencyKey on retries.
// OccurredAt defaults to server time when nil. Never include credentials in Metadata.
type ActivityEvent struct {
	IdempotencyKey string          `json:"idempotency_key"`
	Subject        string          `json:"subject"`
	Module         string          `json:"module,omitempty"`
	MetricType     string          `json:"metric_type"`
	Value          int64           `json:"value"`
	Unit           string          `json:"unit,omitempty"`
	ResourceID     string          `json:"resource_id,omitempty"`
	Metadata       json.RawMessage `json:"metadata,omitempty"`
	OccurredAt     *time.Time      `json:"occurred_at,omitempty"`
}
type SyncActivityResult struct {
	Accepted   int `json:"accepted"`
	Duplicates int `json:"duplicates"`
}
type TelemetryStatus struct {
	ClientID    string     `json:"client_id"`
	LastSyncAt  *time.Time `json:"last_sync_at"`
	Events24h   int64      `json:"events_24h"`
	TotalEvents int64      `json:"total_events"`
}

// SyncActivity sends 1..200 events using confidential client Basic Auth.
func (c *Client) SyncActivity(ctx context.Context, events []ActivityEvent) (SyncActivityResult, error) {
	return c.sendActivity(ctx, events, nil)
}

// IncrementActivity adds event values to their UTC daily buckets. Reuse each
// event's IdempotencyKey on retries and send new values as deltas, not totals.
func (c *Client) IncrementActivity(ctx context.Context, events []ActivityEvent) (SyncActivityResult, error) {
	return c.sendActivity(ctx, events, map[string]string{"X-FastCAS-Activity-Aggregation": "daily"})
}

func (c *Client) sendActivity(ctx context.Context, events []ActivityEvent, headers map[string]string) (SyncActivityResult, error) {
	var out SyncActivityResult
	err := c.api(ctx, http.MethodPost, "/api/v1/telemetry/events", struct {
		Events []ActivityEvent `json:"events"`
	}{events}, headers, &out)
	return out, err
}
func (c *Client) TelemetryStatus(ctx context.Context) (TelemetryStatus, error) {
	var out TelemetryStatus
	err := c.api(ctx, http.MethodGet, "/api/v1/telemetry/status", nil, nil, &out)
	return out, err
}
