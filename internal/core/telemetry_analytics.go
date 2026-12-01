package core

import (
	"context"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

type MonitoringAnalytics struct {
	DurationByApp  []MonitoringDurationSeries `json:"duration_by_app"`
	DurationByUser []MonitoringDurationSeries `json:"duration_by_user,omitempty"`
	EventGroups    []MonitoringEventGroup     `json:"event_groups"`
}

type MonitoringDurationSeries struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Seconds map[string]int64 `json:"seconds"`
}

type MonitoringEventGroup struct {
	ClientID   string    `json:"client_id"`
	AppName    string    `json:"app_name"`
	Subject    string    `json:"subject"`
	Name       string    `json:"name"`
	Email      string    `json:"email"`
	Module     string    `json:"module"`
	MetricType string    `json:"metric_type"`
	Unit       string    `json:"unit"`
	EventCount int64     `json:"event_count"`
	Value      int64     `json:"value"`
	OccurredAt time.Time `json:"occurred_at"`
}

func addMonitoringDuration(series map[string]MonitoringDurationSeries, id, name, day string, value int64) {
	entry, ok := series[id]
	if !ok {
		entry = MonitoringDurationSeries{ID: id, Name: name, Seconds: make(map[string]int64)}
		series[id] = entry
	}
	entry.Seconds[day] += value
}

func sortedMonitoringDuration(series map[string]MonitoringDurationSeries) []MonitoringDurationSeries {
	result := make([]MonitoringDurationSeries, 0, len(series))
	for _, entry := range series {
		result = append(result, entry)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

func monitoringEventGroups(ctx context.Context, tx pgx.Tx, predicate string, args []any) ([]MonitoringEventGroup, error) {
	rows, err := tx.Query(ctx, `SELECT d.client_id,a.name,d.subject,COALESCE(i.name,''),COALESCE(i.email,''),
		d.module,d.metric_type,d.unit,sum(d.update_count)::bigint,sum(d.value)::bigint,max(d.occurred_at)
		FROM project_activity_events d JOIN applications a ON a.id=d.client_id LEFT JOIN identities i ON i.id=d.subject
		WHERE d.occurred_at >= $1 AND d.occurred_at < $2`+predicate+`
		GROUP BY (d.occurred_at AT TIME ZONE 'UTC')::date,d.client_id,a.name,d.subject,i.name,i.email,d.module,d.metric_type,d.unit
		ORDER BY max(d.occurred_at) DESC,d.client_id,d.subject,d.module,d.metric_type,d.unit LIMIT 50`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := []MonitoringEventGroup{}
	for rows.Next() {
		var group MonitoringEventGroup
		if err := rows.Scan(&group.ClientID, &group.AppName, &group.Subject, &group.Name, &group.Email,
			&group.Module, &group.MetricType, &group.Unit, &group.EventCount, &group.Value, &group.OccurredAt); err != nil {
			return nil, err
		}
		groups = append(groups, group)
	}
	return groups, rows.Err()
}
