ALTER TABLE project_activity_events
 ADD COLUMN aggregation_day date,
 ADD COLUMN update_count bigint NOT NULL DEFAULT 1 CHECK(update_count > 0),
 DROP CONSTRAINT project_activity_events_value_check,
 ADD CHECK(value >= 0 AND (aggregation_day IS NOT NULL OR value <= 1000000000));

CREATE UNIQUE INDEX activity_events_daily_bucket ON project_activity_events
 (client_id, subject, module, metric_type, unit, resource_id, aggregation_day)
 WHERE aggregation_day IS NOT NULL;

-- Keep retries idempotent even after their values have been folded into a bucket.
CREATE TABLE project_activity_update_keys (
 client_id text NOT NULL REFERENCES applications(id) ON DELETE CASCADE,
 idempotency_key text NOT NULL,
 received_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (client_id, idempotency_key)
);
