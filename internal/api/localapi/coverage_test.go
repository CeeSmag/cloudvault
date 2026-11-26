package localapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom read") }
func (errReader) Close() error             { return nil }

func TestLocalAPI_OptionsErrorsAndTypes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	// TailscaleStatus.LoggedIn
	if (TailscaleStatus{}).LoggedIn() {
		t.Fatal("empty status should not be logged in")
	}
	if !(TailscaleStatus{Connected: true}).LoggedIn() {
		t.Fatal("Connected=true should be LoggedIn")
	}
	if !(TailscaleStatus{BackendState: "Running"}).LoggedIn() {
		t.Fatal("BackendState=Running should be LoggedIn")
	}

	// Nil receiver safety
	var nilClient *Client
	nilClient.CloseIdleConnections()

	// Custom HTTP client errors: deadline exceeded, generic transport error, body read error, 204 status, bad JSON
	cfg := config.Config{ListenAddr: "127.0.0.1:8080"}

	cTimeout := NewClient(WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, context.DeadlineExceeded
		}),
	}))
	if _, _, err := cTimeout.Call(context.Background(), cfg, http.MethodGet, "/api/system/settings", nil); err == nil || !strings.Contains(err.Error(), "in time") {
		t.Fatalf("timeout err = %v", err)
	}

	cGeneric := NewClient(WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("tls failure")
		}),
	}))
	if _, _, err := cGeneric.Call(context.Background(), cfg, http.MethodGet, "/api/system/settings", nil); err == nil || !strings.Contains(err.Error(), "tls failure") {
		t.Fatalf("generic err = %v", err)
	}

	// JSON encode error and bad method error
	if _, _, err := cGeneric.Call(context.Background(), cfg, http.MethodPost, "/x", make(chan int)); err == nil {
		t.Fatal("expected marshal error")
	}
	if _, _, err := cGeneric.Call(context.Background(), cfg, "BAD METHOD", "/x", nil); err == nil {
		t.Fatal("expected request build error")
	}

	// Body read failure
	cBadBody := NewClient(WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: errReader{}}, nil
		}),
	}))
	if _, _, err := cBadBody.Call(context.Background(), cfg, http.MethodGet, "/x", nil); err == nil {
		t.Fatal("expected body read error")
	}

	// Non-200 2xx status and bad JSON decode errors on typed getters
	var mode string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "204":
			w.WriteHeader(http.StatusNoContent)
		case "badjson":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("{not-json"))
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	t.Cleanup(srv.Close)
	srvCfg := config.Config{ListenAddr: strings.TrimPrefix(srv.URL, "http://")}
	c := NewClient(WithHTTPClient(srv.Client()))

	for _, m := range []string{"204", "badjson", "500"} {
		mode = m
		if _, err := c.GetSettings(context.Background(), srvCfg); err == nil {
			t.Errorf("GetSettings(%s) expected error", m)
		}
		if _, err := c.GetTailscale(context.Background(), srvCfg); err == nil {
			t.Errorf("GetTailscale(%s) expected error", m)
		}
		var dst map[string]any
		if err := c.GetDebugReport(context.Background(), srvCfg, &dst); err == nil {
			t.Errorf("GetDebugReport(%s) expected error", m)
		}
	}
	mode = "500"
	if _, err := c.UpdateTailscale(context.Background(), srvCfg, TailscaleUpdate{}); err == nil {
		t.Fatal("UpdateTailscale(500) expected error")
	}
	if err := c.TailscaleLogin(context.Background(), time.Second, srvCfg, TailscaleLoginRequest{Force: true}); err == nil {
		t.Fatal("TailscaleLogin(500) expected error")
	}
	_ = io.EOF
}
