CREATE TABLE project_activity_events (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 client_id text NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
 idempotency_key text NOT NULL,
 subject text NOT NULL,
 module text NOT NULL DEFAULT 'general',
 metric_type text NOT NULL,
 value bigint NOT NULL CHECK(value >= 0 AND value <= 1000000000),
 unit text NOT NULL DEFAULT 'count',
 resource_id text NOT NULL DEFAULT '',
 metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
 occurred_at timestamptz NOT NULL,
 received_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE(client_id, idempotency_key)
);
CREATE TABLE project_activity_daily (
 day date NOT NULL,
 client_id text NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
 subject text NOT NULL,
 module text NOT NULL,
 metric_type text NOT NULL,
 total_value bigint NOT NULL DEFAULT 0,
 event_count bigint NOT NULL DEFAULT 0,
 last_occurred_at timestamptz NOT NULL,
 PRIMARY KEY (day, client_id, subject, module, metric_type)
);
CREATE INDEX activity_events_occurred ON project_activity_events(occurred_at DESC);
CREATE INDEX activity_events_client ON project_activity_events(client_id, occurred_at DESC);
CREATE INDEX activity_events_subject ON project_activity_events(subject, occurred_at DESC);
CREATE INDEX activity_daily_client ON project_activity_daily(day DESC, client_id);
CREATE INDEX activity_daily_subject ON project_activity_daily(day DESC, subject);
-- Status is based on receipt time, including delayed offline uploads.
CREATE INDEX activity_events_received ON project_activity_events(client_id, received_at DESC);
