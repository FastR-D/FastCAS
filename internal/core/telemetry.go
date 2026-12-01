package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

var ErrInvalidActivity = errors.New("invalid activity")
var activityModule = regexp.MustCompile(`^[a-z0-9._-]{1,64}$`)
var activityMetric = regexp.MustCompile(`^[a-z][a-z0-9_]{1,47}$`)

type ActivityEventInput struct {
	IdempotencyKey string          `json:"idempotency_key"`
	Subject        string          `json:"subject"`
	Module         string          `json:"module"`
	MetricType     string          `json:"metric_type"`
	Value          int64           `json:"value"`
	Unit           string          `json:"unit"`
	ResourceID     string          `json:"resource_id"`
	Metadata       json.RawMessage `json:"metadata"`
	OccurredAt     time.Time       `json:"occurred_at"`
}
type IngestActivityResult struct {
	Accepted   int `json:"accepted"`
	Duplicates int `json:"duplicates"`
}
type ClientTelemetryStatus struct {
	ClientID    string     `json:"client_id"`
	LastSyncAt  *time.Time `json:"last_sync_at"`
	Events24h   int64      `json:"events_24h"`
	TotalEvents int64      `json:"total_events"`
}

func normalizeActivity(e ActivityEventInput, now time.Time) (ActivityEventInput, error) {
	validText := func(s string, min, max int) bool {
		n := utf8.RuneCountInString(s)
		return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && n >= min && n <= max
	}
	if !validText(e.IdempotencyKey, 1, 128) || !validText(e.Subject, 1, 128) || !validText(e.ResourceID, 0, 128) {
		return e, fmt.Errorf("%w: invalid key, subject or resource_id length", ErrInvalidActivity)
	}
	if e.Module == "" {
		e.Module = "general"
	}
	if !activityModule.MatchString(e.Module) || !activityMetric.MatchString(e.MetricType) {
		return e, fmt.Errorf("%w: invalid module or metric_type", ErrInvalidActivity)
	}
	if e.Value < 0 || e.Value > 1_000_000_000 {
		return e, fmt.Errorf("%w: value outside 0..1000000000", ErrInvalidActivity)
	}
	if e.Unit == "" {
		e.Unit = "count"
		if e.MetricType == "active_seconds" {
			e.Unit = "seconds"
		}
	}
	if e.Unit != "count" && e.Unit != "seconds" && e.Unit != "bytes" {
		return e, fmt.Errorf("%w: invalid unit", ErrInvalidActivity)
	}
	if len(e.Metadata) == 0 {
		e.Metadata = json.RawMessage(`{}`)
	}
	if len(e.Metadata) > 4096 || !json.Valid(e.Metadata) {
		return e, fmt.Errorf("%w: metadata must be JSON of at most 4096 bytes", ErrInvalidActivity)
	}
	if e.OccurredAt.IsZero() {
		e.OccurredAt = now
	}
	e.OccurredAt = e.OccurredAt.UTC()
	if e.OccurredAt.After(now.Add(24*time.Hour)) || e.OccurredAt.Before(now.Add(-365*24*time.Hour)) {
		return e, fmt.Errorf("%w: occurred_at outside allowed window", ErrInvalidActivity)
	}
	return e, nil
}

func (s *Store) IngestActivityEvents(ctx context.Context, clientID string, events []ActivityEventInput) (IngestActivityResult, error) {
	return s.ingestActivityEvents(ctx, clientID, events, false)
}

func (s *Store) IncrementActivityEvents(ctx context.Context, clientID string, events []ActivityEventInput) (IngestActivityResult, error) {
	return s.ingestActivityEvents(ctx, clientID, events, true)
}

func (s *Store) ingestActivityEvents(ctx context.Context, clientID string, events []ActivityEventInput, incremental bool) (IngestActivityResult, error) {
	result := IngestActivityResult{}
	if len(events) < 1 || len(events) > 200 {
		return result, fmt.Errorf("%w: batch must contain 1..200 events", ErrInvalidActivity)
	}
	normalized := make([]ActivityEventInput, len(events))
	now := time.Now().UTC()
	for i, e := range events {
		var err error
		normalized[i], err = normalizeActivity(e, now)
		if err != nil {
			return result, fmt.Errorf("event %d: %w", i, err)
		}
	}
	// Stable lock order avoids deadlocks when concurrent batches overlap.
	sort.SliceStable(normalized, func(i, j int) bool { return normalized[i].IdempotencyKey < normalized[j].IdempotencyKey })
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	// Serialize batches for one application: their distinct event keys can still
	// update the same daily rows in opposite orders. Other apps remain independent.
	if _, err = tx.Exec(ctx, `SELECT id FROM applications WHERE id=$1 FOR NO KEY UPDATE`, clientID); err != nil {
		return result, err
	}
	for _, e := range normalized {
		day := e.OccurredAt.Format("2006-01-02")
		accepted, err := storeActivityEvent(ctx, tx, clientID, day, e, incremental)
		if err != nil {
			return IngestActivityResult{}, err
		}
		if !accepted {
			result.Duplicates++
			continue
		}
		_, err = tx.Exec(ctx, `INSERT INTO project_activity_daily(day,client_id,subject,module,metric_type,total_value,event_count,last_occurred_at) VALUES($1,$2,$3,$4,$5,$6,1,$7) ON CONFLICT(day,client_id,subject,module,metric_type) DO UPDATE SET total_value=project_activity_daily.total_value+excluded.total_value,event_count=project_activity_daily.event_count+1,last_occurred_at=GREATEST(project_activity_daily.last_occurred_at,excluded.last_occurred_at)`, day, clientID, e.Subject, e.Module, e.MetricType, e.Value, e.OccurredAt)
		if err != nil {
			return IngestActivityResult{}, err
		}
		result.Accepted++
	}
	if err = tx.Commit(ctx); err != nil {
		return IngestActivityResult{}, err
	}
	return result, nil
}

func storeActivityEvent(ctx context.Context, tx pgx.Tx, clientID, day string, e ActivityEventInput, incremental bool) (bool, error) {
	args := []any{clientID, e.IdempotencyKey, e.Subject, e.Module, e.MetricType, e.Value, e.Unit, e.ResourceID, e.Metadata, e.OccurredAt}
	if !incremental {
		tag, err := tx.Exec(ctx, `INSERT INTO project_activity_events(client_id,idempotency_key,subject,module,metric_type,value,unit,resource_id,metadata,occurred_at)
			SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10
			WHERE NOT EXISTS (SELECT 1 FROM project_activity_update_keys WHERE client_id=$1 AND idempotency_key=$2)
			ON CONFLICT(client_id,idempotency_key) DO NOTHING`, args...)
		return tag.RowsAffected() != 0, err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO project_activity_update_keys(client_id,idempotency_key)
		SELECT $1,$2 WHERE NOT EXISTS (SELECT 1 FROM project_activity_events WHERE client_id=$1 AND idempotency_key=$2)
		ON CONFLICT(client_id,idempotency_key) DO NOTHING`, clientID, e.IdempotencyKey)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO project_activity_events AS events (client_id,idempotency_key,subject,module,metric_type,value,unit,resource_id,metadata,occurred_at,aggregation_day)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT(client_id,subject,module,metric_type,unit,resource_id,aggregation_day) WHERE aggregation_day IS NOT NULL
		DO UPDATE SET value=events.value+excluded.value, update_count=events.update_count+1,
		metadata=CASE WHEN excluded.occurred_at > events.occurred_at THEN excluded.metadata ELSE events.metadata END,
		occurred_at=GREATEST(events.occurred_at,excluded.occurred_at), received_at=GREATEST(events.received_at,excluded.received_at)`, append(args, day)...)
	return err == nil, err
}

func (s *Store) ClientTelemetryStatus(ctx context.Context, clientID string) (ClientTelemetryStatus, error) {
	result := ClientTelemetryStatus{ClientID: clientID}
	err := s.DB.QueryRow(ctx, `SELECT max(received_at),count(*) FILTER(WHERE received_at>=now()-interval '24 hours'),count(*)
		FROM (SELECT received_at FROM project_activity_events WHERE client_id=$1 AND aggregation_day IS NULL
		      UNION ALL SELECT received_at FROM project_activity_update_keys WHERE client_id=$1) receipts`, clientID).Scan(&result.LastSyncAt, &result.Events24h, &result.TotalEvents)
	return result, err
}

type ActivityMetrics struct {
	DurationSeconds  int64 `json:"duration_seconds"`
	PapersRead       int64 `json:"papers_read"`
	EditsCount       int64 `json:"edits_count"`
	AIRuns           int64 `json:"ai_runs"`
	ExportsCount     int64 `json:"exports_count"`
	DocumentsCreated int64 `json:"documents_created"`
	CommentsCount    int64 `json:"comments_count"`
	TotalEvents      int64 `json:"total_events"`
}

// add reports whether the metric is one of the standard activity metrics.
func (m *ActivityMetrics) add(metric string, value, count int64) bool {
	m.TotalEvents += count
	switch metric {
	case "active_seconds":
		m.DurationSeconds += value
	case "papers_read":
		m.PapersRead += value
	case "edits_count":
		m.EditsCount += value
	case "ai_runs":
		m.AIRuns += value
	case "exports_count":
		m.ExportsCount += value
	case "documents_created":
		m.DocumentsCreated += value
	case "comments_count":
		m.CommentsCount += value
	default:
		return false
	}
	return true
}

type MonitoringSummary struct {
	CustomMetrics         map[string]int64 `json:"custom_metrics,omitempty"`
	ActiveUsers           int              `json:"active_users"`
	ActiveApps            int              `json:"active_apps"`
	TotalDurationSeconds  int64            `json:"total_duration_seconds"`
	TotalPapersRead       int64            `json:"total_papers_read"`
	TotalEdits            int64            `json:"total_edits"`
	TotalAIRuns           int64            `json:"total_ai_runs"`
	TotalExports          int64            `json:"total_exports"`
	TotalDocumentsCreated int64            `json:"total_documents_created"`
	TotalComments         int64            `json:"total_comments"`
	TotalEvents           int64            `json:"total_events"`
}
type MonitoringModule struct {
	Module string `json:"module"`
	ActivityMetrics
}
type MonitoringApp struct {
	CustomMetrics map[string]int64 `json:"custom_metrics,omitempty"`
	ClientID      string           `json:"client_id"`
	Name          string           `json:"name"`
	ActiveUsers   int              `json:"active_users"`
	ActivityMetrics
	LastSyncAt *time.Time         `json:"last_sync_at"`
	Modules    []MonitoringModule `json:"modules"`
}
type MonitoringDay struct {
	Day         string `json:"day"`
	ActiveUsers int    `json:"active_users"`
	ActivityMetrics
}
type MonitoringUser struct {
	CustomMetrics map[string]int64 `json:"custom_metrics,omitempty"`
	Subject       string           `json:"subject"`
	Name          string           `json:"name"`
	Email         string           `json:"email"`
	ActiveApps    int              `json:"active_apps"`
	ActivityMetrics
	LastActiveAt *time.Time `json:"last_active_at"`
}
type MonitoringEvent struct {
	ID       string `json:"id"`
	ClientID string `json:"client_id"`
	AppName  string `json:"app_name"`
	Name     string `json:"name"`
	Email    string `json:"email"`
	ActivityEventInput
	ReceivedAt time.Time `json:"received_at"`
	EventCount *int64    `json:"event_count,omitempty"`
}
type MonitoringFilter struct {
	Range, ClientID, Subject, Query string
	IncludeAnalytics                bool
}
type MonitoringOverview struct {
	Range        string               `json:"range"`
	Summary      MonitoringSummary    `json:"summary"`
	ByApp        []MonitoringApp      `json:"by_app"`
	DailySeries  []MonitoringDay      `json:"daily_series"`
	TopUsers     []MonitoringUser     `json:"top_users"`
	RecentEvents []MonitoringEvent    `json:"recent_events"`
	Analytics    *MonitoringAnalytics `json:"analytics,omitempty"`
}
type MonitoringUserDetail struct {
	CustomMetrics map[string]int64 `json:"custom_metrics,omitempty"`
	User          MonitoringUser   `json:"user"`
	MonitoringOverview
}

func monitoringWindow(rangeStr string, now time.Time) (string, time.Time, int, error) {
	if rangeStr == "" {
		rangeStr = "30d"
	}
	days := map[string]int{"7d": 7, "30d": 30, "90d": 90}[rangeStr]
	if days == 0 {
		return "", time.Time{}, 0, fmt.Errorf("%w: range must be 7d, 30d or 90d", ErrInvalidActivity)
	}
	today := time.Date(now.UTC().Year(), now.UTC().Month(), now.UTC().Day(), 0, 0, 0, 0, time.UTC)
	return rangeStr, today.AddDate(0, 0, 1-days), days, nil
}

func (s *Store) MonitoringOverview(ctx context.Context, filter MonitoringFilter) (MonitoringOverview, error) {
	out := MonitoringOverview{ByApp: []MonitoringApp{}, DailySeries: []MonitoringDay{}, TopUsers: []MonitoringUser{}, RecentEvents: []MonitoringEvent{}}
	rangeStr, start, days, err := monitoringWindow(filter.Range, time.Now())
	if err != nil {
		return out, err
	}
	out.Range = rangeStr
	end := start.AddDate(0, 0, days)
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	// LEFT JOIN retains events for subjects not yet imported into FastCAS.
	args := []any{start, end, filter.ClientID, filter.Subject, strings.ToLower(strings.TrimSpace(filter.Query))}
	predicate := ` AND ($3='' OR d.client_id=$3) AND ($4='' OR d.subject=$4) AND ($5='' OR strpos(lower(d.subject||' '||COALESCE(i.name,'')||' '||COALESCE(i.email,'')),$5)>0)`
	rows, err := tx.Query(ctx, `SELECT a.id,a.name,(SELECT max(received_at) FROM project_activity_events e WHERE e.client_id=a.id) FROM applications a WHERE ($1='' OR a.id=$1) ORDER BY a.id`, filter.ClientID)
	if err != nil {
		return out, err
	}
	apps := map[string]int{}
	for rows.Next() {
		var a MonitoringApp
		a.Modules = []MonitoringModule{}
		if err = rows.Scan(&a.ClientID, &a.Name, &a.LastSyncAt); err != nil {
			rows.Close()
			return out, err
		}
		apps[a.ClientID] = len(out.ByApp)
		out.ByApp = append(out.ByApp, a)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	dayUsers := make([]map[string]bool, days)
	for n := 0; n < days; n++ {
		out.DailySeries = append(out.DailySeries, MonitoringDay{Day: start.AddDate(0, 0, n).Format("2006-01-02")})
		dayUsers[n] = map[string]bool{}
	}
	appUsers := map[string]map[string]bool{}
	userApps := map[string]map[string]bool{}
	users := map[string]*MonitoringUser{}
	modules := map[string]map[string]*MonitoringModule{}
	totals := ActivityMetrics{}
	var customTotals map[string]int64
	var durationByApp, durationByUser map[string]MonitoringDurationSeries
	if filter.IncludeAnalytics {
		durationByApp = make(map[string]MonitoringDurationSeries)
		if filter.Subject == "" {
			durationByUser = make(map[string]MonitoringDurationSeries)
		}
	}
	rows, err = tx.Query(ctx, `SELECT d.day,d.client_id,d.subject,d.module,d.metric_type,d.total_value,d.event_count,d.last_occurred_at,COALESCE(i.name,''),COALESCE(i.email,'') FROM project_activity_daily d JOIN applications a ON a.id=d.client_id LEFT JOIN identities i ON i.id=d.subject WHERE d.day >= $1::date AND d.day < $2::date`+predicate, args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var day, last time.Time
		var client, subject, module, metric, name, email string
		var value, count int64
		if err = rows.Scan(&day, &client, &subject, &module, &metric, &value, &count, &last, &name, &email); err != nil {
			rows.Close()
			return out, err
		}
		index := int(day.Sub(start).Hours() / 24)
		a := &out.ByApp[apps[client]]
		if users[subject] == nil {
			users[subject] = &MonitoringUser{Subject: subject, Name: name, Email: email}
			userApps[subject] = map[string]bool{}
		}
		if appUsers[client] == nil {
			appUsers[client] = map[string]bool{}
			modules[client] = map[string]*MonitoringModule{}
		}
		if modules[client][module] == nil {
			modules[client][module] = &MonitoringModule{Module: module}
		}
		u := users[subject]
		if u.LastActiveAt == nil || last.After(*u.LastActiveAt) {
			v := last
			u.LastActiveAt = &v
		}
		userApps[subject][client] = true
		appUsers[client][subject] = true
		dayUsers[index][subject] = true
		if !totals.add(metric, value, count) {
			for _, custom := range []*map[string]int64{&customTotals, &a.CustomMetrics, &u.CustomMetrics} {
				if *custom == nil {
					*custom = make(map[string]int64)
				}
				(*custom)[metric] += value
			}
		}
		for _, m := range []*ActivityMetrics{&a.ActivityMetrics, &u.ActivityMetrics, &out.DailySeries[index].ActivityMetrics, &modules[client][module].ActivityMetrics} {
			m.add(metric, value, count)
		}
		if filter.IncludeAnalytics && metric == "active_seconds" && value > 0 {
			dayKey := out.DailySeries[index].Day
			addMonitoringDuration(durationByApp, client, a.Name, dayKey, value)
			if durationByUser != nil {
				if name == "" {
					name = email
				}
				addMonitoringDuration(durationByUser, subject, name, dayKey, value)
			}
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	out.Summary = MonitoringSummary{
		CustomMetrics: customTotals,
		ActiveUsers:   len(users), ActiveApps: len(appUsers), TotalDurationSeconds: totals.DurationSeconds,
		TotalPapersRead: totals.PapersRead, TotalEdits: totals.EditsCount, TotalAIRuns: totals.AIRuns,
		TotalExports: totals.ExportsCount, TotalDocumentsCreated: totals.DocumentsCreated,
		TotalComments: totals.CommentsCount, TotalEvents: totals.TotalEvents,
	}
	for n := range out.ByApp {
		a := &out.ByApp[n]
		a.ActiveUsers = len(appUsers[a.ClientID])
		for _, m := range modules[a.ClientID] {
			a.Modules = append(a.Modules, *m)
		}
		sort.Slice(a.Modules, func(i, j int) bool { return a.Modules[i].Module < a.Modules[j].Module })
	}
	for n := range out.DailySeries {
		out.DailySeries[n].ActiveUsers = len(dayUsers[n])
	}
	for id, u := range users {
		u.ActiveApps = len(userApps[id])
		out.TopUsers = append(out.TopUsers, *u)
	}
	sort.Slice(out.TopUsers, func(i, j int) bool {
		a, b := out.TopUsers[i], out.TopUsers[j]
		if a.DurationSeconds != b.DurationSeconds {
			return a.DurationSeconds > b.DurationSeconds
		}
		if a.TotalEvents != b.TotalEvents {
			return a.TotalEvents > b.TotalEvents
		}
		return a.Subject < b.Subject
	})
	if len(out.TopUsers) > 50 {
		out.TopUsers = out.TopUsers[:50]
	}
	rows, err = tx.Query(ctx, `SELECT d.id,d.client_id,a.name,COALESCE(i.name,''),COALESCE(i.email,''),d.idempotency_key,d.subject,d.module,d.metric_type,d.value,d.unit,d.resource_id,d.metadata,d.occurred_at,d.received_at,NULLIF(d.update_count,1) FROM project_activity_events d JOIN applications a ON a.id=d.client_id LEFT JOIN identities i ON i.id=d.subject WHERE d.occurred_at >= $1 AND d.occurred_at < $2`+predicate+` ORDER BY d.occurred_at DESC,d.id DESC LIMIT 50`, args...)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var e MonitoringEvent
		if err = rows.Scan(&e.ID, &e.ClientID, &e.AppName, &e.Name, &e.Email, &e.IdempotencyKey, &e.Subject, &e.Module, &e.MetricType, &e.Value, &e.Unit, &e.ResourceID, &e.Metadata, &e.OccurredAt, &e.ReceivedAt, &e.EventCount); err != nil {
			rows.Close()
			return out, err
		}
		out.RecentEvents = append(out.RecentEvents, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	if filter.IncludeAnalytics {
		groups, err := monitoringEventGroups(ctx, tx, predicate, args)
		if err != nil {
			return out, err
		}
		out.Analytics = &MonitoringAnalytics{
			DurationByApp: sortedMonitoringDuration(durationByApp), DurationByUser: sortedMonitoringDuration(durationByUser),
			EventGroups: groups,
		}
	}
	return out, tx.Commit(ctx)
}
func (s *Store) MonitoringUserDetail(ctx context.Context, subject, rangeStr string) (MonitoringUserDetail, error) {
	out := MonitoringUserDetail{User: MonitoringUser{Subject: subject}}
	if subject == "" {
		return out, fmt.Errorf("%w: subject required", ErrInvalidActivity)
	}
	overview, err := s.MonitoringOverview(ctx, MonitoringFilter{Range: rangeStr, Subject: subject})
	if err != nil {
		return out, err
	}
	out.MonitoringOverview = overview
	out.CustomMetrics = overview.Summary.CustomMetrics
	if len(overview.TopUsers) > 0 {
		out.User = overview.TopUsers[0]
	} else {
		err = s.DB.QueryRow(ctx, `SELECT name,email FROM identities WHERE id=$1`, subject).Scan(&out.User.Name, &out.User.Email)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return out, err
		}
	}
	if len(out.RecentEvents) > 30 {
		out.RecentEvents = out.RecentEvents[:30]
	}
	return out, nil
}
