// Package fakegithub is a stand-in for GitHub, for tests: what this process asks of any https
// address goes to it, over real TLS.
package fakegithub

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"cloudvault/internal/release"
)

// GitHub gives out Files, by their paths, and notes what it was asked for.
type GitHub struct {
	// Answer is asked before Files, and reports whether it has answered. Optional.
	Answer func(w http.ResponseWriter, r *http.Request) bool

	mu    sync.Mutex
	files map[string][]byte
	asked []string
}

// New starts one for the time of the test.
func New(t testing.TB) *GitHub {
	t.Helper()
	g := &GitHub{files: map[string][]byte{}}
	srv := httptest.NewTLSServer(g)
	tr := srv.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.ServerName = "example.com" // whom the certificate of the test server is for
	tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "tcp", srv.Listener.Addr().String())
	}
	prev := http.DefaultTransport
	http.DefaultTransport = tr
	t.Cleanup(func() {
		http.DefaultTransport = prev
		srv.CloseClientConnections() // one of them may hang on purpose
		srv.Close()
	})
	return g
}

// ServeHTTP answers for GitHub, whose release pages lead to another server.
func (g *GitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if g.Answer != nil && g.Answer(w, r) {
		return
	}
	if r.Host == "github.com" {
		g.mu.Lock()
		g.asked = append(g.asked, r.URL.Path)
		g.mu.Unlock()
		http.Redirect(w, r, "https://files.example.com"+r.URL.Path, http.StatusFound)
		return
	}
	g.mu.Lock()
	data, there := g.files[r.URL.Path]
	g.mu.Unlock()
	if !there {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(data)
}

// Asked lists the paths that somebody wanted of github.com.
func (g *GitHub) Asked() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return slices.Clone(g.asked)
}

// Offer puts data on the release page at path, and returns what a list would say of it.
func (g *GitHub) Offer(path string, data []byte) release.File {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.files[path] = data
	sum := sha256.Sum256(data)
	return release.File{Name: path[strings.LastIndex(path, "/")+1:], Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
}

// Take takes the file at path away.
func (g *GitHub) Take(path string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.files, path)
}

// OfferWeb puts the web app version on its release page, and has CloudVault want it.
func (g *GitHub) OfferWeb(t testing.TB, version string, files map[string]string) {
	t.Helper()
	prev := release.Web
	t.Cleanup(func() { release.Web = prev })
	release.Web.Version = version
	release.Web.File = g.Offer("/CeeSmag/cloudvault-web/releases/download/v"+version+"/cloudvault-web.zip", Zip(t, files))
}

// Zip is an archive with files, by their names.
func Zip(t testing.TB, files map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for name, content := range files {
		w, err := z.Create(name)
		if err == nil {
			_, err = w.Write([]byte(content))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
