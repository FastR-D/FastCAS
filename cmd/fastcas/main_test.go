package main

import (
	"context"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/FastR-D/FastCAS/internal/core"
	"github.com/FastR-D/FastCAS/internal/testutil"
)

func TestCheckOutboxCommandAlertsOnStalePendingAndDead(t *testing.T) {
	s := testutil.Store(t)
	ctx := context.Background()
	var schema string
	if err := s.DB.QueryRow(ctx, `SHOW search_path`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	dsn, err := url.Parse(s.DB.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	query := dsn.Query()
	query.Set("options", "-csearch_path="+schema)
	dsn.RawQuery = query.Encode()
	t.Setenv("FASTCAS_DATABASE_URL", dsn.String())
	previousArgs := os.Args
	t.Cleanup(func() { os.Args = previousArgs })
	os.Args = []string{"fastcas", "check-outbox"}
	if err := run(); err != nil {
		t.Fatalf("empty queue alerted: %v", err)
	}
	if err := s.RegisterClient(ctx, core.Client{ID: "receiver", Name: "Receiver", Development: true, Redirects: []string{"http://127.0.0.1/callback"}, Scopes: []string{"openid"}}, "long-enough-test-client-secret-32-characters"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(ctx, `INSERT INTO outbox(id,client_id,payload,created_at) VALUES('stale','receiver','{}',now()-interval '45 seconds')`); err != nil {
		t.Fatal(err)
	}
	if err := run(); err == nil {
		t.Fatal("stale pending event did not alert")
	}
	if _, err := s.DB.Exec(ctx, `UPDATE outbox SET dead_at=now() WHERE id='stale'`); err != nil {
		t.Fatal(err)
	}
	if err := run(); err == nil {
		t.Fatal("dead letter did not alert")
	}
	os.Args = []string{"fastcas", "check-outbox", "-max-dead=1"}
	if err := run(); err != nil {
		t.Fatalf("tuned dead-letter threshold failed: %v", err)
	}
	if _, err := s.DB.Exec(ctx, `INSERT INTO outbox(id,client_id,payload,created_at,delivered_at) VALUES('slow','receiver','{}',now()-interval '60 seconds',now()-interval '10 seconds')`); err != nil {
		t.Fatal(err)
	}
	if err := run(); err == nil {
		t.Fatal("slow p95 delivery did not alert")
	}
	os.Args = []string{"fastcas", "check-outbox", "-max-dead=1", "-max-p95-delivery=1m"}
	if err := run(); err != nil {
		t.Fatalf("tuned delivery threshold failed: %v", err)
	}
}

func TestCreateAdminCommandAllowsAdditionalAdministrators(t *testing.T) {
	s := testutil.Store(t)
	ctx := context.Background()
	if _, err := s.CreateIdentity(ctx, "first@example.test", "First", "first long enough password", "admin"); err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := s.DB.QueryRow(ctx, `SHOW search_path`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	dsn, err := url.Parse(s.DB.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	query := dsn.Query()
	query.Set("options", "-csearch_path="+schema)
	dsn.RawQuery = query.Encode()
	t.Setenv("FASTCAS_DATABASE_URL", dsn.String())
	t.Setenv("FASTCAS_ADMIN_EMAIL", "second@example.test")
	t.Setenv("FASTCAS_ADMIN_NAME", "Second Admin")
	t.Setenv("FASTCAS_ADMIN_PASSWORD", "second long enough password")
	previousArgs := os.Args
	t.Cleanup(func() { os.Args = previousArgs })
	os.Args = []string{"fastcas", "create-admin"}
	if err := run(); err != nil {
		t.Fatalf("create-admin failed with an existing administrator: %v", err)
	}
	u, err := s.Authenticate(ctx, "second@example.test", "second long enough password", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if u.Role != "admin" || u.Name != "Second Admin" {
		t.Fatalf("created identity is not an administrator: %+v", u)
	}
	if err := run(); err == nil {
		t.Fatal("duplicate administrator email accepted")
	}
}

func TestLoginKeyCommands(t *testing.T) {
	s := testutil.Store(t)
	ctx := context.Background()
	legacy, err := s.CreateIdentity(ctx, "legacy-cli@example.test", "Legacy CLI", "legacy long password", "member")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, `DELETE FROM login_keys WHERE identity_id=$1`, legacy.ID); err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := s.DB.QueryRow(ctx, `SHOW search_path`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	dsn, err := url.Parse(s.DB.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	query := dsn.Query()
	query.Set("options", "-csearch_path="+schema)
	dsn.RawQuery = query.Encode()
	t.Setenv("FASTCAS_DATABASE_URL", dsn.String())
	previousArgs := os.Args
	t.Cleanup(func() { os.Args = previousArgs })
	output := func(run func() error) string {
		t.Helper()
		read, write, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		previous := os.Stdout
		os.Stdout = write
		runErr := run()
		os.Stdout = previous
		write.Close()
		data, err := io.ReadAll(read)
		read.Close()
		if runErr != nil {
			t.Fatalf("command failed: %v", runErr)
		}
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	os.Args = []string{"fastcas", "backfill-login-keys"}
	backfilled := strings.TrimSpace(output(run))
	fields := strings.Split(backfilled, "\t")
	if len(fields) != 2 || fields[0] != "legacy-cli@example.test" || !core.IsLoginKey(fields[1]) {
		t.Fatalf("unexpected backfill output: %q", backfilled)
	}
	if _, err = s.AuthenticateLoginKey(ctx, fields[1], "cli-peer-1"); err != nil {
		t.Fatal(err)
	}
	os.Args = []string{"fastcas", "login-key", "-email", "legacy-cli@example.test"}
	rotated := strings.TrimSpace(output(run))
	fields = strings.Split(rotated, "\t")
	if len(fields) != 2 || !core.IsLoginKey(fields[1]) {
		t.Fatalf("unexpected login-key output: %q", rotated)
	}
	if _, err = s.AuthenticateLoginKey(ctx, fields[1], "cli-peer-2"); err != nil {
		t.Fatal(err)
	}
}
