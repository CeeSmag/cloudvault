package main

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"cloudvault/internal/release"
)

// The whole way of an update with real programs: one version runs, is updated to the next, and
// comes back when a third one is broken. Beside them stand a GitHub, which the programs reach
// through a proxy, and a systemd that does what CloudVault needs of it.
func TestAnUpdateOfTheRealProgram(t *testing.T) {
	if os.Getenv("CLOUDVAULT_UPDATE_TEST") == "" {
		t.Skip("CLOUDVAULT_UPDATE_TEST is not set: it builds three programs, and takes some minutes")
	}
	for _, path := range []string{"/etc/systemd/system/cloudvault.service", "/usr/bin/cloudvault", "/usr/local/bin/cloudvault"} {
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("there is a CloudVault on this computer, which has to be left alone: %s", path)
		}
	}
	const first, second, third = "2027.1.1.1", "2027.1.5.2", "2027.1.6.1"
	g := newReleases(t)
	b := &builder{t: t, dir: t.TempDir(), keys: g.public, web: g.offerWeb}
	one, two, broken := b.build(first, "1.0.0", ""), b.build(second, "2.0.0", ""),
		b.build(third, "3.0.0", `how, _ := os.ReadFile(os.Getenv("HOME")+"/how"); if string(how) != "dies" { time.Sleep(time.Hour) }; return 1`)

	c := newComputer(t, g, one)
	c.says("config set listen_addr "+c.addr, "", 0, "Updated listen_addr")
	c.says("config set storage_dir "+filepath.Join(c.home, "files"), "", 0, "Updated storage_dir")
	c.says("config set master_password -", "test-password\n", 0, "Updated master_password")
	c.says("webapp install", "", 0, "The web app is installed.")
	c.boot()
	c.runs(first, "1.0.0")

	c.says("update --check", "", 1, "github.com does not give it out now (404 Not Found)")
	g.offer(second, two)
	c.says("update --check", "", 0, "Update available: "+second+". To install it: cloudvault update.")
	g.offer(second, two)[9] ^= 1 // the signature
	c.says("update --yes", "", 1, "the release is not signed with a key that this CloudVault version trusts")
	g.offer(second, two)
	g.files["/CeeSmag/cloudvault/releases/download/v"+second+"/cloudvault-"+release.Computer] = append(bytes.Clone(two[:len(two)-1]), 'x')
	c.says("update --yes", "", 1, "the downloaded file failed verification")
	c.runs(first, "1.0.0")

	// A good version, and the computer goes off in its first seconds. It can be installed again.
	g.offer(second, two)
	c.halt()
	installed := filepath.Join(c.home, ".local/lib/cloudvault/cloudvault")
	if err := errors.Join(os.Rename(installed, installed+".tried"), os.WriteFile(installed, two, 0o755)); err != nil {
		t.Fatal(err)
	}
	c.boot()
	c.runs(first, "1.0.0")
	c.says("update", "n\n", 0, "This version was installed before and failed to start. A power loss during the update can also be the cause.", "It is faster.", "No changes made.")
	c.says("update", "y\n", 0, "Download version "+second+"...\nFrom github.com (", ")\nVerify the new binary...\n", "Preparation complete.\nRestart the service...\nThis can take up to 60 seconds.\nRun health check...\nCloudVault "+second+" is installed. The service has restarted and is running it.")
	c.runs(second, "2.0.0")
	c.says("version", "", 0, "cloudvault "+second+" ")
	c.says("update", "", 0, "CloudVault is up to date: "+second+".")
	g.offer(first, one)
	c.says("update --yes", "", 0, "CloudVault is up to date: "+second+".")

	g.offer(third, broken)
	c.write("how", "hangs")
	c.says("update --yes", "", 1, "update to "+third+" failed the health check; rolled back to "+second+".", "See the logs: cloudvault logs")
	c.runs(second, "2.0.0")
	c.write("how", "dies")
	c.command = "cloudvault $* | sed '/It is ready/q'" // then the connection breaks, and nobody hears the rest
	c.says("update --yes", "", 0, "Preparation complete.")
	c.command = ""
	c.runs(second, "2.0.0")
	c.says("update", "", 0, "This version was installed before and failed to start.")

	// The cloud is off when the broken one is installed, and nobody looks after the start.
	c.halt()
	c.says("update --yes", "", 0, "CloudVault "+third+" is installed. The service uses it from the next start.")
	c.again = 5 * time.Second
	go func() {
		for _, err := os.Stat(filepath.Join(c.home, "start")); err != nil && t.Context().Err() == nil; time.Sleep(50 * time.Millisecond) {
			_, err = os.Stat(filepath.Join(c.home, "start"))
		}
		c.boot()
	}()
	c.says("start", "", 0, "Service started. Version "+third+" failed to start; rolled back to the previous version.")
	c.runs(second, "2.0.0")
}

// releases is the release page of GitHub, and signs what is on it.
type releases struct {
	t       *testing.T
	private ed25519.PrivateKey
	public  []byte
	files   map[string][]byte
	env     []string // how a program gets there
}

func newReleases(t *testing.T) *releases {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	g := &releases{t: t, private: private, public: pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), files: map[string][]byte{}}

	key, err := ecdsa.GenerateKey(elliptic.P256(), nil)
	if err != nil {
		t.Fatal(err)
	}
	as := &x509.Certificate{SerialNumber: big.NewInt(1), DNSNames: []string{"github.com"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	cert, err := x509.CreateCertificate(nil, as, as, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	site := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, there := g.files[r.URL.Path]
		if !there {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	site.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{cert}, PrivateKey: key}}}
	site.StartTLS()
	t.Cleanup(site.Close)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "github.com:443" {
			t.Errorf("somebody wants %s %s", r.Method, r.Host)
			return
		}
		out, err := net.Dial("tcp", site.Listener.Addr().String())
		if err != nil {
			t.Error(err)
			return
		}
		in, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_, _ = in.Write([]byte("HTTP/1.1 200 OK\r\n\r\n"))
		go func() { _, _ = out.(*net.TCPConn).ReadFrom(in); _ = out.Close() }()
		_, _ = in.(*net.TCPConn).ReadFrom(out)
		_ = in.Close()
	}))
	t.Cleanup(proxy.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}), 0o600); err != nil {
		t.Fatal(err)
	}
	g.env = []string{"HTTPS_PROXY=" + proxy.URL, "SSL_CERT_FILE=" + ca}
	return g
}

func (g *releases) put(path string, data []byte) release.File {
	g.files[path] = data
	sum := sha256.Sum256(data)
	return release.File{Name: filepath.Base(path), Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}
}

// offer makes version the newest one, and returns its list, which is signed.
func (g *releases) offer(version string, program []byte) (text []byte) {
	const page = "/CeeSmag/cloudvault/releases/"
	f := g.put(page+"download/v"+version+"/cloudvault-"+release.Computer, program)
	list, err := json.Marshal(release.List{Version: version, News: []string{"It is faster."}, Files: map[string]release.File{release.Computer: f}})
	if err != nil {
		g.t.Fatal(err)
	}
	text = append([]byte(base64.StdEncoding.EncodeToString(ed25519.Sign(g.private, list))+"\n"), list...)
	g.put(page+"latest/download/release.txt", text)
	return text
}

func (g *releases) offerWeb(version string) release.File {
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	w, err := z.Create("index.html")
	if err == nil {
		_, err = w.Write([]byte("<html>web app " + version + "</html>"))
	}
	if err := errors.Join(err, z.Close()); err != nil {
		g.t.Fatal(err)
	}
	return g.put("/CeeSmag/cloudvault-web/releases/download/v"+version+"/cloudvault-web.zip", out.Bytes())
}

// builder builds CloudVault as it is, but for its version, the key and the web app that it knows,
// and what it does in place of serving.
type builder struct {
	t    *testing.T
	dir  string
	keys []byte
	web  func(version string) release.File
}

func (b *builder) build(version, web, instead string) []byte {
	b.t.Helper()
	overlay := map[string]string{}
	change := func(path, pattern, by string) {
		b.t.Helper()
		path, err := filepath.Abs(filepath.Join("../..", path))
		if err != nil {
			b.t.Fatal(err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			b.t.Fatal(err)
		}
		changed := regexp.MustCompile(pattern).ReplaceAllLiteral(data, []byte(by))
		if bytes.Equal(changed, data) {
			b.t.Fatalf("there is no %s in %s", pattern, path)
		}
		overlay[path] = filepath.Join(b.dir, version+"-"+filepath.Base(path))
		if err := os.WriteFile(overlay[path], changed, 0o600); err != nil {
			b.t.Fatal(err)
		}
	}
	f := b.web(web)
	change("internal/release/keys.pem", `(?s).+`, string(b.keys))
	change("internal/release/web.go", `(?s)\}\{"[^"]*", File\{.*?\}\}`, fmt.Sprintf(`}{%q, File{%q, %d, %q}}`, web, f.Name, f.Size, f.SHA256))
	if instead != "" {
		change("cmd/cloudvault/server.go", `func runServer\(cfg \*config\.Config\) int \{`, "func runServer(cfg *config.Config) int { "+instead+" }\n\nfunc _(cfg *config.Config) int {")
	}
	list, out := filepath.Join(b.dir, version+".json"), filepath.Join(b.dir, version)
	data, err := json.Marshal(map[string]any{"Replace": overlay})
	if err != nil {
		b.t.Fatal(err)
	}
	if err := os.WriteFile(list, data, 0o600); err != nil {
		b.t.Fatal(err)
	}
	if said, err := exec.CommandContext(b.t.Context(), "go", "build", "-overlay", list, "-ldflags", "-s -w -X main.Version="+version+" -X main.Commit=test", "-o", out, ".").CombinedOutput(); err != nil {
		b.t.Fatalf("%v\n%s", err, said)
	}
	program, err := os.ReadFile(out)
	if err != nil {
		b.t.Fatal(err)
	}
	return program
}

// computer is one with a CloudVault, which the command cloudvault leads to and a service of the
// own account runs.
type computer struct {
	t          *testing.T
	home, addr string
	command    string // what the shell runs in place of cloudvault
	env        []string
	off        func()
	again      time.Duration // RestartSec
}

func newComputer(t *testing.T, g *releases, program []byte) *computer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c := &computer{t: t, home: t.TempDir(), addr: ln.Addr().String(), off: func() {}, again: 300 * time.Millisecond}
	_ = ln.Close()
	installed := filepath.Join(c.home, ".local/lib/cloudvault/cloudvault")
	c.write(".local/lib/cloudvault/cloudvault", string(program))
	c.write(".config/systemd/user/cloudvault.service", "[Service]\nExecStart=/usr/bin/env "+installed+" --server\n")
	c.write("bin/systemctl", "#!/bin/sh\ncase \"$*\" in\n*show*) cat \"$HOME/unit\" ;;\n*is-active*) grep -q ActiveState=active \"$HOME/unit\" ;;\n*start*) touch \"$HOME/start\"; sleep 2; grep -q ActiveState=active \"$HOME/unit\" ;; # the first start has ended, or serves\n*) echo \"systemctl $*\" >&2; exit 1 ;;\nesac\n")
	c.write("bin/sudo", "#!/bin/sh\necho 'it asks for the password' >&2; exit 1\n")
	c.write("unit", "ActiveState=inactive\nMainPID=0\n")
	c.write(".local/bin/x", "")
	if err := errors.Join(os.Symlink(installed, filepath.Join(c.home, ".local/bin/cloudvault")), os.Mkdir(filepath.Join(c.home, "run"), 0o700)); err != nil {
		t.Fatal(err)
	}
	c.env = append([]string{"HOME=" + c.home, "PATH=" + c.home + "/bin:" + c.home + "/.local/bin:/usr/bin:/bin", "XDG_RUNTIME_DIR=" + c.home + "/run", "TMPDIR=" + c.home}, g.env...)
	t.Cleanup(func() { c.off() })
	return c
}

func (c *computer) write(name, text string) {
	c.t.Helper()
	path := filepath.Join(c.home, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path+".part", []byte(text), 0o755), os.Rename(path+".part", path)); err != nil {
		c.t.Fatal(err)
	}
}

// says runs a command, and complains when it ends otherwise or does not say all of want.
func (c *computer) says(command, input string, code int, want ...string) {
	c.t.Helper()
	cmd := exec.CommandContext(c.t.Context(), "sh", append([]string{"-c", cmp.Or(c.command, `exec cloudvault "$@"`), "sh"}, strings.Fields(command)...)...)
	cmd.Env, cmd.Stdin = c.env, strings.NewReader(input)
	began := time.Now()
	out, _ := cmd.CombinedOutput()
	c.t.Logf("$ cloudvault %s   (%s)\n%s", command, time.Since(began).Round(time.Second/10), out)
	for _, words := range want {
		if !strings.Contains(string(out), words) {
			c.t.Errorf("cloudvault %s does not say %q", command, words)
		}
	}
	if cmd.ProcessState.ExitCode() != code {
		c.t.Fatalf("cloudvault %s ends with %d, want %d", command, cmd.ProcessState.ExitCode(), code)
	}
}

// boot has the service run what is installed, and start it again as its file says, only sooner.
func (c *computer) boot() {
	ctx, stop := context.WithCancel(context.Background())
	var systemd sync.WaitGroup
	c.off = sync.OnceFunc(func() { stop(); systemd.Wait() })
	systemd.Go(func() {
		for ctx.Err() == nil {
			cmd := exec.CommandContext(ctx, filepath.Join(c.home, ".local/lib/cloudvault/cloudvault"), "--server")
			cmd.Env = append(c.env[:len(c.env):len(c.env)], "INVOCATION_ID=test")
			cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGKILL) }
			var log bytes.Buffer
			cmd.Stdout, cmd.Stderr = &log, &log
			if err := cmd.Start(); err != nil {
				c.t.Errorf("the service does not start: %v", err)
				return
			}
			c.write("unit", fmt.Sprintf("ActiveState=active\nMainPID=%d\nUnitFileState=enabled\n", cmd.Process.Pid))
			_ = cmd.Wait()
			c.write("unit", "ActiveState=activating\nMainPID=0\n")
			c.t.Logf("the server ends with %d, and says last:\n%s", cmd.ProcessState.ExitCode(), log.Bytes()[max(log.Len()-300, 0):])
			if cmd.ProcessState.ExitCode() == 0 {
				return
			}
			time.Sleep(c.again)
		}
	})
}

// halt is a power cut.
func (c *computer) halt() { c.off() }

// runs complains unless version answers with its web app before long, and nothing is left of an update.
func (c *computer) runs(version, web string) {
	c.t.Helper()
	ask := func(path string) string {
		resp, err := http.Get("http://" + c.addr + path)
		if err != nil {
			return ""
		}
		defer resp.Body.Close()
		var body bytes.Buffer
		_, _ = body.ReadFrom(resp.Body)
		return body.String()
	}
	for end := time.Now().Add(90 * time.Second); !strings.Contains(ask("/api/ping"), `"version":"`+version+`"`); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			c.t.Fatalf("%s does not run: %s", version, ask("/api/ping"))
		}
	}
	if got := ask("/"); got != "<html>web app "+web+"</html>" {
		c.t.Errorf("the web app is %s", got)
	}
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		left, _ := filepath.Glob(filepath.Join(c.home, ".local/lib/cloudvault/*"))
		if len(left) == 1 {
			return
		}
		if time.Now().After(end) {
			c.t.Fatalf("there is still %q", left)
		}
	}
}
