package tailscale

import "testing"

func TestLoginMethodText(t *testing.T) {
	cases := []struct {
		method string
		hasKey bool
		want   string
	}{
		{"auth_key", true, "Auth key"},
		{"interactive", false, "QR code / web link"},
		{"web_link", false, "Web link (opened from the dashboard)"},
		{"", true, "Not recorded (logged in before CloudVault recorded this; an auth key is saved)"},
		{"", false, "Not recorded (logged in before CloudVault recorded this)"},
	}
	for _, tc := range cases {
		if got := loginMethodText(tc.method, tc.hasKey); got != tc.want {
			t.Errorf("loginMethodText(%q, %v) = %q, want %q", tc.method, tc.hasKey, got, tc.want)
		}
	}
}

func TestServiceStatusLoggedIn(t *testing.T) {
	if (ServiceStatus{}).LoggedIn() {
		t.Errorf("zero ServiceStatus should not be logged in")
	}
	if !(ServiceStatus{BackendState: StateRunning}).LoggedIn() {
		t.Errorf("StateRunning ServiceStatus should be logged in")
	}
	if !(ServiceStatus{Connected: true}).LoggedIn() {
		t.Errorf("legacy Connected ServiceStatus should be logged in")
	}
	if (ServiceStatus{BackendState: StateNeedsLogin, Connected: true}).LoggedIn() {
		t.Errorf("NeedsLogin ServiceStatus should not be logged in")
	}
}
