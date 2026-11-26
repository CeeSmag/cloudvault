package auth

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func BenchmarkCreateSessionToken(b *testing.B) {
	mgr := NewManager()
	mgr.SetSecret([]byte("01234567890123456789012345678901"))
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_, _ = mgr.CreateSessionToken(7*24*time.Hour, "test-password")
	}
}

func BenchmarkCheckSessionToken(b *testing.B) {
	mgr := NewManager()
	mgr.SetSecret([]byte("01234567890123456789012345678901"))
	tok, _ := mgr.CreateSessionToken(7*24*time.Hour, "test-password")
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		status, _ := mgr.CheckSessionToken(tok, "test-password")
		if status != TokenValid {
			b.Fatalf("unexpected token status: %v", status)
		}
	}
}

func BenchmarkAuthenticateRequestBearer(b *testing.B) {
	mgr := NewManager()
	mgr.SetSecret([]byte("01234567890123456789012345678901"))
	tok, _ := mgr.CreateSessionToken(7*24*time.Hour, "test-password")
	req := httptest.NewRequest(http.MethodGet, "/api/fs/list", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res := mgr.AuthenticateRequest(req, "test-password")
		if res.Status != StatusValid {
			b.Fatalf("unexpected auth status: %v", res.Status)
		}
	}
}
