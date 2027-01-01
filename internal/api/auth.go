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
		s.authMgr.RecordFailedPassword(ip)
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

	type loginResponse struct {
		Success   bool   `json:"success"`
		Token     string `json:"token"`
		ExpiresAt int64  `json:"expires_at"`
	}
	_ = json.NewEncoder(w).Encode(loginResponse{
		Success:   true,
		Token:     token,
		ExpiresAt: expiresAtMs,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if tok := auth.ExtractRequestToken(r); tok != "" {
		if err := s.authMgr.RevokeToken(tok, s.masterPassword()); err != nil {
			diag.LogWarn("AUTH", "A session was revoked, but the revocation could not be saved: after a restart the session is valid again until it expires: %v", err)
		}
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

	type logoutResponse struct {
		Success bool   `json:"success"`
		Message string `json:"message"`
	}
	_ = json.NewEncoder(w).Encode(logoutResponse{
		Success: true,
		Message: "Logged out successfully",
	})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	authRes, ok := authResultFromContext(r)
	if !ok {
		authRes = s.authMgr.AuthenticateRequestContext(r.Context(), r, s.masterPassword())
	}
	type sessionResponse struct {
		Authenticated bool  `json:"authenticated"`
		ExpiresAt     int64 `json:"expires_at,omitempty"`
	}
	_ = json.NewEncoder(w).Encode(sessionResponse{
		Authenticated: true,
		ExpiresAt:     authRes.ExpiresAt,
	})
}

type pingResponse struct {
	App          string   `json:"app"`
	Status       string   `json:"status"`
	Version      string   `json:"version"`
	Commit       string   `json:"commit,omitempty"`
	AuthRequired bool     `json:"auth_required"`
	VaultID      string   `json:"vault_id,omitempty"`
	Features     []string `json:"features"`
}

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	features := make([]string, len(advertisedFeatures), len(advertisedFeatures)+6)
	copy(features, advertisedFeatures)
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

	_ = json.NewEncoder(w).Encode(pingResponse{
		App:          "cloudvault",
		Status:       "ok",
		Version:      config.Version,
		Commit:       config.Commit,
		AuthRequired: true,
		VaultID:      vaultID,
		Features:     features,
	})
}
