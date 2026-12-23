package core

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	loginKeyPrefix    = "fck_"
	loginKeyHintChars = 6
	// RandomToken returns 43 base64url characters (32 random bytes).
	loginKeyLength = len(loginKeyPrefix) + 43
)

// IsLoginKey reports whether raw has the shape of a generated login key.
func IsLoginKey(raw string) bool {
	raw = strings.TrimSpace(raw)
	return strings.HasPrefix(raw, loginKeyPrefix) && len(raw) == loginKeyLength
}

func newLoginKey() (raw, hint string) {
	raw = loginKeyPrefix + RandomToken()
	return raw, raw[:len(loginKeyPrefix)+loginKeyHintChars]
}

// LoginKeyStatus is safe to show in the account center and administration
// views; it never contains the key itself.
type LoginKeyStatus struct {
	Bound      bool       `json:"bound"`
	Hint       string     `json:"hint"`
	CreatedAt  *time.Time `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
}

// IssuedLoginKey carries the one-time plaintext key returned by creation,
// reset, or backfill operations.
type IssuedLoginKey struct {
	LoginKey  string    `json:"login_key"`
	Hint      string    `json:"hint"`
	CreatedAt time.Time `json:"created_at"`
}

// BackfilledLoginKey pairs a newly issued login key with its account for
// one-time delivery by an administrator.
type BackfilledLoginKey struct {
	IdentityID string `json:"identity_id"`
	Email      string `json:"email"`
	Name       string `json:"name"`
	IssuedLoginKey
}

// insertLoginKey creates or replaces the login key bound to identityID inside
// an existing transaction. Replacing a key invalidates the previous plaintext.
func insertLoginKey(ctx context.Context, tx pgx.Tx, identityID string) (IssuedLoginKey, error) {
	raw, hint := newLoginKey()
	var created time.Time
	err := tx.QueryRow(ctx, `INSERT INTO login_keys(identity_id,token_hash,key_hint) VALUES($1,$2,$3)
 ON CONFLICT(identity_id) DO UPDATE SET token_hash=excluded.token_hash,key_hint=excluded.key_hint,
 created_at=now(),last_used_at=NULL,revoked_at=NULL RETURNING created_at`, identityID, Hash(raw), hint).Scan(&created)
	if err != nil {
		return IssuedLoginKey{}, err
	}
	return IssuedLoginKey{LoginKey: raw, Hint: hint, CreatedAt: created}, nil
}

// AuthenticateLoginKey exchanges a random login key for its active identity.
// It applies the same peer rate-limit window as password sign-in.
func (s *Store) AuthenticateLoginKey(ctx context.Context, raw, peer string) (*Identity, error) {
	allowed, err := s.Allow(ctx, "login-key-peer:"+peer, 12, 15*time.Minute)
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrUnauthorized
	}
	raw = strings.TrimSpace(raw)
	if !IsLoginKey(raw) {
		return nil, ErrUnauthorized
	}
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var user Identity
	err = tx.QueryRow(ctx, `SELECT i.id,i.email,i.name,i.role,i.status,i.email_verified
 FROM login_keys k JOIN identities i ON i.id=k.identity_id
 WHERE k.token_hash=$1 AND k.revoked_at IS NULL AND i.status='active' AND i.deleted_at IS NULL
 FOR UPDATE OF k`, Hash(raw)).Scan(&user.ID, &user.Email, &user.Name, &user.Role, &user.Status, &user.EmailVerified)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, `UPDATE login_keys SET last_used_at=now() WHERE identity_id=$1`, user.ID); err != nil {
		return nil, err
	}
	if err = audit(ctx, tx, user.ID, "login.key", user.ID); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &user, nil
}

// LoginKeyStatus reports whether identityID has an active login key.
func (s *Store) LoginKeyStatus(ctx context.Context, identityID string) (LoginKeyStatus, error) {
	var exists bool
	if err := s.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM identities WHERE id=$1 AND deleted_at IS NULL)`, identityID).Scan(&exists); err != nil {
		return LoginKeyStatus{}, err
	}
	if !exists {
		return LoginKeyStatus{}, ErrForbidden
	}
	status := LoginKeyStatus{}
	var hint string
	var created, used *time.Time
	err := s.DB.QueryRow(ctx, `SELECT key_hint,created_at,last_used_at FROM login_keys WHERE identity_id=$1 AND revoked_at IS NULL`, identityID).Scan(&hint, &created, &used)
	if errors.Is(err, pgx.ErrNoRows) {
		return status, nil
	}
	if err != nil {
		return status, err
	}
	status.Bound, status.Hint, status.CreatedAt, status.LastUsedAt = true, hint, created, used
	return status, nil
}

// ResetLoginKey issues a fresh login key for an active account as an
// administrator. The returned plaintext replaces any previous key.
func (s *Store) ResetLoginKey(ctx context.Context, actor, identityID string) (IssuedLoginKey, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return IssuedLoginKey{}, err
	}
	defer tx.Rollback(ctx)
	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM identities WHERE id=$1 AND deleted_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM fastresearch_imports f WHERE f.identity_id=identities.id AND f.claimed_at IS NULL)
 FOR UPDATE`, identityID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return IssuedLoginKey{}, ErrForbidden
	}
	if err != nil {
		return IssuedLoginKey{}, err
	}
	if status != "active" {
		return IssuedLoginKey{}, ErrForbidden
	}
	issued, err := insertLoginKey(ctx, tx, identityID)
	if err != nil {
		return IssuedLoginKey{}, err
	}
	if err = audit(ctx, tx, actor, "identity.login_key.reset", identityID); err != nil {
		return IssuedLoginKey{}, err
	}
	return issued, tx.Commit(ctx)
}

// ResetLoginKeyByEmail is the command-line convenience wrapper around
// ResetLoginKey.
func (s *Store) ResetLoginKeyByEmail(ctx context.Context, actor, email string) (*Identity, IssuedLoginKey, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var id string
	err := s.DB.QueryRow(ctx, `SELECT id FROM identities WHERE email=$1 AND deleted_at IS NULL`, email).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, IssuedLoginKey{}, ErrForbidden
	}
	if err != nil {
		return nil, IssuedLoginKey{}, err
	}
	issued, err := s.ResetLoginKey(ctx, actor, id)
	if err != nil {
		return nil, IssuedLoginKey{}, err
	}
	user, err := s.Identity(ctx, id)
	if err != nil {
		return nil, IssuedLoginKey{}, err
	}
	return user, issued, nil
}

// RevokeLoginKey disables an account's login key without issuing a new one.
func (s *Store) RevokeLoginKey(ctx context.Context, actor, identityID string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var locked int
	err = tx.QueryRow(ctx, `SELECT 1 FROM identities WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, identityID).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `UPDATE login_keys SET revoked_at=now() WHERE identity_id=$1 AND revoked_at IS NULL`, identityID)
	if err != nil {
		return err
	}
	if result.RowsAffected() > 0 {
		if err = audit(ctx, tx, actor, "identity.login_key.revoke", identityID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// requireKeySession verifies the session belongs to the active identity and,
// when MFA is enabled, that both primary and second-factor proof are recent.
// It returns ErrUnauthorized when a fresh MFA challenge is required.
func requireKeySession(ctx context.Context, tx pgx.Tx, subject, sessionID string) error {
	var sessionLive, recent, mfaEnabled bool
	err := tx.QueryRow(ctx, `SELECT b.id IS NOT NULL,
 b.id IS NOT NULL AND b.authenticated_at>now()-interval '5 minutes' AND (i.mfa_secret IS NULL OR b.mfa_at>now()-interval '5 minutes'),
 i.mfa_secret IS NOT NULL
 FROM identities i LEFT JOIN browser_sessions b ON b.identity_id=i.id AND b.id=$2
 AND b.revoked_at IS NULL AND b.expires_at>now()
 WHERE i.id=$1 AND i.status='active' AND i.deleted_at IS NULL FOR UPDATE OF i`, subject, sessionID).Scan(&sessionLive, &recent, &mfaEnabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if !sessionLive {
		return ErrForbidden
	}
	if mfaEnabled && !recent {
		return ErrUnauthorized
	}
	return nil
}

// ResetMyLoginKey lets a signed-in user replace their own login key. Accounts
// with MFA enabled must have authenticated with MFA within the last five
// minutes.
func (s *Store) ResetMyLoginKey(ctx context.Context, subject, sessionID string) (IssuedLoginKey, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return IssuedLoginKey{}, err
	}
	defer tx.Rollback(ctx)
	if err = requireKeySession(ctx, tx, subject, sessionID); err != nil {
		return IssuedLoginKey{}, err
	}
	issued, err := insertLoginKey(ctx, tx, subject)
	if err != nil {
		return IssuedLoginKey{}, err
	}
	if err = audit(ctx, tx, subject, "login_key.reset", subject); err != nil {
		return IssuedLoginKey{}, err
	}
	return issued, tx.Commit(ctx)
}

// RevokeMyLoginKey lets a signed-in user disable their own login key.
func (s *Store) RevokeMyLoginKey(ctx context.Context, subject, sessionID string) error {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = requireKeySession(ctx, tx, subject, sessionID); err != nil {
		return err
	}
	result, err := tx.Exec(ctx, `UPDATE login_keys SET revoked_at=now() WHERE identity_id=$1 AND revoked_at IS NULL`, subject)
	if err != nil {
		return err
	}
	if result.RowsAffected() > 0 {
		if err = audit(ctx, tx, subject, "login_key.revoke", subject); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// BackfillLoginKeys binds a fresh login key to every existing account that has
// never been bound one. Accounts whose key was explicitly revoked are left
// untouched so the revocation is preserved. Unclaimed FastResearch imports are
// skipped; they receive a key when they are claimed.
func (s *Store) BackfillLoginKeys(ctx context.Context, actor string) ([]BackfilledLoginKey, error) {
	tx, err := s.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT i.id,i.email,i.name FROM identities i
 WHERE i.deleted_at IS NULL
 AND NOT EXISTS(SELECT 1 FROM login_keys k WHERE k.identity_id=i.id)
 AND NOT EXISTS(SELECT 1 FROM fastresearch_imports f WHERE f.identity_id=i.id AND f.claimed_at IS NULL)
 ORDER BY i.id FOR UPDATE OF i`)
	if err != nil {
		return nil, err
	}
	type candidate struct{ id, email, name string }
	var pending []candidate
	for rows.Next() {
		var item candidate
		if err = rows.Scan(&item.id, &item.email, &item.name); err != nil {
			rows.Close()
			return nil, err
		}
		pending = append(pending, item)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	issued := make([]BackfilledLoginKey, 0, len(pending))
	for _, item := range pending {
		key, err := insertLoginKey(ctx, tx, item.id)
		if err != nil {
			return nil, err
		}
		issued = append(issued, BackfilledLoginKey{IdentityID: item.id, Email: item.email, Name: item.name, IssuedLoginKey: key})
	}
	if len(issued) > 0 {
		if err = audit(ctx, tx, actor, "identity.login_key.backfill", "all"); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return issued, nil
}
