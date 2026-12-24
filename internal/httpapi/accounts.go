package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/FastR-D/FastCAS/internal/core"
	"github.com/go-chi/chi/v5"
	"github.com/zitadel/oidc/v3/pkg/oidc"
)

func (s *Server) accountRoutes(r chi.Router) {
	r.Post("/api/v1/register", s.redeemInvite)
	r.Post("/api/v1/claim", s.redeemClaim)
	r.Post("/api/v1/recover", s.redeemRecovery)
	r.Post("/api/v1/recover-mfa", s.redeemMFAReset)
	r.Post("/api/v1/me/mfa/enroll", s.enrollMFA)
	r.Post("/api/v1/me/mfa/confirm", s.confirmMFA)
	r.Post("/api/v1/me/mfa/verify", s.verifySessionMFA)
	r.Post("/api/v1/me/mfa/recovery-codes", s.rotateMFARecoveryCodes)
	r.Post("/api/v1/me/reauthenticate", s.reauthenticate)
	r.Post("/api/v1/me/password", s.changePassword)
	r.Post("/api/v1/me/github", s.githubBind)
	r.Get("/api/v1/me/links", s.myLinks)
	r.Post("/api/v1/me/links/{id}/revoke", s.myRevoke)
	r.Get("/api/v1/me/login-key", s.myLoginKey)
	r.Post("/api/v1/me/login-key/reset", s.resetMyLoginKey)
	r.Post("/api/v1/me/login-key/revoke", s.revokeMyLoginKey)
	r.Get("/api/v1/me/device-installations", s.myDeviceInstallations)
	r.Post("/api/v1/me/device-installations/{id}/revoke", s.revokeMyDeviceInstallation)
	r.Post("/api/v1/device-installations", s.registerDeviceInstallation)
	r.Get("/api/v1/device-installations/{id}", s.deviceInstallationStatus)
	r.Post("/api/v1/device-installations/{id}/revoke", s.revokeDeviceInstallation)
	r.Get("/api/v1/me/sessions", s.mySessions)
	r.Post("/api/v1/me/sessions/{id}/revoke", s.revokeSession)
	r.Post("/api/v1/me/logout-all", s.logoutAll)
	r.Get("/api/v1/me/delegations", s.delegations)
	r.Post("/api/v1/me/delegations", s.setDelegation)
	r.Get("/api/v1/admin/identities", s.identities)
	r.Post("/api/v1/admin/identities/{id}", s.updateIdentity)
	r.Post("/api/v1/admin/identities/{id}/delete", s.deleteIdentity)
	r.Post("/api/v1/admin/identities/{id}/status", s.identityStatus)
	r.Get("/api/v1/admin/identities/{id}/login-key", s.identityLoginKey)
	r.Post("/api/v1/admin/identities/{id}/login-key/reset", s.resetIdentityLoginKey)
	r.Post("/api/v1/admin/identities/{id}/login-key/revoke", s.revokeIdentityLoginKey)
	r.Post("/api/v1/admin/login-keys/backfill", s.backfillLoginKeys)
	r.Post("/api/v1/admin/credentials", s.issueCredential)
	r.Get("/api/v1/admin/applications", s.applications)
	r.Post("/api/v1/admin/applications", s.createApplication)
	r.Post("/api/v1/admin/applications/{id}/callbacks", s.updateApplicationCallbacks)
	r.Post("/api/v1/admin/applications/{id}/capabilities", s.updateApplicationCapabilities)
	r.Get("/api/v1/admin/exchange-policies", s.exchangePolicies)
	r.Post("/api/v1/admin/exchange-policies", s.setExchangePolicy)
	r.Post("/api/v1/admin/applications/{id}/rotate-secret", s.rotateApplicationSecret)
	r.Get("/api/v1/admin/service-accounts", s.serviceAccounts)
	r.Post("/api/v1/admin/service-accounts", s.createServiceAccount)
	r.Post("/api/v1/admin/service-accounts/{id}/status", s.serviceAccountStatus)
	r.Post("/api/v1/admin/service-accounts/{id}/rotate-secret", s.rotateServiceAccountSecret)
	r.Get("/api/v1/admin/audit-events", s.audits)
	r.Get("/api/v1/admin/outbox", s.outboxStatus)
	r.Get("/api/v1/admin/outbox/{id}/attempts", s.outboxAttempts)
	r.Post("/api/v1/admin/outbox/{id}/retry", s.retryOutbox)
}
func (s *Server) authenticated(w http.ResponseWriter, r *http.Request, admin bool) (*core.BrowserSession, bool) {
	token := cookie(r, "fastcas_session")
	session, err := s.Store.Session(r.Context(), token)
	if err != nil {
		failure(w, err)
		return nil, false
	}
	if r.Method != "GET" && (!s.originOK(r) || s.Store.CheckCSRF(r.Context(), token, r.Header.Get("X-CSRF-Token")) != nil) {
		failure(w, core.ErrForbidden)
		return nil, false
	}
	if admin {
		user, err := s.Store.Identity(r.Context(), session.IdentityID)
		if err != nil {
			failure(w, err)
			return nil, false
		}
		if user.Role != "admin" {
			failure(w, core.ErrForbidden)
			return nil, false
		}
		if err = s.Store.RequireAdmin(r.Context(), session); err != nil {
			if !errors.Is(err, core.ErrForbidden) {
				failure(w, err)
			} else {
				problem(w, 403, "admin_mfa_required", "请输入授权码以继续")
			}
			return nil, false
		}
	}
	return session, true
}
func (s *Server) enrollMFA(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	if time.Since(session.AuthenticatedAt) > 5*time.Minute {
		problem(w, 401, "reauthentication_required", "请输入授权码以继续")
		return
	}
	uri, err := s.Store.BeginMFA(r.Context(), session.IdentityID)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, map[string]string{"otpauth_uri": uri})
}
func (s *Server) confirmMFA(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	var input struct {
		Code string `json:"code"`
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	if time.Since(session.AuthenticatedAt) > 5*time.Minute {
		problem(w, 401, "reauthentication_required", "请输入授权码以继续")
		return
	}
	codes, err := s.Store.ConfirmMFA(r.Context(), session.IdentityID, session.ID, input.Code)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, map[string]any{"recovery_codes": codes})
}
func (s *Server) rotateMFARecoveryCodes(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	if err := s.Store.RequireRecentAccountAuth(r.Context(), session.IdentityID, session.ID); err != nil {
		if errors.Is(err, core.ErrUnauthorized) {
			problem(w, 401, "reauthentication_required", "请输入授权码以继续")
		} else {
			failure(w, err)
		}
		return
	}
	codes, err := s.Store.RotateMFARecoveryCodes(r.Context(), session.IdentityID, session.ID)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, map[string]any{"recovery_codes": codes})
}
func (s *Server) verifySessionMFA(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	var input struct {
		Code string `json:"code"`
	}
	if decode(r, &input) != nil || len(strings.TrimSpace(input.Code)) == 0 || len(input.Code) > 128 {
		problem(w, 400, "invalid_mfa_code", "请输入有效的授权码")
		return
	}
	enabled, err := s.Store.MFAEnabled(r.Context(), session.IdentityID)
	if err != nil {
		failure(w, err)
		return
	}
	if !enabled {
		problem(w, 409, "mfa_setup_required", "请先设置认证器")
		return
	}
	if err = s.Store.StepUpMFA(r.Context(), session.IdentityID, session.ID, strings.TrimSpace(input.Code)); err != nil {
		if errors.Is(err, core.ErrUnauthorized) {
			problem(w, 401, "invalid_mfa_code", "授权码无效或已使用，请重试")
		} else {
			failure(w, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) reauthenticate(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	var input struct {
		Password string `json:"password"`
		Code     string `json:"code"`
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	u, err := s.Store.Identity(r.Context(), session.IdentityID)
	if err != nil {
		failure(w, err)
		return
	}
	if _, err = s.Store.Authenticate(r.Context(), u.Email, input.Password, s.peer(r)); err != nil {
		failure(w, err)
		return
	}
	enabled, err := s.Store.MFAEnabled(r.Context(), u.ID)
	if err != nil {
		failure(w, err)
		return
	}
	if enabled {
		if err = s.Store.VerifyMFA(r.Context(), u.ID, input.Code); err != nil {
			failure(w, err)
			return
		}
		if err = s.Store.MarkMFA(r.Context(), u.ID, session.ID); err != nil {
			failure(w, err)
			return
		}
	}
	_, err = s.Store.DB.Exec(r.Context(), `UPDATE browser_sessions SET authenticated_at=now() WHERE id=$1`, session.ID)
	if err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	var input struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
		Code            string `json:"code"`
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	if err := s.Store.ChangePassword(r.Context(), session.IdentityID, session.ID, input.CurrentPassword, input.NewPassword, input.Code, s.peer(r)); err != nil {
		failure(w, err)
		return
	}
	s.setCookie(w, "fastcas_session", "", -1)
	s.setCookie(w, "fastcas_csrf", "", -1)
	w.WriteHeader(204)
}
func (s *Server) redeemInvite(w http.ResponseWriter, r *http.Request)   { s.redeem(w, r, "invite") }
func (s *Server) redeemClaim(w http.ResponseWriter, r *http.Request)    { s.redeem(w, r, "claim") }
func (s *Server) redeemRecovery(w http.ResponseWriter, r *http.Request) { s.redeem(w, r, "recovery") }
func (s *Server) redeemMFAReset(w http.ResponseWriter, r *http.Request) {
	if !s.originOK(r) {
		failure(w, core.ErrForbidden)
		return
	}
	allowed, err := s.Store.Allow(r.Context(), "redeem:"+s.peer(r), 10, 5*time.Minute)
	if err != nil {
		failure(w, err)
		return
	}
	if !allowed {
		w.Header().Set("Retry-After", "300")
		problem(w, 429, "rate_limited", "Too many attempts; try again after the rate-limit window")
		return
	}
	var input struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	if err = s.Store.RedeemMFAReset(r.Context(), input.Token, input.Password, s.peer(r)); err != nil {
		failure(w, err)
		return
	}
	send(w, 200, map[string]bool{"login_required": true})
}
func (s *Server) redeem(w http.ResponseWriter, r *http.Request, kind string) {
	if !s.originOK(r) {
		failure(w, core.ErrForbidden)
		return
	}
	allowed, err := s.Store.Allow(r.Context(), "redeem:"+s.peer(r), 10, 5*time.Minute)
	if err != nil {
		failure(w, err)
		return
	}
	if !allowed {
		w.Header().Set("Retry-After", "300")
		problem(w, 429, "rate_limited", "Too many attempts; try again after the rate-limit window")
		return
	}
	var input struct {
		Token        string `json:"token"`
		AccountToken string `json:"account_token"`
		Email        string `json:"email"`
		Name         string `json:"name"`
		Password     string `json:"password"`
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	var user *core.Identity
	var loginKey string
	token := strings.TrimSpace(input.Token)
	switch {
	case kind == "claim":
		user, loginKey, err = s.Store.RedeemClaimWithLoginKey(r.Context(), token, input.AccountToken, input.Name, input.Password)
		if errors.Is(err, core.ErrConflict) {
			problem(w, 409, "claim_email_unavailable", "登录邮箱已被占用，请联系管理员重新签发邀请码")
			return
		}
	case kind == "invite" && core.IsReusableInvite(token):
		user, loginKey, err = s.Store.RedeemReusableRegistrationWithLoginKey(r.Context(), token, input.Email, input.Name, input.Password)
		if errors.Is(err, core.ErrConflict) {
			problem(w, 409, "invite_email_unavailable", "登录邮箱已被占用")
			return
		}
	default:
		user, loginKey, err = s.Store.RedeemCredentialWithLoginKey(r.Context(), kind, input.Token, input.Name, input.Password)
	}
	if err != nil {
		failure(w, err)
		return
	}
	result := map[string]any{"user": user, "login_required": true}
	if loginKey != "" {
		result["login_key"] = loginKey
	}
	send(w, 200, result)
}
func (s *Server) myLinks(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	rows, err := s.Store.DB.Query(r.Context(), `SELECT id,client_id,local_ref,subject,state,version,verified_at FROM account_links WHERE subject=$1 ORDER BY verified_at DESC LIMIT 200`, session.IdentityID)
	if err != nil {
		failure(w, err)
		return
	}
	defer rows.Close()
	items := []core.AccountLink{}
	for rows.Next() {
		var l core.AccountLink
		if err = rows.Scan(&l.ID, &l.ClientID, &l.LocalRef, &l.Subject, &l.State, &l.Version, &l.VerifiedAt); err != nil {
			failure(w, err)
			return
		}
		items = append(items, l)
	}
	if err = rows.Err(); err != nil {
		failure(w, err)
		return
	}
	send(w, 200, items)
}
func (s *Server) myRevoke(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	if time.Since(session.AuthenticatedAt) > 5*time.Minute {
		problem(w, 401, "reauthentication_required", "请输入授权码以继续")
		return
	}
	var client string
	err := s.Store.DB.QueryRow(r.Context(), `SELECT client_id FROM account_links WHERE id=$1 AND subject=$2`, chi.URLParam(r, "id"), session.IdentityID).Scan(&client)
	if err != nil {
		failure(w, core.ErrForbidden)
		return
	}
	var input struct {
		Version int64 `json:"version"`
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	link, err := s.Store.RevokeLink(r.Context(), client, chi.URLParam(r, "id"), input.Version)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, link)
}
func (s *Server) mySessions(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	rows, err := s.Store.DB.Query(r.Context(), `SELECT id,identity_id,authenticated_at,expires_at FROM browser_sessions WHERE identity_id=$1 AND revoked_at IS NULL AND expires_at>now() ORDER BY authenticated_at DESC LIMIT 100`, session.IdentityID)
	if err != nil {
		failure(w, err)
		return
	}
	defer rows.Close()
	list := []core.BrowserSession{}
	for rows.Next() {
		var item core.BrowserSession
		if err = rows.Scan(&item.ID, &item.IdentityID, &item.AuthenticatedAt, &item.ExpiresAt); err != nil {
			failure(w, err)
			return
		}
		list = append(list, item)
	}
	if err = rows.Err(); err != nil {
		failure(w, err)
		return
	}
	send(w, 200, list)
}
func (s *Server) revokeSession(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	target := chi.URLParam(r, "id")
	err := s.Store.LogoutSession(r.Context(), session.IdentityID, target)
	if err != nil {
		failure(w, err)
		return
	}
	if target == session.ID {
		for _, name := range []string{"fastcas_session", "fastcas_csrf", "fastcas_form", "fastcas_device_form"} {
			s.setCookie(w, name, "", -1)
		}
	}
	w.WriteHeader(204)
}
func (s *Server) logoutAll(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	if err := s.Store.LogoutAll(r.Context(), session.IdentityID); err != nil {
		failure(w, err)
		return
	}
	for _, name := range []string{"fastcas_session", "fastcas_csrf", "fastcas_form", "fastcas_device_form"} {
		s.setCookie(w, name, "", -1)
	}
	w.WriteHeader(204)
}
func (s *Server) identities(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticated(w, r, true); !ok {
		return
	}
	rows, err := s.Store.DB.Query(r.Context(), `SELECT id,email,name,role,status,email_verified,created_at,mfa_secret IS NOT NULL,
	 EXISTS(SELECT 1 FROM fastresearch_imports WHERE identity_id=identities.id AND claimed_at IS NULL),
	 EXISTS(SELECT 1 FROM login_keys WHERE identity_id=identities.id AND revoked_at IS NULL)
	 FROM identities WHERE id>$1 AND deleted_at IS NULL ORDER BY id LIMIT 100`, r.URL.Query().Get("after"))
	if err != nil {
		failure(w, err)
		return
	}
	defer rows.Close()
	list := []core.ManagedIdentity{}
	for rows.Next() {
		var i core.ManagedIdentity
		if err = rows.Scan(&i.ID, &i.Email, &i.Name, &i.Role, &i.Status, &i.EmailVerified, &i.CreatedAt, &i.MFAEnabled, &i.ClaimPending, &i.LoginKeyBound); err != nil {
			failure(w, err)
			return
		}
		list = append(list, i)
	}
	if err = rows.Err(); err != nil {
		failure(w, err)
		return
	}
	send(w, 200, list)
}
func (s *Server) updateIdentity(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	var input struct {
		Name  string `json:"name"`
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	if decode(r, &input) != nil {
		problem(w, 400, "invalid_user", "请填写有效的姓名、邮箱和角色")
		return
	}
	user, err := s.Store.UpdateIdentity(r.Context(), session.IdentityID, chi.URLParam(r, "id"), input.Email, input.Name, input.Role)
	if err != nil {
		if err == core.ErrConflict {
			problem(w, 409, "user_conflict", "邮箱已被占用，或该操作会移除最后一名管理员")
			return
		}
		if err == core.ErrForbidden {
			problem(w, 403, "user_update_forbidden", "用户不存在、资料无效，或正在更改自己的角色")
			return
		}
		failure(w, err)
		return
	}
	send(w, 200, user)
}
func (s *Server) deleteIdentity(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	if err := s.Store.DeleteIdentity(r.Context(), session.IdentityID, chi.URLParam(r, "id")); err != nil {
		if err == core.ErrConflict {
			problem(w, 409, "last_administrator", "不能删除最后一名可用管理员")
			return
		}
		if err == core.ErrForbidden {
			problem(w, 403, "user_delete_forbidden", "不能删除当前账号或已删除的用户")
			return
		}
		failure(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) identityStatus(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	var input struct {
		Status string `json:"status"`
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	if err := s.Store.SetIdentityStatus(r.Context(), session.IdentityID, chi.URLParam(r, "id"), input.Status); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) issueCredential(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	var input struct {
		Kind        string `json:"kind"`
		Email       string `json:"email"`
		TargetEmail string `json:"target_email"`
		core.ReusableInviteOptions
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	var raw string
	var err error
	switch input.Kind {
	case "reusable_invite":
		raw, err = s.Store.IssueReusableInvite(r.Context(), session.IdentityID, input.ReusableInviteOptions)
	case "claim", "claim_proof":
		raw, err = s.Store.IssueClaim(r.Context(), session.IdentityID, input.TargetEmail, input.Email, input.Kind == "claim_proof")
		if errors.Is(err, core.ErrForbidden) {
			problem(w, 403, "claim_target_unavailable", "请填写可认领的 FastResearch 账户和有效的登录邮箱")
			return
		}
		if errors.Is(err, core.ErrConflict) {
			problem(w, 409, "claim_email_unavailable", "登录邮箱已被占用")
			return
		}
	default:
		raw, err = s.Store.IssueCredential(r.Context(), session.IdentityID, input.Kind, input.Email)
	}
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 201, map[string]string{"token": raw, "delivery": "Share privately with the intended recipients. This token is shown only once."})
}
func (s *Server) applications(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticated(w, r, true); !ok {
		return
	}
	rows, err := s.Store.DB.Query(r.Context(), `SELECT config FROM applications WHERE id>$1 ORDER BY id LIMIT 100`, r.URL.Query().Get("after"))
	if err != nil {
		failure(w, err)
		return
	}
	defer rows.Close()
	list := []json.RawMessage{}
	for rows.Next() {
		var data []byte
		if err = rows.Scan(&data); err != nil {
			failure(w, err)
			return
		}
		list = append(list, json.RawMessage(data))
	}
	if err = rows.Err(); err != nil {
		failure(w, err)
		return
	}
	send(w, 200, list)
}
func (s *Server) createApplication(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	var c core.Client
	if decode(r, &c) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	secret := ""
	if !c.Public {
		secret = core.RandomToken()
	}
	if err := s.Store.RegisterClientAs(r.Context(), session.IdentityID, c, secret); err != nil {
		failure(w, err)
		return
	}
	send(w, 201, map[string]any{"client": c, "client_secret": secret})
}
func (s *Server) serviceAccounts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticated(w, r, true); !ok {
		return
	}
	items, err := s.Store.ServiceAccounts(r.Context(), r.URL.Query().Get("after"))
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, items)
}
func (s *Server) createServiceAccount(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	var input struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Scopes      []string `json:"scopes"`
		Resources   []string `json:"resources"`
		Development bool     `json:"development"`
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	secret, err := s.Store.CreateServiceAccountAs(r.Context(), session.IdentityID, input.ID, input.Name, input.Scopes, input.Resources, input.Development)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 201, map[string]any{"id": input.ID, "client_secret": secret})
}
func (s *Server) serviceAccountStatus(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	var input struct {
		Active *bool `json:"active"`
	}
	if decode(r, &input) != nil || input.Active == nil {
		failure(w, core.ErrForbidden)
		return
	}
	secret, err := s.Store.SetServiceAccountActiveAs(r.Context(), session.IdentityID, chi.URLParam(r, "id"), *input.Active)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, map[string]any{"active": *input.Active, "client_secret": secret})
}
func (s *Server) rotateServiceAccountSecret(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	var input struct {
		GraceSeconds *int `json:"grace_seconds"`
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	seconds := 600
	if input.GraceSeconds != nil {
		seconds = *input.GraceSeconds
	}
	if seconds < 0 || seconds > 3600 {
		failure(w, core.ErrForbidden)
		return
	}
	secret, err := s.Store.RotateServiceAccountSecretAs(r.Context(), session.IdentityID, chi.URLParam(r, "id"), time.Duration(seconds)*time.Second)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, map[string]any{"client_secret": secret, "previous_valid_until_seconds": seconds})
}
func (s *Server) updateApplicationCallbacks(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	var input struct {
		EventsURL      string `json:"events_uri"`
		BackchannelURL string `json:"backchannel_logout_uri"`
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	client, err := s.Store.UpdateClientCallbacksAs(r.Context(), session.IdentityID, chi.URLParam(r, "id"), input.EventsURL, input.BackchannelURL)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, client)
}
func (s *Server) updateApplicationCapabilities(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	var input struct {
		Grants    []oidc.GrantType `json:"grant_types"`
		Scopes    []string         `json:"scopes"`
		Resources []string         `json:"resources"`
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	client, err := s.Store.UpdateClientCapabilitiesAs(r.Context(), session.IdentityID, chi.URLParam(r, "id"), input.Grants, input.Scopes, input.Resources)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, client)
}

type exchangeChange struct {
	Caller   string `json:"caller_client"`
	Target   string `json:"target_client"`
	Resource string `json:"resource"`
	Scope    string `json:"scope"`
	Active   bool   `json:"active"`
}

func (s *Server) exchangePolicies(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticated(w, r, true); !ok {
		return
	}
	items, err := s.Store.ExchangePolicies(r.Context())
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, items)
}
func (s *Server) setExchangePolicy(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	var input exchangeChange
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	if err := s.Store.SetExchangePolicy(r.Context(), session.IdentityID, input.Caller, input.Target, input.Resource, input.Scope, input.Active); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) delegations(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	items, err := s.Store.ExchangeOptionsFor(r.Context(), session.IdentityID)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, items)
}
func (s *Server) setDelegation(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	var input exchangeChange
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	if err := s.Store.SetExchangeConsent(r.Context(), session.IdentityID, input.Caller, input.Target, input.Resource, input.Scope, input.Active); err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) audits(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticated(w, r, true); !ok {
		return
	}
	var before int64
	if raw := r.URL.Query().Get("before"); raw != "" {
		var err error
		before, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || before <= 0 {
			failure(w, core.ErrForbidden)
			return
		}
	}
	query := r.URL.Query()
	action, actor, target := strings.TrimSpace(query.Get("action")), strings.TrimSpace(query.Get("actor")), strings.TrimSpace(query.Get("target"))
	if len(action) > 200 || len(actor) > 200 || len(target) > 200 {
		failure(w, core.ErrForbidden)
		return
	}
	var since, until *time.Time
	for key, destination := range map[string]**time.Time{"since": &since, "until": &until} {
		if raw := query.Get(key); raw != "" {
			value, err := time.Parse(time.RFC3339Nano, raw)
			if err != nil {
				failure(w, core.ErrForbidden)
				return
			}
			*destination = &value
		}
	}
	if since != nil && until != nil && !since.Before(*until) {
		failure(w, core.ErrForbidden)
		return
	}
	// Include only selected predicates so PostgreSQL can use the matching page
	// index even when pgx switches to a cached generic plan. Values stay bound.
	conditions, arguments := []string{"true"}, []any{}
	add := func(column, operator string, value any) {
		arguments = append(arguments, value)
		conditions = append(conditions, column+operator+"$"+strconv.Itoa(len(arguments)))
	}
	if before > 0 {
		add("id", "<", before)
	}
	if action != "" {
		add("action", "=", action)
	}
	if actor != "" {
		add("actor", "=", actor)
	}
	if target != "" {
		add("target", "=", target)
	}
	if since != nil {
		add("created_at", ">=", *since)
	}
	if until != nil {
		add("created_at", "<", *until)
	}
	rows, err := s.Store.DB.Query(r.Context(), `SELECT id,actor,action,target,created_at,request_id,result FROM audit_events WHERE `+strings.Join(conditions, " AND ")+` ORDER BY id DESC LIMIT 100`, arguments...)
	if err != nil {
		failure(w, err)
		return
	}
	defer rows.Close()
	type Event struct {
		ID        int64     `json:"id"`
		Actor     string    `json:"actor"`
		Action    string    `json:"action"`
		Target    string    `json:"target"`
		CreatedAt time.Time `json:"created_at"`
		RequestID string    `json:"request_id"`
		Result    string    `json:"result"`
	}
	list := []Event{}
	for rows.Next() {
		var e Event
		if err = rows.Scan(&e.ID, &e.Actor, &e.Action, &e.Target, &e.CreatedAt, &e.RequestID, &e.Result); err != nil {
			failure(w, err)
			return
		}
		list = append(list, e)
	}
	if err = rows.Err(); err != nil {
		failure(w, err)
		return
	}
	send(w, 200, list)
}

func (s *Server) rotateApplicationSecret(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	var input struct {
		GraceSeconds *int `json:"grace_seconds"`
	}
	if decode(r, &input) != nil {
		failure(w, core.ErrForbidden)
		return
	}
	seconds := 600
	if input.GraceSeconds != nil {
		seconds = *input.GraceSeconds
	}
	if seconds < 0 || seconds > 3600 {
		failure(w, core.ErrForbidden)
		return
	}
	secret, err := s.Store.RotateClientSecretAs(r.Context(), session.IdentityID, chi.URLParam(r, "id"), time.Duration(seconds)*time.Second)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, map[string]any{"client_secret": secret, "previous_valid_until_seconds": seconds})
}
