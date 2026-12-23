package core_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/FastR-D/FastCAS/internal/core"
	"github.com/FastR-D/FastCAS/internal/testutil"
	"github.com/pquerna/otp/totp"
)

func TestLoginKeyLifecycle(t *testing.T) {
	s := testutil.Store(t)
	ctx := context.Background()
	user, key, err := s.CreateIdentityWithLoginKey(ctx, "key-user@example.test", "Key User", "correct horse battery staple", "member")
	if err != nil {
		t.Fatal(err)
	}
	if !core.IsLoginKey(key) || !strings.HasPrefix(key, "fck_") || len(key) != 47 {
		t.Fatalf("unexpected key shape: %q", key)
	}
	var stored string
	if err = s.DB.QueryRow(ctx, `SELECT token_hash FROM login_keys WHERE identity_id=$1`, user.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != core.Hash(key) || strings.Contains(stored, key) {
		t.Fatal("login key must be stored only as its SHA-256 hash")
	}
	found, err := s.AuthenticateLoginKey(ctx, "  "+key+" ", "key-peer-1")
	if err != nil || found.ID != user.ID || found.Email != user.Email {
		t.Fatalf("key login failed: %v %+v", err, found)
	}
	status, err := s.LoginKeyStatus(ctx, user.ID)
	if err != nil || !status.Bound || status.Hint == "" || !strings.HasPrefix(key, status.Hint) || status.CreatedAt == nil || status.LastUsedAt == nil {
		t.Fatalf("unexpected status after use: %+v (%v)", status, err)
	}
	if _, err = s.AuthenticateLoginKey(ctx, "fck_"+strings.Repeat("A", 43), "key-peer-2"); !errors.Is(err, core.ErrUnauthorized) {
		t.Fatalf("unknown key accepted: %v", err)
	}
	if _, err = s.AuthenticateLoginKey(ctx, "not-a-key", "key-peer-3"); !errors.Is(err, core.ErrUnauthorized) {
		t.Fatalf("malformed key accepted: %v", err)
	}
	issued, err := s.ResetLoginKey(ctx, "admin", user.ID)
	if err != nil || issued.LoginKey == key || !core.IsLoginKey(issued.LoginKey) || !strings.HasPrefix(issued.LoginKey, issued.Hint) {
		t.Fatalf("reset failed: %+v %v", issued, err)
	}
	if _, err = s.AuthenticateLoginKey(ctx, key, "key-peer-4"); !errors.Is(err, core.ErrUnauthorized) {
		t.Fatal("old key survived reset")
	}
	if _, err = s.AuthenticateLoginKey(ctx, issued.LoginKey, "key-peer-5"); err != nil {
		t.Fatalf("reset key rejected: %v", err)
	}
	if err = s.RevokeLoginKey(ctx, "admin", user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AuthenticateLoginKey(ctx, issued.LoginKey, "key-peer-6"); !errors.Is(err, core.ErrUnauthorized) {
		t.Fatal("revoked key accepted")
	}
	if status, err = s.LoginKeyStatus(ctx, user.ID); err != nil || status.Bound {
		t.Fatalf("revoked key still reported bound: %+v %v", status, err)
	}
	// Self-service reset and revoke use the signed-in session.
	token, _, err := s.NewSession(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.Session(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	selfIssued, err := s.ResetMyLoginKey(ctx, user.ID, session.ID)
	if err != nil || !core.IsLoginKey(selfIssued.LoginKey) {
		t.Fatalf("self reset failed: %v", err)
	}
	if _, err = s.AuthenticateLoginKey(ctx, selfIssued.LoginKey, "key-peer-7"); err != nil {
		t.Fatal(err)
	}
	if err = s.RevokeMyLoginKey(ctx, user.ID, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AuthenticateLoginKey(ctx, selfIssued.LoginKey, "key-peer-8"); !errors.Is(err, core.ErrUnauthorized) {
		t.Fatal("self-revoked key accepted")
	}
	// Disabled accounts keep the binding but cannot use it, and cannot be reset.
	issued, err = s.ResetLoginKey(ctx, "admin", user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetIdentityStatus(ctx, "admin", user.ID, "disabled"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AuthenticateLoginKey(ctx, issued.LoginKey, "key-peer-9"); !errors.Is(err, core.ErrUnauthorized) {
		t.Fatal("disabled user key login accepted")
	}
	if _, err = s.ResetLoginKey(ctx, "admin", user.ID); !errors.Is(err, core.ErrForbidden) {
		t.Fatalf("reset for disabled user returned %v", err)
	}
	if err = s.SetIdentityStatus(ctx, "admin", user.ID, "active"); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteIdentity(ctx, "admin", user.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AuthenticateLoginKey(ctx, issued.LoginKey, "key-peer-10"); !errors.Is(err, core.ErrUnauthorized) {
		t.Fatal("deleted user key login accepted")
	}
	var count int
	if err = s.DB.QueryRow(ctx, `SELECT count(*) FROM login_keys WHERE identity_id=$1`, user.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("deleted identity retained a login key")
	}
}

func TestSelfLoginKeyResetRequiresRecentMFA(t *testing.T) {
	s := testutil.Store(t)
	ctx := context.Background()
	user, _, err := s.CreateIdentityWithLoginKey(ctx, "mfa-key@example.test", "MFA Key", "correct horse battery staple", "member")
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := s.NewSession(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.Session(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	uri, err := s.BeginMFA(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(uri)
	if err != nil {
		t.Fatal(err)
	}
	code, err := totp.GenerateCode(parsed.Query().Get("secret"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.ConfirmMFA(ctx, user.ID, session.ID, code); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ResetMyLoginKey(ctx, user.ID, session.ID); err != nil {
		t.Fatalf("fresh MFA session rejected: %v", err)
	}
	if _, err = s.DB.Exec(ctx, `UPDATE browser_sessions SET authenticated_at=now()-interval '10 minutes',mfa_at=now()-interval '10 minutes' WHERE id=$1`, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ResetMyLoginKey(ctx, user.ID, session.ID); !errors.Is(err, core.ErrUnauthorized) {
		t.Fatalf("stale MFA session allowed reset: %v", err)
	}
	if err = s.RevokeMyLoginKey(ctx, user.ID, session.ID); !errors.Is(err, core.ErrUnauthorized) {
		t.Fatalf("stale MFA session allowed revoke: %v", err)
	}
}

func TestLoginKeyRegistrationClaimAndBackfill(t *testing.T) {
	s := testutil.Store(t)
	ctx := context.Background()
	legacy, err := s.CreateIdentity(ctx, "legacy-key@example.test", "Legacy", "legacy long password", "member")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, `DELETE FROM login_keys WHERE identity_id=$1`, legacy.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec(ctx, `
 INSERT INTO identities(id,email,name,password_hash) VALUES('legacy-import','fr-legacy@fastresearch.invalid','旧账户','');
 INSERT INTO fastresearch_imports(local_account_id,identity_id,legacy_name) VALUES('local','legacy-import','旧账户');
 INSERT INTO identities(id,email,name,password_hash) VALUES('legacy-import-2','fr-legacy2@fastresearch.invalid','未认领','');
 INSERT INTO fastresearch_imports(local_account_id,identity_id,legacy_name) VALUES('local2','legacy-import-2','未认领');`); err != nil {
		t.Fatal(err)
	}
	backfilled, err := s.BackfillLoginKeys(ctx, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if len(backfilled) != 1 || backfilled[0].Email != "legacy-key@example.test" || backfilled[0].IdentityID != legacy.ID || !core.IsLoginKey(backfilled[0].LoginKey) {
		t.Fatalf("unexpected backfill result: %+v", backfilled)
	}
	if again, err := s.BackfillLoginKeys(ctx, "admin"); err != nil || len(again) != 0 {
		t.Fatalf("repeat backfill: %v %+v", err, again)
	}
	// Backfill preserves an explicit revocation.
	revokedUser, err := s.CreateIdentity(ctx, "revoked-backfill@example.test", "Revoked", "revoked long password", "member")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RevokeLoginKey(ctx, "admin", revokedUser.ID); err != nil {
		t.Fatal(err)
	}
	if again, err := s.BackfillLoginKeys(ctx, "admin"); err != nil || len(again) != 0 {
		t.Fatalf("backfill reissued a revoked key: %v %+v", err, again)
	}
	if _, err = s.AuthenticateLoginKey(ctx, backfilled[0].LoginKey, "reg-peer-a"); err != nil {
		t.Fatal(err)
	}
	var placeholderKeys int
	if err = s.DB.QueryRow(ctx, `SELECT count(*) FROM login_keys WHERE identity_id IN ('legacy-import','legacy-import-2')`).Scan(&placeholderKeys); err != nil || placeholderKeys != 0 {
		t.Fatal("backfill bound an unclaimed import")
	}
	if _, err = s.ResetLoginKey(ctx, "admin", "legacy-import-2"); !errors.Is(err, core.ErrForbidden) {
		t.Fatalf("reset on unclaimed import returned %v", err)
	}

	invite, err := s.IssueCredential(ctx, "admin", "invite", "invited-key@example.test")
	if err != nil {
		t.Fatal(err)
	}
	invited, inviteKey, err := s.RedeemCredentialWithLoginKey(ctx, "invite", invite, "Invited", "invited long password")
	if err != nil || invited.Email != "invited-key@example.test" || !core.IsLoginKey(inviteKey) {
		t.Fatalf("invite login key: %v %q", err, inviteKey)
	}
	if _, err = s.AuthenticateLoginKey(ctx, inviteKey, "reg-peer-b"); err != nil {
		t.Fatal(err)
	}
	recovery, err := s.IssueCredential(ctx, "admin", "recovery", "invited-key@example.test")
	if err != nil {
		t.Fatal(err)
	}
	if _, recoveryKey, err := s.RedeemCredentialWithLoginKey(ctx, "recovery", recovery, "", "replacement long password"); err != nil || recoveryKey != "" {
		t.Fatalf("recovery returned a key: %v %q", err, recoveryKey)
	}
	if _, err = s.AuthenticateLoginKey(ctx, inviteKey, "reg-peer-c"); err != nil {
		t.Fatal("password recovery invalidated the existing login key")
	}

	reusable, err := s.IssueReusableInvite(ctx, "admin", core.ReusableInviteOptions{Operations: []string{"register"}, MaxUses: 2, ExpiresInHours: 1})
	if err != nil {
		t.Fatal(err)
	}
	reusableUser, reusableKey, err := s.RedeemReusableRegistrationWithLoginKey(ctx, reusable, "reusable-key@example.test", "Reusable", "reusable long password")
	if err != nil || reusableUser.Email != "reusable-key@example.test" || !core.IsLoginKey(reusableKey) {
		t.Fatalf("reusable login key: %v %q", err, reusableKey)
	}
	if _, err = s.AuthenticateLoginKey(ctx, reusableKey, "reg-peer-d"); err != nil {
		t.Fatal(err)
	}

	proof, err := s.IssueClaim(ctx, "admin", "fr-legacy@fastresearch.invalid", "claimed-key@example.test", false)
	if err != nil {
		t.Fatal(err)
	}
	claimed, claimKey, err := s.RedeemClaimWithLoginKey(ctx, proof, "", "旧账户", "claimed long password")
	if err != nil || claimed.ID != "legacy-import" || !core.IsLoginKey(claimKey) {
		t.Fatalf("claim login key: %v %q", err, claimKey)
	}
	if _, err = s.AuthenticateLoginKey(ctx, claimKey, "reg-peer-e"); err != nil {
		t.Fatal(err)
	}
}
