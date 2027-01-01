package release_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/fsatomic"
	"cloudvault/internal/release"
	"cloudvault/internal/release/fakegithub"
)

// home gives the test a data folder of its own, and returns where the web apps go in it.
func home(t *testing.T, dir string) string {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", dir)
	return filepath.Join(dir, "cloudvault", "web")
}

func webapp(says string) map[string]string {
	return map[string]string{"index.html": says, "assets/app.js": "app of " + says, "pdf/fonts/a.pfb": "font"}
}

func install(t *testing.T) {
	t.Helper()
	if err := release.InstallWeb(t.Context(), io.Discard); err != nil {
		t.Fatal(err)
	}
}

func TestInstallWeb(t *testing.T) {
	g, web := fakegithub.New(t), home(t, t.TempDir())
	g.OfferWeb(t, "1.9.0", webapp("nine"))
	if release.InstalledWeb() != "" {
		t.Fatal("something is installed already")
	}
	g.Answer = func(http.ResponseWriter, *http.Request) bool {
		if left, _ := filepath.Glob(filepath.Join(web, ".new-*", ".cloudvault")); len(left) != 1 {
			t.Error("if the power went now, nobody would know what this folder is, and it would stay")
		}
		return false
	}
	install(t)
	install(t) // it is there
	if got := g.Asked(); len(got) != 1 {
		t.Errorf("asked for %q", got)
	}
	for name, want := range webapp("nine") {
		if got, err := os.ReadFile(filepath.Join(release.WebDir("1.9.0"), name)); err != nil || string(got) != want {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}

	// The next CloudVault wants another one. The old one goes when that is there, and not before.
	g.OfferWeb(t, "1.10.0", webapp("ten"))
	if got := release.InstalledWeb(); got != "1.9.0" {
		t.Errorf("until the new one is there, there is %q", got)
	}
	install(t)
	if got := release.InstalledWeb(); got != "1.10.0" || names(t, web) != "1.10.0" {
		t.Errorf("there is %q, and in the folder %s", got, names(t, web))
	}

	if err := release.RemoveWeb(t.Context()); err != nil || release.InstalledWeb() != "" || names(t, web) != "" {
		t.Errorf("removed: %v, and in the folder there is %s", err, names(t, web))
	}
	if err := release.RemoveWeb(t.Context()); err != nil {
		t.Errorf("there was none: %v", err)
	}
}

// What was fetched for the next CloudVault is not for this one, before and after it goes back.
func TestTheWebAppOfTheNextCloudVaultIsNotThatOfThisOne(t *testing.T) {
	g := fakegithub.New(t)
	home(t, t.TempDir())
	for _, version := range []string{"1.9.0", "1.10.0", "2.0.0"} {
		g.OfferWeb(t, version, webapp(version))
		if err := release.FetchWeb(t.Context(), io.Discard); err != nil {
			t.Fatal(err)
		}
		if got := release.InstalledWeb(); got != version {
			t.Errorf("%s wants its own, and there is %q", version, got)
		}
	}
	g.OfferWeb(t, "1.9.1", webapp("x")) // the one that runs, and never got its own
	if got := release.InstalledWeb(); got != "1.9.0" {
		t.Errorf("there is %q", got)
	}
}

func TestRemoveWebWithoutAFolder(t *testing.T) {
	home(t, t.TempDir())
	if err := release.RemoveWeb(t.Context()); err != nil {
		t.Error(err)
	}
}

// put writes files into the folder of the web apps, by their names there.
func put(t *testing.T, web string, files ...string) {
	t.Helper()
	for _, name := range files {
		if err := fsatomic.WriteFileAtomicMkdir(filepath.Join(web, name), []byte("x"), 0o600, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// What a power cut has left of an installation goes with the next one.
func TestInstallWebAfterAPowerCut(t *testing.T) {
	g, web := fakegithub.New(t), home(t, t.TempDir())
	g.OfferWeb(t, "2.0.0", webapp("two"))
	put(t, web, ".new-1/.cloudvault", ".new-1/web/index.html", "1.0.0/.cloudvault", "1.0.0/assets/app.js", "2.0.0/.cloudvault", "2.0.0/assets/app.js")
	put(t, web, ".new-2/.cloudvault", ".new-2/index.html") // of one that was being removed
	if got := release.InstalledWeb(); got != "" {
		t.Errorf("%q is one, without its first page or on its way out", got)
	}
	install(t)
	if got, err := os.ReadFile(filepath.Join(release.WebDir("2.0.0"), "index.html")); string(got) != "two" || names(t, web) != "2.0.0" {
		t.Errorf("%q, %v, and in the folder there is %s", got, err, names(t, web))
	}
}

// Somebody keeps files of their own where the web apps go: they are no web app, and stay.
func TestWhatIsNotOursStays(t *testing.T) {
	g, elsewhere := fakegithub.New(t), t.TempDir()
	web := home(t, t.TempDir())
	theirs := []string{"holiday/index.html", "holiday/.cloudvault", "0.9.0/index.html", ".new-holiday/.cloudvault", ".new-7/photo.jpg", "1.0.0-mine/.cloudvault", "index.html", ".cloudvault"}
	put(t, web, theirs...)
	put(t, elsewhere, "index.html", ".cloudvault")
	if err := os.Symlink(elsewhere, filepath.Join(web, "0.8.0")); err != nil {
		t.Fatal(err)
	}
	if got := release.InstalledWeb(); got != "" {
		t.Errorf("%q is taken for a web app", got)
	}
	for _, version := range []string{"1.0.0", "2.0.0"} {
		g.OfferWeb(t, version, webapp(version))
		install(t)
	}
	if err := release.RemoveWeb(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, name := range append(theirs, "0.8.0/index.html") {
		if _, err := os.Stat(filepath.Join(web, name)); err != nil {
			t.Error(err)
		}
	}
	if got := names(t, web); strings.Contains(got, "2.0.0") {
		t.Errorf("the web app itself is still there: %s", got)
	}
}

// A folder of somebody else with the name that the web app needs is neither used nor replaced.
func TestInstallWebWhereSomethingIsInTheWay(t *testing.T) {
	g, web := fakegithub.New(t), home(t, t.TempDir())
	g.OfferWeb(t, "1.0.0", webapp("one"))
	put(t, web, "1.0.0/index.html")
	err := release.InstallWeb(t.Context(), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "CloudVault did not make this folder") || !strings.Contains(err.Error(), filepath.Join(web, "1.0.0")) || len(g.Asked()) != 0 || names(t, web) != "1.0.0" {
		t.Errorf("it says %v, asked for %q, and there is %s", err, g.Asked(), names(t, web))
	}
}

// Only files of the web app can be opened, and its mark is none.
func TestOpenWeb(t *testing.T) {
	g, web := fakegithub.New(t), home(t, t.TempDir())
	g.OfferWeb(t, "1.0.0", webapp("one"))
	install(t)
	put(t, web, "secret", "0.9.0/index.html")
	if err := os.Symlink(filepath.Join(web, "secret"), filepath.Join(web, "1.0.0", "link.txt")); err != nil {
		t.Fatal(err)
	}
	if f, err := release.OpenWeb("1.0.0", "assets/app.js"); err != nil {
		t.Error(err)
	} else {
		_ = f.Close()
	}
	for _, name := range []string{"../secret", "link.txt", ".cloudvault", "../0.9.0/index.html", "/etc/passwd", "none"} {
		if _, err := release.OpenWeb("1.0.0", name); err == nil {
			t.Errorf("%s was opened", name)
		}
	}
	if _, err := release.OpenWeb("0.9.0", "index.html"); err == nil {
		t.Error("the page of somebody else was opened")
	}
}

// An archive that is no web app changes nothing, also where its fingerprint is right.
func TestInstallWebRefusesAnArchive(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"that leads out of its folder": {"index.html": "x", "../../../evil": "x"},
		"with a path of the computer":  {"index.html": "x", "/evil": "x"},
		"in a folder of its own":       {"dist/index.html": "x"},
	} {
		t.Run(name, func(t *testing.T) {
			g, dir := fakegithub.New(t), t.TempDir()
			web := home(t, dir)
			g.OfferWeb(t, "1.0.0", webapp("one"))
			install(t)
			g.OfferWeb(t, "2.0.0", files)
			err := release.InstallWeb(t.Context(), io.Discard)
			if err == nil || !strings.Contains(err.Error(), "is not the right file") || release.InstalledWeb() != "1.0.0" || names(t, web) != "1.0.0" {
				t.Errorf("it says %v, and in the folder there is %s", err, names(t, web))
			}
			if left, _ := filepath.Glob(filepath.Join(dir, "*evil*")); len(left) > 0 {
				t.Errorf("outside of the folder there is %q", left)
			}
		})
	}
}

// Two at the same time, such as the dashboard and a command: one waits, and finds it there.
func TestInstallWebTwice(t *testing.T) {
	g, web := fakegithub.New(t), home(t, t.TempDir())
	g.OfferWeb(t, "1.0.0", webapp("one"))
	var both sync.WaitGroup
	for range 2 {
		both.Go(func() {
			if err := release.InstallWeb(t.Context(), io.Discard); err != nil {
				t.Error(err)
			}
		})
	}
	both.Wait()
	if got := g.Asked(); len(got) != 1 || release.InstalledWeb() != "1.0.0" || names(t, web) != "1.0.0" {
		t.Errorf("asked for %q, and in the folder there is %s", got, names(t, web))
	}
}

// Who waits for the other can give up.
func TestWaitingForTheOtherCanBeStopped(t *testing.T) {
	g := fakegithub.New(t)
	home(t, t.TempDir())
	g.OfferWeb(t, "1.0.0", webapp("one"))
	comes, let := make(chan bool), make(chan bool)
	g.Answer = func(http.ResponseWriter, *http.Request) bool { comes <- true; <-let; return false }
	first := make(chan error)
	go func() { first <- release.InstallWeb(t.Context(), io.Discard) }()
	<-comes
	g.Answer = nil
	ctx, stop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer stop()
	for name, do := range map[string]func() error{"install": func() error { return release.InstallWeb(ctx, io.Discard) }, "remove": func() error { return release.RemoveWeb(ctx) }} {
		if err := do(); fmt.Sprint(err) != "it was stopped, and nothing was changed" {
			t.Errorf("%s says %v", name, err)
		}
	}
	close(let)
	if err := <-first; err != nil || release.InstalledWeb() != "1.0.0" {
		t.Errorf("the first: %v", err)
	}
}

// At no moment does a server find half a web app.
func TestInstallWebInOneGo(t *testing.T) {
	g := fakegithub.New(t)
	home(t, t.TempDir())
	files := map[string]string{"index.html": "x"}
	for i := range 40 {
		files[fmt.Sprintf("assets/%02d.js", i)] = "x"
	}
	g.OfferWeb(t, "1.0.0", files)
	install(t)
	g.OfferWeb(t, "2.0.0", files)
	done := make(chan struct{})
	var looking sync.WaitGroup
	looking.Go(func() {
		for {
			select {
			case <-done:
				return
			default:
			}
			dir := release.WebDir(release.InstalledWeb())
			before, err := os.Stat(dir)
			entries, _ := os.ReadDir(filepath.Join(dir, "assets"))
			if after, aerr := os.Stat(dir); err == nil && aerr == nil && os.SameFile(before, after) && len(entries) != 40 && filepath.Base(dir) != "web" {
				t.Errorf("%s has %d of 40 files", dir, len(entries))
			}
		}
	})
	for range 20 {
		install(t)
		if err := release.RemoveWeb(t.Context()); err != nil {
			t.Error(err)
		}
	}
	close(done)
	looking.Wait()
}

// A folder that belongs to somebody else, as after a sudo.
func TestInstallWebWhereItMayNot(t *testing.T) {
	g, web := fakegithub.New(t), home(t, t.TempDir())
	g.OfferWeb(t, "1.0.0", webapp("one"))
	if err := os.MkdirAll(web, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(web, 0o500); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Create(filepath.Join(web, "x")); err == nil {
		_ = f.Close()
		t.Skip("root may write everywhere")
	}
	err := release.InstallWeb(t.Context(), io.Discard)
	if err == nil || strings.Count(err.Error(), "it could not be saved on this computer: ") != 1 || !strings.Contains(err.Error(), "permission denied") || len(g.Asked()) != 0 {
		t.Errorf("it says %v, and asked for %q", err, g.Asked())
	}
}

func TestInstallWebWithAFullDisk(t *testing.T) {
	disk := inSmallDisk(t)
	if disk == "" {
		return
	}
	g, web := fakegithub.New(t), home(t, disk)
	g.OfferWeb(t, "1.0.0", webapp("one"))
	install(t)
	g.OfferWeb(t, "2.0.0", map[string]string{"index.html": strings.Repeat("a", 1<<20)}) // 1 KB as an archive
	err := release.InstallWeb(t.Context(), io.Discard)
	if fmt.Sprint(err) != "the disk is full; make room on it, then try again" || release.InstalledWeb() != "1.0.0" || names(t, web) != "1.0.0" {
		t.Errorf("it says %v, and in the folder there is %s", err, names(t, web))
	}
}

// The web app that CloudVault names is one that can be asked for.
func TestTheWebAppThatIsWanted(t *testing.T) {
	if w := release.Web; w.Version == "" || w.Name != "cloudvault-web.zip" || w.Size <= 0 || len(w.SHA256) != 64 || strings.Trim(w.SHA256, "0123456789abcdef") != "" {
		t.Errorf("%+v", w)
	}
	if got, want := release.WebDir("1"), filepath.Join(config.DataDir(), "web", "1"); got != want {
		t.Errorf("%s, want %s", got, want)
	}
}
