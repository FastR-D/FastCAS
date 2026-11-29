package httpapi

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FastR-D/FastCAS/internal/core"
)

func TestTelemetryRequestValidationWithoutDatabase(t *testing.T) {
	for _, raw := range []string{
		`{}`, `{"events":null}`, `{"events":[]}`,
		`{"events":[{"idempotency_key":"a","subject":"s","metric_type":"edits_count"}]}`,
		`{"events":[{"value":null}]}`, `{"events":[{"value":1.5}]}`,
		`{"events":[{"value":0,"client_id":"other"}]}`,
		`{"events":[{"value":0}]} {}`,
		`{"events":[{"value":0,"occurred_at":"invalid"}]}`,
	} {
		if _, err := decodeActivityEvents(httptest.NewRequest("POST", "/", strings.NewReader(raw))); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	events, err := decodeActivityEvents(httptest.NewRequest("POST", "/", strings.NewReader(`{"events":[{"idempotency_key":"a","subject":"s","metric_type":"edits_count","value":0}]}`)))
	if err != nil || len(events) != 1 || events[0].Subject != "s" || events[0].Value != 0 {
		t.Fatal(events, err)
	}
	for _, tc := range []struct {
		err    error
		status int
	}{{core.ErrInvalidActivity, 400}, {core.ErrUnauthorized, 401}, {errors.New("private database failure"), 500}} {
		w := httptest.NewRecorder()
		telemetryFailure(w, tc.err)
		if w.Code != tc.status || strings.Contains(w.Body.String(), "private database failure") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
