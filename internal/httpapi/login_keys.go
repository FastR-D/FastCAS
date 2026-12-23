package httpapi

import (
	"errors"
	"net/http"

	"github.com/FastR-D/FastCAS/internal/core"
	"github.com/go-chi/chi/v5"
)

func (s *Server) myLoginKey(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	status, err := s.Store.LoginKeyStatus(r.Context(), session.IdentityID)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, status)
}

func (s *Server) resetMyLoginKey(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	issued, err := s.Store.ResetMyLoginKey(r.Context(), session.IdentityID, session.ID)
	if err != nil {
		if errors.Is(err, core.ErrUnauthorized) {
			problem(w, 401, "reauthentication_required", "请输入授权码以继续")
			return
		}
		failure(w, err)
		return
	}
	send(w, 200, issued)
}

func (s *Server) revokeMyLoginKey(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, false)
	if !ok {
		return
	}
	if err := s.Store.RevokeMyLoginKey(r.Context(), session.IdentityID, session.ID); err != nil {
		if errors.Is(err, core.ErrUnauthorized) {
			problem(w, 401, "reauthentication_required", "请输入授权码以继续")
			return
		}
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) identityLoginKey(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.authenticated(w, r, true); !ok {
		return
	}
	status, err := s.Store.LoginKeyStatus(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, status)
}

func (s *Server) resetIdentityLoginKey(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	issued, err := s.Store.ResetLoginKey(r.Context(), session.IdentityID, chi.URLParam(r, "id"))
	if err != nil {
		if errors.Is(err, core.ErrForbidden) {
			problem(w, 403, "login_key_unavailable", "该用户当前无法绑定登录密钥（已停用、已删除或等待认领）")
			return
		}
		failure(w, err)
		return
	}
	send(w, 200, issued)
}

func (s *Server) revokeIdentityLoginKey(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	if err := s.Store.RevokeLoginKey(r.Context(), session.IdentityID, chi.URLParam(r, "id")); err != nil {
		if errors.Is(err, core.ErrForbidden) {
			problem(w, 403, "login_key_unavailable", "用户不存在或已删除")
			return
		}
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) backfillLoginKeys(w http.ResponseWriter, r *http.Request) {
	session, ok := s.authenticated(w, r, true)
	if !ok {
		return
	}
	items, err := s.Store.BackfillLoginKeys(r.Context(), session.IdentityID)
	if err != nil {
		failure(w, err)
		return
	}
	send(w, 200, map[string]any{"login_keys": items})
}
