package httpapi_test

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/FastR-D/FastCAS/internal/core"
	"github.com/FastR-D/FastCAS/internal/httpapi"
	"github.com/FastR-D/FastCAS/internal/testutil"
)

func TestTelemetryDashboardAgainstRealBrowser(t *testing.T) {
	if os.Getenv("FASTCAS_BROWSER_CONTRACT") != "1" {
		t.Skip("set FASTCAS_BROWSER_CONTRACT=1 with built console and Chrome")
	}
	_, file, _, _ := runtime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "../.."))
	ctx := context.Background()
	store := testutil.Store(t)
	server := httptest.NewUnstartedServer(nil)
	issuer := "http://" + server.Listener.Addr().String()
	api, err := httpapi.New(store, issuer, true)
	if err != nil {
		t.Fatal(err)
	}
	api.ConsoleEnabled = true
	handler, err := httpapi.Console(api, filepath.Join(root, "web/dist"))
	if err != nil {
		t.Fatal(err)
	}
	server.Config.Handler = handler
	server.Start()
	defer server.Close()
	admin, err := store.CreateIdentity(ctx, "monitor@example.test", "Monitor Admin", "administrator long password", "admin")
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := store.NewSession(ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.DB.Exec(ctx, `UPDATE identities SET mfa_secret='\x01'::bytea WHERE id=$1`, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.DB.Exec(ctx, `UPDATE browser_sessions SET mfa_at=now() WHERE identity_id=$1`, admin.ID); err != nil {
		t.Fatal(err)
	}
	for _, app := range []struct{ id, name string }{{"write", "FastWrite"}, {"read", "FastRead"}} {
		if err = store.RegisterClient(ctx, core.Client{ID: app.id, Name: app.name, Development: true, Redirects: []string{"http://127.0.0.1/callback"}, Scopes: []string{"openid"}}, clientSecret); err != nil {
			t.Fatal(err)
		}
		_, err = store.IngestActivityEvents(ctx, app.id, []core.ActivityEventInput{
			{IdempotencyKey: "duration", Subject: admin.ID, Module: "editor", MetricType: "active_seconds", Value: 3660},
			{IdempotencyKey: "papers", Subject: admin.ID, Module: "reader", MetricType: "papers_read", Value: 8},
			{IdempotencyKey: "edits", Subject: admin.ID, Module: "editor", MetricType: "edits_count", Value: 42},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err = store.IngestActivityEvents(ctx, "read", []core.ActivityEventInput{
		{IdempotencyKey: "custom", Subject: admin.ID, MetricType: "latex_compiles", Value: 12},
		{IdempotencyKey: "unknown-custom", Subject: admin.ID, MetricType: "future_metric", Value: 0},
	}); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "node", "tests/monitoring_contract.mjs")
	cmd.Dir = filepath.Join(root, "web")
	cmd.Env = append(os.Environ(), "FASTCAS_CONTRACT_ORIGIN="+issuer, "FASTCAS_CONTRACT_SESSION="+token)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("monitoring browser contract: %v\n%s", err, output)
	}
	t.Log(string(output))
}
