package rows

import (
	"strings"
	"testing"
)

func TestPlain(t *testing.T) {
	names := []string{Password, Folder, Start, Boot, Listen, Firewall, Login, Restart, Webapp, Update, Diagnostics}
	for _, n := range names {
		got := Plain("First: " + n + ". Then: " + n)
		first, then, ok := strings.Cut(strings.TrimPrefix(got, "First: "), ". Then: ")
		if !ok || first == "" || first != then || strings.Contains(got, "{") {
			t.Errorf("%s says %q", n, got)
		}
	}
	if len(IDs()) != len(names) {
		t.Errorf("%d rows have words of their own, and %d have a name", len(IDs()), len(names))
	}
	if got := Plain("{a: 1} stays"); got != "{a: 1} stays" {
		t.Errorf("%q", got)
	}
}

func TestNamed(t *testing.T) {
	got := Named("Now "+Restart+", or "+Start, func(id string) string { return "<" + id + ">" })
	if got != "Now <restart>, or <start>" {
		t.Errorf("%q", got)
	}
}
