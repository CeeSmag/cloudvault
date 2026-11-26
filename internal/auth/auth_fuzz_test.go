package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func FuzzCheckSessionToken(f *testing.F) {
	mgr := NewManager()
	mgr.SetSecret([]byte("01234567890123456789012345678901"))

	// Seed with a structurally valid token signed under a DIFFERENT secret so
	// no input should ever validate against mgr's secret.
	other := NewManager()
	other.SetSecret([]byte("99999999999999999999999999999999"))
	foreignTok, _ := other.CreateSessionToken(time.Hour, "test-password")

	f.Add("")
	f.Add("not-base64!!!")
	f.Add(foreignTok)
	f.Add("c2Vzc2lvbjoxMjM0fGFiY2Q=")
	f.Add("c2Vzc2lvbjo6MTIzNHxhYmNk")
	f.Add("c2Vzc2lvbjp6eno6MTIzNHxhYmNk")

	f.Fuzz(func(t *testing.T, candidate string) {
		// Must never panic or forge a valid signature on arbitrary input.
		status, _ := mgr.CheckSessionToken(candidate, "test-password")
		if status == TokenValid {
			t.Fatalf("unexpectedly validated forged token %q", candidate)
		}

		// AuthenticateToken and LooksLikeSessionToken must remain panic-free.
		_ = LooksLikeSessionToken(candidate)
		res := mgr.AuthenticateToken(candidate, "test-password")
		if res.Status == StatusValid {
			t.Fatalf("AuthenticateToken accepted forged token %q", candidate)
		}

		// Request header/cookie parsing must never panic.
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set("Authorization", "Bearer "+candidate)
		_ = ExtractRequestToken(req)
		_ = ExtractHeaderCredential(req)
		_ = mgr.AuthenticateRequest(req, "test-password")
	})
}
