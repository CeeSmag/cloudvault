package release_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/CeeSmag/dashygotui/logs"

	"cloudvault/internal/release"
	"cloudvault/internal/release/fakegithub"
)

const page = "https://github.com/someone/something/releases/download/v1/file.bin"

// names lists what is in dir.
func names(t *testing.T, dir string) string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, e := range entries {
		all = append(all, e.Name())
	}
	return strings.Join(all, " ")
}

func TestFetch(t *testing.T) {
	g, dir, data := fakegithub.New(t), t.TempDir(), bytes.Repeat([]byte("cloud"), 200_000)
	want, to, out := g.Offer("/someone/something/releases/download/v1/file.bin", data), filepath.Join(dir, "file"), &logs.Output{}
	if err := release.Fetch(t.Context(), page, want, to, out); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(to); err != nil || !bytes.Equal(got, data) || names(t, dir) != "file" {
		t.Errorf("%d bytes, %v, and in the folder there is %s", len(got), err, names(t, dir))
	}
	if pct, _ := out.Percent(); strings.Join(out.Lines(), "\n") != "Downloading from github.com (1.0 MB)" || pct != 100 {
		t.Errorf("a job shows %q and %.0f%%", out.Lines(), pct)
	}
}

// A slow connection is none that hangs, however long it takes.
func TestFetchOverASlowConnection(t *testing.T) {
	t.Cleanup(release.SetPatience(400 * time.Millisecond))
	g, dir := fakegithub.New(t), t.TempDir()
	want := g.Offer("/someone/something/releases/download/v1/file.bin", []byte("12345678"))
	g.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Host == "github.com" {
			return false
		}
		for _, b := range []byte("12345678") {
			_, _ = w.Write([]byte{b})
			_ = http.NewResponseController(w).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(100 * time.Millisecond):
			}
		}
		return true
	}
	if err := release.Fetch(t.Context(), page, want, filepath.Join(dir, "file"), io.Discard); err != nil {
		t.Error(err)
	}
}

// Whatever goes wrong, it is said in a sentence, and the file that was there is still the old one.
func TestFetchLeavesNothingBehind(t *testing.T) {
	data := bytes.Repeat([]byte("cloud"), 200_000)
	transport := func(tr *http.Transport) func(*testing.T, *fakegithub.GitHub) {
		return func(*testing.T, *fakegithub.GitHub) { http.DefaultTransport = tr } // that of before comes back with the stand-in
	}
	answer := func(f http.HandlerFunc) func(*testing.T, *fakegithub.GitHub) {
		return func(_ *testing.T, g *fakegithub.GitHub) {
			g.Answer = func(w http.ResponseWriter, r *http.Request) bool {
				if r.Host == "github.com" {
					return false
				}
				f(w, r)
				return true
			}
		}
	}
	const unreachable, wrong, unsafe = "github.com could not be reached, or the connection broke off; look at the internet connection and the clock of this computer, then try again", "is not the right file", "without https"
	for name, tt := range map[string]struct {
		url    string
		before func(*testing.T, *fakegithub.GitHub)
		says   string
	}{
		"another file": {says: wrong, before: answer(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(bytes.ToUpper(data)) })},
		"without end": {says: wrong, before: answer(func(w http.ResponseWriter, _ *http.Request) {
			for err := error(nil); err == nil; {
				_, err = w.Write(make([]byte, 1<<16))
			}
		})},
		"half of it":      {says: unreachable, before: answer(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(data[:len(data)/2]) })},
		"nothing in it":   {says: unreachable, before: answer(func(http.ResponseWriter, *http.Request) {})},
		"no such release": {says: "github.com does not give it out now (404 Not Found); try again later", before: answer(http.NotFound)},
		"no answer":       {says: unreachable, before: answer(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })},
		"it hangs halfway": {says: unreachable, before: answer(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(data[:len(data)/2])
			_ = http.NewResponseController(w).Flush()
			<-r.Context().Done()
		})},
		"no https": {says: unsafe, url: strings.Replace(page, "https", "http", 1)},
		"no internet": {says: unreachable, before: transport(&http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, &net.DNSError{Err: "no such host"}
		}})},
		"somebody else": {says: unreachable, before: func(t *testing.T, _ *fakegithub.GitHub) {
			other := httptest.NewTLSServer(http.NotFoundHandler())
			t.Cleanup(other.Close)
			transport(&http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return new(net.Dialer).DialContext(ctx, "tcp", other.Listener.Addr().String())
			}})(t, nil)
		}},
		"it leads away from https": {says: unsafe, before: func(t *testing.T, g *fakegithub.GitHub) {
			open := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("it was asked for without https") }))
			t.Cleanup(open.Close)
			answer(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, open.URL, http.StatusFound) })(t, g)
		}},
		"it leads round in circles": {says: unreachable, before: answer(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, r.URL.Path, http.StatusFound) })},
	} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(release.SetPatience(300 * time.Millisecond))
			g, dir := fakegithub.New(t), t.TempDir()
			want, to := g.Offer("/someone/something/releases/download/v1/file.bin", data), filepath.Join(dir, "file")
			if err := os.WriteFile(to, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			if tt.before != nil {
				tt.before(t, g)
			}
			if tt.url == "" {
				tt.url = page
			}
			err := release.Fetch(t.Context(), tt.url, want, to, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tt.says) || strings.ContainsAny(strings.ReplaceAll(err.Error(), "(404 Not Found)", ""), "()") || strings.Contains(err.Error(), "https://") {
				t.Errorf("it says %v", err)
			}
			if got, err := os.ReadFile(to); string(got) != "old" || names(t, dir) != "file" {
				t.Errorf("%q, %v, and in the folder there is %s", got, err, names(t, dir))
			}
		})
	}
}

func TestFetchCanBeStopped(t *testing.T) {
	g, dir := fakegithub.New(t), t.TempDir()
	ctx, stop := context.WithCancel(t.Context())
	g.Answer = func(_ http.ResponseWriter, r *http.Request) bool {
		stop()
		<-r.Context().Done()
		return true
	}
	err := release.Fetch(ctx, page, release.File{Size: 5}, filepath.Join(dir, "file"), io.Discard)
	if fmt.Sprint(err) != "it was stopped, and nothing was changed" || names(t, dir) != "" {
		t.Errorf("it says %v, and in the folder there is %s", err, names(t, dir))
	}
}

// inSmallDisk runs the test again on a disk of its own with 256 KB, which it returns there and then.
func inSmallDisk(t *testing.T) string {
	t.Helper()
	if disk := os.Getenv("SMALL_DISK"); disk != "" {
		return disk
	}
	script := `mount -t tmpfs -o size=256k none "$SMALL_DISK" || exit 99; exec "$0" -test.run "^$1\$" -test.v`
	cmd := exec.CommandContext(t.Context(), "unshare", "--user", "--map-root-user", "--mount", "sh", "-c", script, os.Args[0], t.Name())
	cmd.Env = append(os.Environ(), "SMALL_DISK="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if exit, ok := errors.AsType[*exec.ExitError](err); errors.Is(err, exec.ErrNotFound) || ok && (exit.ExitCode() == 99 || strings.Contains(string(out), "unshare:")) {
		t.Skipf("this computer gives no disk to a test: %v\n%s", err, out)
	}
	if err != nil {
		t.Errorf("%v\n%s", err, out)
	}
	return ""
}

func TestFetchWithAFullDisk(t *testing.T) {
	disk := inSmallDisk(t)
	if disk == "" {
		return
	}
	g := fakegithub.New(t)
	want := g.Offer("/someone/something/releases/download/v1/file.bin", make([]byte, 1<<20))
	err := release.Fetch(t.Context(), page, want, filepath.Join(disk, "file"), io.Discard)
	if fmt.Sprint(err) != "the disk is full; make room on it, then try again" || names(t, disk) != "" {
		t.Errorf("it says %v, and on the disk there is %s", err, names(t, disk))
	}
}
