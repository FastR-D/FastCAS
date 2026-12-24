package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/FastR-D/FastCAS/internal/core"
	"github.com/pquerna/otp/totp"
)

func TestLoginKeyBrowserLoginHTTP(t *testing.T) {
	store, b := setup(t)
	ctx := context.Background()
	_, key, err := store.CreateIdentityWithLoginKey(ctx, "key-login@example.test", "Key Login", "correct horse battery staple", "member")
	if err != nil {
		t.Fatal(err)
	}
	_, page := b.request("GET", "/login", nil)
	if !strings.Contains(string(page), `name="login_key"`) || !strings.Contains(string(page), `value="key_login"`) {
		t.Fatal("login page missing key login form")
	}
	bad, _ := b.request("POST", "/login", url.Values{"csrf": {csrf(t, page)}, "login_key": {"fck_" + strings.Repeat("A", 43)}, "action": {"key_login"}})
	if bad.StatusCode != 401 {
		t.Fatalf("invalid key status: %d", bad.StatusCode)
	}
	good := newBrowser(t, b.issuer)
	_, page = good.request("GET", "/login", nil)
	response, body := good.request("POST", "/login", url.Values{"csrf": {csrf(t, page)}, "login_key": {key}, "action": {"key_login"}})
	if response.StatusCode != 303 {
		t.Fatalf("key login: %d %s", response.StatusCode, body)
	}
	response, body = good.request("GET", "/api/v1/me", nil)
	if response.StatusCode != 200 || !strings.Contains(string(body), "key-login@example.test") {
		t.Fatalf("key session: %d %s", response.StatusCode, body)
	}

	// Key login succeeds without the dynamic code even when MFA is enabled.
	mfaUser, mfaKey, err := store.CreateIdentityWithLoginKey(ctx, "key-mfa@example.test", "Key MFA", "correct horse battery staple", "member")
	if err != nil {
		t.Fatal(err)
	}
	sessionToken, _, err := store.NewSession(ctx, mfaUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	session, err := store.Session(ctx, sessionToken)
	if err != nil {
		t.Fatal(err)
	}
	uri, err := store.BeginMFA(ctx, mfaUser.ID)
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
	if _, err = store.ConfirmMFA(ctx, mfaUser.ID, session.ID, code); err != nil {
		t.Fatal(err)
	}
	mfaBrowser := newBrowser(t, b.issuer)
	_, page = mfaBrowser.request("GET", "/login", nil)
	if strings.Contains(string(page), "key_mfa_code") {
		t.Fatal("key login form must not ask for a dynamic code")
	}
	response, body = mfaBrowser.request("POST", "/login", url.Values{"csrf": {csrf(t, page)}, "login_key": {mfaKey}, "action": {"key_login"}})
	if response.StatusCode != 303 {
		t.Fatalf("key login for MFA account: %d %s", response.StatusCode, body)
	}
	response, body = mfaBrowser.request("GET", "/api/v1/me", nil)
	if response.StatusCode != 200 || !strings.Contains(string(body), "key-mfa@example.test") {
		t.Fatalf("key login session for MFA account: %d %s", response.StatusCode, body)
	}
	issuerURL, _ := url.Parse(b.issuer)
	sessionCookie := ""
	for _, c := range mfaBrowser.http.Jar.Cookies(issuerURL) {
		if c.Name == "fastcas_session" {
			sessionCookie = c.Value
		}
	}
	if sessionCookie == "" {
		t.Fatal("key login did not set a session cookie")
	}
	var mfaAt *time.Time
	if err = store.DB.QueryRow(ctx, `SELECT mfa_at FROM browser_sessions WHERE token_hash=$1`, core.Hash(sessionCookie)).Scan(&mfaAt); err != nil {
		t.Fatal(err)
	}
	if mfaAt != nil {
		t.Fatal("key login session must not be marked MFA-verified")
	}
}

func TestLoginKeySelfAdminAndRegistrationHTTP(t *testing.T) {
	store, b := setup(t)
	ctx := context.Background()
	admin, _, err := store.CreateIdentityWithLoginKey(ctx, "key-admin@example.test", "Key Admin", "admin long enough password", "admin")
	if err != nil {
		t.Fatal(err)
	}
	user, userKey, err := store.CreateIdentityWithLoginKey(ctx, "key-member@example.test", "Key Member", "member long enough password", "member")
	if err != nil {
		t.Fatal(err)
	}
	adminToken, adminCSRF, err := store.NewSession(ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.DB.Exec(ctx, `UPDATE identities SET mfa_secret='\x01'::bytea WHERE id=$1`, admin.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.DB.Exec(ctx, `UPDATE browser_sessions SET mfa_at=now() WHERE identity_id=$1`, admin.ID); err != nil {
		t.Fatal(err)
	}
	memberToken, memberCSRF, err := store.NewSession(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path string, body any, session, origin, csrfValue string, expected int) []byte {
		t.Helper()
		var raw io.Reader
		if body != nil {
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			raw = bytes.NewReader(encoded)
		}
		req, err := http.NewRequest(method, b.issuer+path, raw)
		if err != nil {
			t.Fatal(err)
		}
		if session != "" {
			req.AddCookie(&http.Cookie{Name: "fastcas_session", Value: session})
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		req.Header.Set("X-CSRF-Token", csrfValue)
		response, err := b.http.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != expected {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, response.StatusCode, expected, data)
		}
		return data
	}

	var me struct {
		LoginKey core.LoginKeyStatus `json:"login_key"`
	}
	if err = json.Unmarshal(request("GET", "/api/v1/me", nil, memberToken, b.issuer, memberCSRF, 200), &me); err != nil || !me.LoginKey.Bound || me.LoginKey.Hint == "" {
		t.Fatalf("me login key status: %v %+v", err, me.LoginKey)
	}
	request("POST", "/api/v1/me/login-key/reset", map[string]any{}, memberToken, "https://attacker.test", memberCSRF, 403)
	request("POST", "/api/v1/me/login-key/reset", map[string]any{}, memberToken, b.issuer, "", 403)
	var issued core.IssuedLoginKey
	if err = json.Unmarshal(request("POST", "/api/v1/me/login-key/reset", map[string]any{}, memberToken, b.issuer, memberCSRF, 200), &issued); err != nil || !core.IsLoginKey(issued.LoginKey) || issued.LoginKey == userKey {
		t.Fatalf("self reset: %v %+v", err, issued)
	}
	if _, err = store.AuthenticateLoginKey(ctx, userKey, "http-key-peer-1"); !errors.Is(err, core.ErrUnauthorized) {
		t.Fatal("old key survived self reset")
	}
	if _, err = store.AuthenticateLoginKey(ctx, issued.LoginKey, "http-key-peer-2"); err != nil {
		t.Fatal(err)
	}
	request("POST", "/api/v1/me/login-key/revoke", map[string]any{}, memberToken, b.issuer, memberCSRF, 204)
	if err = json.Unmarshal(request("GET", "/api/v1/me/login-key", nil, memberToken, b.issuer, memberCSRF, 200), &me.LoginKey); err != nil || me.LoginKey.Bound {
		t.Fatalf("self revoke status: %v %+v", err, me.LoginKey)
	}

	userPath := "/api/v1/admin/identities/" + user.ID + "/login-key"
	if err = json.Unmarshal(request("GET", userPath, nil, adminToken, b.issuer, adminCSRF, 200), &me.LoginKey); err != nil || me.LoginKey.Bound {
		t.Fatalf("admin status after revoke: %v %+v", err, me.LoginKey)
	}
	if err = json.Unmarshal(request("POST", userPath+"/reset", map[string]any{}, adminToken, b.issuer, adminCSRF, 200), &issued); err != nil || !core.IsLoginKey(issued.LoginKey) {
		t.Fatalf("admin reset: %v %+v", err, issued)
	}
	if _, err = store.AuthenticateLoginKey(ctx, issued.LoginKey, "http-key-peer-3"); err != nil {
		t.Fatal(err)
	}
	request("POST", userPath+"/reset", map[string]any{}, memberToken, b.issuer, memberCSRF, 403)
	var listed []core.ManagedIdentity
	if err = json.Unmarshal(request("GET", "/api/v1/admin/identities", nil, adminToken, b.issuer, adminCSRF, 200), &listed); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range listed {
		if item.ID == user.ID {
			found = item.LoginKeyBound
		}
	}
	if !found {
		t.Fatal("user list did not report the bound login key")
	}
	request("POST", userPath+"/revoke", map[string]any{}, adminToken, b.issuer, adminCSRF, 204)
	if _, err = store.AuthenticateLoginKey(ctx, issued.LoginKey, "http-key-peer-4"); !errors.Is(err, core.ErrUnauthorized) {
		t.Fatal("admin-revoked key accepted")
	}

	// Backfill binds existing accounts without a key and skips unclaimed imports.
	legacy, err := store.CreateIdentity(ctx, "legacy-http@example.test", "Legacy HTTP", "legacy long password", "member")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.DB.Exec(ctx, `DELETE FROM login_keys WHERE identity_id IN ($1,$2)`, admin.ID, legacy.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.DB.Exec(ctx, `INSERT INTO identities(id,email,name,password_hash) VALUES('http-import','fr-http@fastresearch.invalid','旧账户','');
 INSERT INTO fastresearch_imports(local_account_id,identity_id,legacy_name) VALUES('http-local','http-import','旧账户');`); err != nil {
		t.Fatal(err)
	}
	var backfilled struct {
		LoginKeys []core.BackfilledLoginKey `json:"login_keys"`
	}
	if err = json.Unmarshal(request("POST", "/api/v1/admin/login-keys/backfill", map[string]any{}, adminToken, b.issuer, adminCSRF, 200), &backfilled); err != nil {
		t.Fatal(err)
	}
	if len(backfilled.LoginKeys) != 2 {
		t.Fatalf("unexpected backfill: %+v", backfilled.LoginKeys)
	}
	for _, item := range backfilled.LoginKeys {
		if item.Email == "fr-http@fastresearch.invalid" || !core.IsLoginKey(item.LoginKey) {
			t.Fatalf("invalid backfill item: %+v", item)
		}
		if _, err = store.AuthenticateLoginKey(ctx, item.LoginKey, "http-key-peer-"+item.IdentityID[4:]); err != nil {
			t.Fatalf("backfilled key rejected for %s: %v", item.Email, err)
		}
	}

	// Registration responses deliver the new account's login key once.
	invite, err := store.IssueCredential(ctx, admin.ID, "invite", "invited-http@example.test")
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]string{"token": invite, "name": "Invited HTTP", "password": "invited long password"})
	req, err := http.NewRequest("POST", b.issuer+"/api/v1/register", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", b.issuer)
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var redeemed map[string]any
	if err = json.NewDecoder(resp.Body).Decode(&redeemed); err != nil || resp.StatusCode != 200 {
		t.Fatalf("register: %d %v %v", resp.StatusCode, redeemed, err)
	}
	loginKey, _ := redeemed["login_key"].(string)
	if !core.IsLoginKey(loginKey) {
		t.Fatalf("register did not return a login key: %v", redeemed)
	}
	if _, err = store.AuthenticateLoginKey(ctx, loginKey, "http-key-peer-5"); err != nil {
		t.Fatal(err)
	}
}
