package api

import (
	"encoding/json"
	"net/http"
	"time"

	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
)

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if s.isLocked() {
		WriteError(w, r, http.StatusServiceUnavailable, "CloudVault was reset. Set it up again in the dashboard, then restart the service.")
		return
	}

	ip := auth.ClientIP(r)
	if wait := s.authMgr.LoginRetryAfter(ip); wait > 0 {
		if diag.IsVerboseDebug() {
			diag.LogDebug("AUTH", "Login rate-limited for %s (retry in %s) [request_id=%s]", ip, wait.Round(time.Second), RequestID(r))
		}
		WriteRateLimited(w, r, wait, "Too many failed sign-in attempts. Please wait 1 minute.")
		return
	}

	var req struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(w, r, maxLoginBodyBytes, &req); err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}

	releaseSlot, ok := s.authMgr.AcquireLoginSlot(ip)
	if !ok {
		WriteRateLimited(w, r, time.Second, "Too many concurrent sign-in attempts. Please wait a moment.")
		return
	}
	defer releaseSlot()

	masterPass := s.masterPassword()
	valid, err := s.authMgr.VerifyMasterPasswordContext(r.Context(), req.Password, masterPass)
	if err != nil {
		WriteError(w, r, http.StatusServiceUnavailable, "Sign-in request cancelled")
		return
	}
	if !valid {
		s.authMgr.RecordFailedLogin(ip)
		if diag.IsVerboseDebug() {
			diag.LogDebug("AUTH", "Login rejected (bad password) from %s [request_id=%s]", ip, RequestID(r))
		}
		WriteErrorCode(w, r, http.StatusUnauthorized, "Invalid master password", "bad_password")
		return
	}

	token, expiresAtMs := s.authMgr.CreateSessionToken(7*24*time.Hour, masterPass)

	secureCookie := r.TLS != nil
	if diag.IsVerboseDebug() {
		diag.LogDebug("AUTH", "Login succeeded for %s (tls=%v) [request_id=%s]", ip, secureCookie, RequestID(r))
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "cv_session",
		Value:    token,
		Path:     "/",
		MaxAge:   7 * 24 * 3600,
		HttpOnly: true,
		Secure:   secureCookie,
		SameSite: http.SameSiteLaxMode,
	})

	_ = json.NewEncoder(w).Encode(map[string]any{
		"success":    true,
		"token":      token,
		"expires_at": expiresAtMs,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if tok := auth.ExtractRequestToken(r); tok != "" {
		s.authMgr.RevokeToken(tok, s.masterPassword())
	}
	if diag.IsVerboseDebug() {
		diag.LogDebug("AUTH", "Logout completed for %s [request_id=%s]", auth.ClientIP(r), RequestID(r))
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "cv_session",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteLaxMode,
	})

	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"message": "Logged out successfully",
	})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	authRes, ok := authResultFromContext(r)
	if !ok {
		authRes = s.authMgr.AuthenticateRequestContext(r.Context(), r, s.masterPassword())
	}
	resp := map[string]any{"authenticated": true}
	if authRes.ExpiresAt > 0 {
		resp["expires_at"] = authRes.ExpiresAt
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	features := append([]string(nil), advertisedFeatures...)
	if s.storage.GetIgnoreOSJunk() {
		features = append(features, featureOSJunkFilter)
	}
	if s.idem.Persistent() {
		features = append(features, featureIdempotencyPersistent)
	}

	var vaultID string
	if x := s.storage.ItemIndex(); x != nil {
		vaultID = x.VaultID()
		features = append(features, featureItemIDs, featureOpsByID, featureFeedCatchup)
		if x.Durable() {
			features = append(features, featureItemIDsDurable)
		}
	}

	resp := map[string]any{
		"app":           "cloudvault",
		"status":        "ok",
		"version":       config.Version,
		"auth_required": true,
		"features":      features,
	}
	if config.Commit != "" {
		resp["commit"] = config.Commit
	}
	if vaultID != "" {
		resp["vault_id"] = vaultID
	}
	_ = json.NewEncoder(w).Encode(resp)
}
