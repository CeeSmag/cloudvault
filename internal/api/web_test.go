package api_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cloudvault/internal/api"
	"cloudvault/internal/config"
	"cloudvault/internal/fsatomic"
	"cloudvault/internal/release"
	"cloudvault/internal/release/fakegithub"
)

func webapp(says string) map[string]string {
	return map[string]string{"index.html": "<html>" + says + "</html>", "assets/" + says + ".js": "app of " + says}
}

// get asks for path as a browser does.
func get(h http.Handler, path string, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// newcomer is a server without a web app, and the page that browsers get meanwhile.
func newcomer(t *testing.T) (http.Handler, string) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	_, h, _, _ := setupTestServer(t)
	return h, get(h, "/").Body.String()
}

// The server runs on while the web app comes, is replaced and goes.
func TestTheWebAppComesAndGoes(t *testing.T) {
	g := fakegithub.New(t)
	h, none := newcomer(t)
	if !strings.Contains(none, "The web app is not installed") || !strings.Contains(none, "<b>Web App</b>") {
		t.Fatalf("the page does not say what to do: %s", none)
	}
	step := func(what, page string, status map[string]int) {
		t.Helper()
		for _, path := range []string{"/", "/trash", "/login?next=%2F"} {
			if w := get(h, path); w.Code != http.StatusOK || w.Body.String() != page ||
				w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("Content-Security-Policy") != api.ContentSecurityPolicy || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
				t.Errorf("%s: %s is %d %q with %v", what, path, w.Code, w.Body, w.Header())
			}
		}
		for path, want := range status {
			w := get(h, path)
			if w.Code != want || (w.Header().Get("Cache-Control") == "public, max-age=31536000, immutable") != (want == http.StatusOK) {
				t.Errorf("%s: %s is %d with %v", what, path, w.Code, w.Header())
			}
		}
	}
	install := func(version, says string) {
		t.Helper()
		g.OfferWeb(t, version, webapp(says))
		step("before "+version, map[string]string{"1.0.0": none, "2.0.0": "<html>one</html>"}[version], nil)
		if err := release.InstallWeb(t.Context(), io.Discard); err != nil {
			t.Fatal(err)
		}
	}
	step("none", none, map[string]int{"/assets/one.js": 404})
	install("1.0.0", "one")
	step("one", "<html>one</html>", map[string]int{"/assets/one.js": 200, "/assets/two.js": 404})
	install("2.0.0", "two")
	step("two", "<html>two</html>", map[string]int{"/assets/one.js": 404, "/assets/two.js": 200})
	if err := release.RemoveWeb(t.Context()); err != nil {
		t.Fatal(err)
	}
	step("removed", none, map[string]int{"/assets/two.js": 404})
}

// Nobody gets anything but the web app: not what somebody keeps beside it, and no way out of it.
func TestOnlyTheWebAppIsGivenOut(t *testing.T) {
	g := fakegithub.New(t)
	h, none := newcomer(t)
	put := func(name string) {
		t.Helper()
		if err := fsatomic.WriteFileAtomicMkdir(filepath.Join(release.WebDir(""), name), []byte("not for you"), 0o600, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"mypage/index.html", "mypage/taxes.pdf", "0.9.0/index.html", ".new-1/web/index.html", "../secret"} {
		put(name)
	}
	if page, file := get(h, "/"), get(h, "/taxes.pdf"); page.Body.String() != none || file.Code != http.StatusNotFound {
		t.Errorf("the page of somebody else is given out: %q, %d %q", page.Body, file.Code, file.Body)
	}
	g.OfferWeb(t, "1.0.0", webapp("one"))
	if err := release.InstallWeb(t.Context(), io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(config.DataDir(), "secret"), filepath.Join(release.WebDir("1.0.0"), "x.txt")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/../secret", "/..%2fsecret", "/%2e%2e/%2e%2e/secret", "/assets/../../../secret", "/..%5csecret", "/.new-1/web/index.html", "/0.9.0/index.html", "/x.txt", "/.cloudvault",
		"/assets/", "/assets", "//etc/passwd", "/%00", "/a%00.js", "/index.html/", "/assets/one.js/", "/assets/%2e%2e/%2e%2e/0.9.0/index.html"} {
		if w := get(h, path); strings.Contains(w.Body.String(), "not for you") || w.Code >= 500 || path == "/.cloudvault" && w.Code != http.StatusNotFound {
			t.Errorf("%s: %d %q", path, w.Code, w.Body)
		}
	}

	// One that is damaged is none.
	if err := os.Chmod(filepath.Join(release.WebDir("1.0.0"), "index.html"), 0); err != nil {
		t.Fatal(err)
	}
	if w := get(h, "/"); os.Geteuid() != 0 && (w.Code != http.StatusOK || w.Body.String() != none) {
		t.Errorf("it cannot be read: %d %q", w.Code, w.Body)
	}
}

// Whatever happens meanwhile, whoever opens the page gets one, and all of it.
func TestAPageIsLoadedWhileTheWebAppIsChanged(t *testing.T) {
	g := fakegithub.New(t)
	h, none := newcomer(t)
	long := strings.Repeat("one", 50_000)
	g.OfferWeb(t, "1.0.0", map[string]string{"index.html": long})
	if err := release.InstallWeb(t.Context(), io.Discard); err != nil {
		t.Fatal(err)
	}
	g.OfferWeb(t, "2.0.0", map[string]string{"index.html": strings.ToUpper(long)})
	var seen [3]atomic.Int64
	done := make(chan struct{})
	var loading sync.WaitGroup
	for range 8 {
		loading.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
				}
				w := get(h, "/")
				which := slices.Index([]string{long, strings.ToUpper(long), none}, w.Body.String())
				if w.Code != http.StatusOK || which < 0 {
					t.Errorf("%d with %d letters: %.60s", w.Code, w.Body.Len(), w.Body)
					return
				}
				seen[which].Add(1)
			}
		})
	}
	for range 30 {
		if err := release.InstallWeb(t.Context(), io.Discard); err != nil {
			t.Error(err)
		}
		if err := release.RemoveWeb(t.Context()); err != nil {
			t.Error(err)
		}
	}
	close(done)
	loading.Wait()
	if seen[1].Load() == 0 || seen[2].Load() == 0 {
		t.Errorf("nobody saw all of it: %d, %d, %d", seen[0].Load(), seen[1].Load(), seen[2].Load())
	}
}

// A browser that keeps the page of one version gets that of another, also of an older one: no
// file has a date, by which the browser would hear that nothing is new.
func TestABrowserGetsThePageOfAnOlderVersion(t *testing.T) {
	g := fakegithub.New(t)
	h, _ := newcomer(t)
	for _, version := range []string{"1.0.0", "2.0.0", "1.0.0"} {
		g.OfferWeb(t, version, webapp(version))
		if err := release.InstallWeb(t.Context(), io.Discard); err != nil {
			t.Fatal(err)
		}
		for path, want := range map[string]string{"/": "<html>" + version + "</html>", "/assets/" + version + ".js": "app of " + version} {
			w := get(h, path, "If-Modified-Since", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
			if w.Code != http.StatusOK || w.Body.String() != want || w.Header().Get("Last-Modified") != "" {
				t.Errorf("%s of %s: %d %q with %v", path, version, w.Code, w.Body, w.Header())
			}
		}
	}
}
