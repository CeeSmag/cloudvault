package termstyle

import (
	"bytes"
	"os"
	"testing"
)

func TestEnabledHonorsNoColorDumbAndNonTTY(t *testing.T) {
	var buf bytes.Buffer
	if Enabled(&buf) {
		t.Fatal("non-file buffer must not enable ANSI colors")
	}
	if got := Paint(&buf, Green, "ok"); got != "ok" {
		t.Fatalf("Paint on non-TTY = %q, want plain 'ok'", got)
	}
	if got := Code(&buf, Bold); got != "" {
		t.Fatalf("Code on non-TTY = %q, want empty", got)
	}

	tmp, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tmp.Close() }()
	if Enabled(tmp) {
		t.Fatal("regular file must not enable ANSI colors")
	}

	t.Setenv("NO_COLOR", "1")
	if Enabled(os.Stdout) {
		t.Fatal("NO_COLOR=1 must disable ANSI colors")
	}

	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "dumb")
	if Enabled(os.Stdout) {
		t.Fatal("TERM=dumb must disable ANSI colors")
	}
}
