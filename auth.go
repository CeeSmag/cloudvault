package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

var sessionSecret []byte

func initAuth() {
	sessionSecret = make([]byte, 32)
	if _, err := rand.Read(sessionSecret); err != nil {
		panic("Failed to generate secure random session secret: " + err.Error())
	}
}

func createSessionToken(duration time.Duration) string {
	expires := time.Now().Add(duration).Unix()
	msg := fmt.Sprintf("session:%d", expires)
	mac := hmac.New(sha256.New, sessionSecret)
	mac.Write([]byte(msg))
	sig := mac.Sum(nil)
	payload := fmt.Sprintf("%s|%x", msg, sig)
	return base64.URLEncoding.EncodeToString([]byte(payload))
}

func verifySessionToken(token string) bool {
	raw, err := base64.URLEncoding.DecodeString(token)
	if err != nil {
		return false
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 {
		return false
	}
	mac := hmac.New(sha256.New, sessionSecret)
	mac.Write([]byte(parts[0]))
	expectedSig := fmt.Sprintf("%x", mac.Sum(nil))
	if !hmac.Equal([]byte(parts[1]), []byte(expectedSig)) {
		return false
	}
	var expires int64
	if _, err := fmt.Sscanf(parts[0], "session:%d", &expires); err != nil {
		return false
	}
	return time.Now().Unix() <= expires
}

func handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid request payload", http.StatusBadRequest)
		return
	}
	if req.Password != masterPassword {
		http.Error(w, "Invalid password", http.StatusUnauthorized)
		return
	}

	token := createSessionToken(7 * 24 * time.Hour)
	http.SetCookie(w, &http.Cookie{
		Name:     "cv_session",
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   7 * 86400,
	})
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Authenticated successfully",
	})
}

func handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     "cv_session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	})
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Logged out successfully",
	})
}

func authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !hasValidSession(r) {
			http.Error(w, "Unauthorized: authentication required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// hasValidSession checks if the incoming HTTP request carries a verified session cookie.
func hasValidSession(r *http.Request) bool {
	cookie, err := r.Cookie("cv_session")
	return err == nil && verifySessionToken(cookie.Value)
}

