package httpapi

import (
	"errors"
	"net/http"

	"github.com/FastR-D/FastCAS/internal/core"
	"github.com/go-chi/chi/v5"
)

func telemetryFailure(w http.ResponseWriter, err error) {
	if errors.Is(err, core.ErrInvalidActivity) {
		problem(w, 400, "invalid_activity", err.Error())
		return
	}
	failure(w, err)
}
func (s *Server) ingestActivity(w http.ResponseWriter, r *http.Request) {
	client, ok := s.client(w, r)
	if !ok {
		return
	}
	events, err := decodeActivityEvents(r)
	if err != nil {
		problem(w, 400, "invalid_activity", "Expected an events array with valid activity fields and integer values")
		return
	}
	ingest := s.Store.IngestActivityEvents
	switch r.Header.Get("X-FastCAS-Activity-Aggregation") {
	case "":
	case "daily":
		ingest = s.Store.IncrementActivityEvents
	default:
		telemetryFailure(w, core.ErrInvalidActivity)
		return
	}
	result, err := ingest(r.Context(), client, events)
	if err != nil {
		telemetryFailure(w, err)
		return
	}
	send(w, 200, result)
}

// A pointer distinguishes a required zero value from missing or null JSON.
func decodeActivityEvents(r *http.Request) ([]core.ActivityEventInput, error) {
	var input struct {
		Events []struct {
			core.ActivityEventInput
			Value *int64 `json:"value"`
		} `json:"events"`
	}
	if err := decode(r, &input); err != nil {
		return nil, err
	}
	if len(input.Events) < 1 || len(input.Events) > 200 {
		return nil, core.ErrInvalidActivity
	}
	events := make([]core.ActivityEventInput, len(input.Events))
	for i, event := range input.Events {
		if event.Value == nil {
			return nil, core.ErrInvalidActivity
		}
		events[i] = event.ActivityEventInput
		events[i].Value = *event.Value
	}
	return events, nil
}

func (s *Server) telemetryStatus(w http.ResponseWriter, r *http.Request) {
	client, ok := s.client(w, r)
	if !ok {
		return
	}
	result, err := s.Store.ClientTelemetryStatus(r.Context(), client)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, result)
}

// Confidential backends enforce their own member/admin access before requesting
// subject-specific or organization-wide telemetry across applications.
func (s *Server) telemetryOverview(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.client(w, r); !ok {
		return
	}
	q := r.URL.Query()
	result, err := s.Store.MonitoringOverview(r.Context(), core.MonitoringFilter{
		Range: q.Get("range"), ClientID: q.Get("client_id"), Subject: q.Get("subject"),
		IncludeAnalytics: q.Get("include_analytics") == "true",
	})
	if err != nil {
		telemetryFailure(w, err)
		return
	}
	send(w, 200, result)
}

func (s *Server) monitoringOverview(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticated(w, r, true); !ok {
		return
	}
	q := r.URL.Query()
	result, err := s.Store.MonitoringOverview(r.Context(), core.MonitoringFilter{Range: q.Get("range"), ClientID: q.Get("client_id"), Subject: q.Get("subject"), Query: q.Get("q")})
	if err != nil {
		telemetryFailure(w, err)
		return
	}
	send(w, 200, result)
}
func (s *Server) monitoringUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticated(w, r, true); !ok {
		return
	}
	result, err := s.Store.MonitoringUserDetail(r.Context(), chi.URLParam(r, "id"), r.URL.Query().Get("range"))
	if err != nil {
		telemetryFailure(w, err)
		return
	}
	send(w, 200, result)
}
