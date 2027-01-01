package release_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/release"
	"cloudvault/internal/release/fakegithub"
)

const latest = "/CeeSmag/cloudvault/releases/latest/download/release.txt"

// signer signs lists with a key that this CloudVault knows, for the time of the test, and puts
// them on the release page.
func signer(t *testing.T) (g *fakegithub.GitHub, offer func(version string) (text []byte)) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	private, public := release.ThrowAwayKey(t)
	t.Cleanup(release.SetKeys(public))
	g = fakegithub.New(t)
	return g, func(version string) (text []byte) {
		l := release.GoodList()
		l.Version = version
		list, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		text = release.Signed(list, ed25519.Sign(private, list))
		g.Offer(latest, text)
		return text
	}
}

func TestLook(t *testing.T) {
	g, offer := signer(t)
	if found := release.ReadFound(); !found.Looked.IsZero() || found.Version != "" {
		t.Errorf("nobody has looked, and there is %+v", found)
	}
	var told []string
	g.Answer = func(_ http.ResponseWriter, r *http.Request) bool {
		for name, value := range r.Header {
			if name != "Referer" { // the page of GitHub that has sent it on
				told = append(told, name+": "+strings.Join(value, ","))
			}
		}
		return false
	}
	offer("2027.1.5.2")
	l, err := release.Look(t.Context())
	if err != nil || l.Version != "2027.1.5.2" {
		t.Fatalf("%+v, %v", l, err)
	}
	if found := release.ReadFound(); time.Since(found.Looked).Abs() > time.Minute || found.Version != "2027.1.5.2" || found.News[0] != "The first one." || found.Files[release.Computer] != l.Files[release.Computer] {
		t.Errorf("it is noted as %+v", found)
	}
	if got := g.Asked(); !slices.Equal(got, []string{latest}) {
		t.Errorf("asked for %q", got)
	}
	// GitHub hears nothing of this computer or its version.
	slices.Sort(told)
	if got := slices.Compact(told); !slices.Equal(got, []string{"Accept-Encoding: gzip", "User-Agent: CloudVault"}) {
		t.Errorf("told: %q", got)
	}

	// One that did not work here is known until there is another one.
	release.NoteFailed("2027.1.5.2")
	if _, err := release.Look(t.Context()); err != nil || release.ReadFound().Failed != "2027.1.5.2" || release.ReadFound().Version != "2027.1.5.2" {
		t.Errorf("%+v, %v", release.ReadFound(), err)
	}

	// One that was taken back is offered no longer.
	offer("2027.1.4.1")
	if _, err := release.Look(t.Context()); err != nil || release.ReadFound().Version != "2027.1.4.1" {
		t.Errorf("%+v, %v", release.ReadFound(), err)
	}
}

// A version says once that it is installed, when it has come after another one.
func TestSayInstalled(t *testing.T) {
	_, offer := signer(t)
	prev := config.Version
	t.Cleanup(func() { config.Version = prev })
	for _, step := range []struct {
		when, runs, newest string
		want               bool
	}{
		{"on a new computer", "2027.1.4.1", "", false},
		{"and when somebody has looked there", "2027.1.4.1", "2027.1.4.1", false},
		{"before an update", "2027.1.4.1", "2027.1.5.2", false},
		{"after it", "2027.1.5.2", "", true},
		{"the next time", "2027.1.5.2", "", false},
		{"and when somebody has looked again", "2027.1.5.2", "2027.1.5.2", false},
	} {
		if config.Version = step.runs; step.newest != "" {
			offer(step.newest)
			if _, err := release.Look(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if got := release.SayInstalled(); got != step.want {
			t.Errorf("%s: %v", step.when, got)
		}
	}
	if os.Geteuid() == 0 {
		return // root writes everywhere
	}
	release.NoteFailed("2027.1.5.2") // so that it would have to
	dir := filepath.Dir(release.FoundPath())
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	if err := os.Chmod(dir, 0o500); err != nil || release.SayInstalled() {
		t.Errorf("it cannot be noted, so it would be said each time (%v)", err)
	}
}

// What is wrong is said in a sentence, and what was found before stays.
func TestLookInVain(t *testing.T) {
	for name, tt := range map[string]struct {
		says  string
		wrong func(t *testing.T, g *fakegithub.GitHub, text []byte)
	}{
		"another list": {"it is not signed", func(_ *testing.T, g *fakegithub.GitHub, text []byte) {
			g.Offer(latest, bytes.Replace(text, []byte("The first"), []byte("The worst"), 1))
		}},
		"no release": {"does not give it out now (404 Not Found)", func(_ *testing.T, g *fakegithub.GitHub, _ []byte) { g.Take(latest) }},
		"without end": {"it is not signed", func(_ *testing.T, g *fakegithub.GitHub, _ []byte) {
			g.Answer = func(w http.ResponseWriter, r *http.Request) bool {
				for err := error(nil); err == nil && r.Host != "github.com"; {
					_, err = w.Write(make([]byte, 1<<16))
				}
				return r.Host != "github.com"
			}
		}},
		"a little at a time": {"github.com could not be reached", func(t *testing.T, g *fakegithub.GitHub, _ []byte) {
			t.Cleanup(release.SetPatience(200 * time.Millisecond))
			g.Answer = func(w http.ResponseWriter, r *http.Request) bool {
				for err := error(nil); err == nil && r.Host != "github.com"; time.Sleep(20 * time.Millisecond) {
					_, err = w.Write([]byte("{"))
					_ = http.NewResponseController(w).Flush()
				}
				return r.Host != "github.com"
			}
		}},
		"no internet": {"github.com could not be reached", func(*testing.T, *fakegithub.GitHub, []byte) {
			http.DefaultTransport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return nil, io.ErrUnexpectedEOF }}
		}},
		"no answer": {"github.com could not be reached", func(t *testing.T, g *fakegithub.GitHub, _ []byte) {
			t.Cleanup(release.SetPatience(100 * time.Millisecond))
			g.Answer = func(_ http.ResponseWriter, r *http.Request) bool { <-r.Context().Done(); return true }
		}},
	} {
		t.Run(name, func(t *testing.T) {
			g, offer := signer(t)
			offer("2027.1.4.1")
			if _, err := release.Look(t.Context()); err != nil {
				t.Fatal(err)
			}
			before := release.ReadFound()
			tt.wrong(t, g, offer("2027.1.5.2"))
			l, err := release.Look(t.Context())
			if err == nil || !strings.Contains(err.Error(), tt.says) || strings.Contains(err.Error(), "https://") || l.Version != "" {
				t.Errorf("%+v, it says %v", l, err)
			}
			if found := release.ReadFound(); found.Version != "2027.1.4.1" || !found.Looked.Equal(before.Looked) {
				t.Errorf("there is %+v", found)
			}
		})
	}
}

func TestLookCanBeStopped(t *testing.T) {
	_, offer := signer(t)
	offer("2027.1.5.2")
	ctx, stop := context.WithCancel(t.Context())
	stop()
	if _, err := release.Look(ctx); fmt.Sprint(err) != "it was stopped, and nothing was changed" {
		t.Error(err)
	}
}

func TestADamagedNoteIsNone(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	for _, text := range []string{"", "{", "[]", `{"looked":"yesterday"}`} {
		if err := os.MkdirAll(strings.TrimSuffix(release.FoundPath(), "/update.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(release.FoundPath(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if found := release.ReadFound(); !found.Looked.IsZero() || found.Version != "" {
			t.Errorf("%s: %+v", text, found)
		}
	}
}

// The program comes from the page of its own version, also when there is a newer one by now.
func TestFetchProgram(t *testing.T) {
	g, l, to := fakegithub.New(t), release.GoodList(), t.TempDir()+"/program"
	l.Files[release.Computer] = g.Offer("/CeeSmag/cloudvault/releases/download/v2027.1.5.2/cloudvault-"+release.Computer, []byte("#!/bin/sh\n"))
	if err := l.FetchProgram(t.Context(), to, io.Discard); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(to); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("nobody can start it: %v, %v", fi, err)
	}
}
