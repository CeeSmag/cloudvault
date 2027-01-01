package release

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// throwAwayKey is a key for one test, and its public half as keys.pem has it.
func throwAwayKey(t *testing.T) (ed25519.PrivateKey, []byte) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return private, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

func goodList() List {
	hash := strings.Repeat("ab", 32)
	return List{
		Version: "2027.1.5.2", News: []string{"The first one."},
		Files: map[string]File{
			"linux-amd64": {"cloudvault-linux-amd64", 47, hash},
			"linux-arm64": {"cloudvault-linux-arm64", 45, hash},
		},
	}
}

func marshal(t *testing.T, l List) []byte {
	t.Helper()
	data, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// signed is a release.txt.
func signed(list, signature []byte) []byte {
	return append([]byte(base64.StdEncoding.EncodeToString(signature)+"\n"), list...)
}

func TestOnlyASignedListIsOpened(t *testing.T) {
	private, public := throwAwayKey(t)
	second, secondPublic := throwAwayKey(t)
	stranger, _ := throwAwayKey(t)
	standIn := []byte("Stand-in: no key yet.\n")
	both := append(append(bytes.Clone(standIn), public...), secondPublic...)
	list := marshal(t, goodList())
	signature := ed25519.Sign(private, list)

	for name, by := range map[string][]byte{"the key": signature, "the second key": ed25519.Sign(second, list)} {
		if l, err := open(both, signed(list, by)); err != nil || l.Version != "2027.1.5.2" || l.News[0] != "The first one." || l.Files[Computer] != goodList().Files[Computer] {
			t.Errorf("signed with %s: %+v, %v", name, l, err)
		}
	}
	for i := range signed(list, signature) {
		changed := signed(list, signature)
		changed[i] ^= 1
		if _, err := open(both, changed); err == nil {
			t.Fatalf("byte %d was changed, and it is opened", i)
		}
	}
	wrong := bytes.Clone(signature)
	wrong[9] ^= 1
	for name, tc := range map[string]struct{ keys, signature []byte }{
		"a wrong signature":                 {both, wrong},
		"no signature":                      {both, nil},
		"half a signature":                  {both, signature[:32]},
		"a key that nobody knows":           {both, ed25519.Sign(stranger, list)},
		"a key that is known no longer":     {secondPublic, signature},
		"the stand-in in place of a key":    {standIn, signature},
		"no key at all":                     {nil, signature},
		"a key that is none, in its place":  {bytes.Replace(public, []byte("MCow"), []byte("MCox"), 1), signature},
		"the signature with something more": {both, append(bytes.Clone(signature), 0)},
	} {
		if l, err := open(tc.keys, signed(list, tc.signature)); err == nil || l.Version != "" {
			t.Errorf("%s: opened: %+v", name, l)
		}
	}
	// There may be several signatures, for other keys or of kinds that nobody has thought of yet.
	right, unknown := base64.StdEncoding.EncodeToString(signature), base64.StdEncoding.EncodeToString(ed25519.Sign(stranger, list))
	for line, want := range map[string]bool{
		right + " " + unknown: true, unknown + " " + right: true, "mldsa:abc *  " + right + " ": true,
		unknown + " " + unknown: false, "mldsa:abc *": false, right + "," + unknown: false,
	} {
		if l, err := open(both, append([]byte(line+"\n"), list...)); (err == nil) != want || (l.Version != "") != want {
			t.Errorf("%s: %+v, %v", line, l, err)
		}
	}
	for name, text := range map[string][]byte{"nothing": nil, "a list alone": list, "a line alone": signed(nil, signature), "a page of GitHub": []byte("<!DOCTYPE html>\n<html>\n")} {
		if l, err := open(both, text); err == nil || l.Version != "" {
			t.Errorf("%s: opened: %+v", name, l)
		}
	}
}

func TestASignedListHasToBeComplete(t *testing.T) {
	private, public := throwAwayKey(t)
	other := "linux-arm64"
	if Computer == other {
		other = "linux-amd64"
	}
	for name, spoil := range map[string]func(*List){
		"no version":                 func(l *List) { l.Version = "" },
		"a version of a developer":   func(l *List) { l.Version = "0.0.0-dev" },
		"a version not committed":    func(l *List) { l.Version += "-dirty" },
		"no files":                   func(l *List) { l.Files = nil },
		"none for this computer":     func(l *List) { delete(l.Files, Computer) },
		"a file of another computer": func(l *List) { l.Files[Computer] = l.Files[other] },
		"a file without a size":      func(l *List) { l.Files[Computer] = File{"cloudvault-" + Computer, 0, strings.Repeat("ab", 32)} },
		"a file that nobody can hold": func(l *List) {
			l.Files[Computer] = File{"cloudvault-" + Computer, maxProgram + 1, strings.Repeat("ab", 32)}
		},
		"a file without a fingerprint": func(l *List) { l.Files[Computer] = File{"cloudvault-" + Computer, 47, ""} },
		"half a fingerprint":           func(l *List) { l.Files[Computer] = File{"cloudvault-" + Computer, 47, strings.Repeat("ab", 16)} },
		"a fingerprint that is none":   func(l *List) { l.Files[Computer] = File{"cloudvault-" + Computer, 47, strings.Repeat("zz", 32)} },
	} {
		l := goodList()
		spoil(&l)
		list := marshal(t, l)
		if l, err := open(public, signed(list, ed25519.Sign(private, list))); err == nil || l.Version != "" {
			t.Errorf("%s: opened: %+v", name, l)
		}
	}
	if _, err := open(public, signed([]byte("{"), ed25519.Sign(private, []byte("{")))); err == nil {
		t.Error("what is no list is opened")
	}
}

// This CloudVault opens the lists of versions that nobody has thought of yet: what is there for
// others is nothing to it, or it could never be updated.
func TestAListOfALaterVersionIsOpened(t *testing.T) {
	private, public := throwAwayKey(t)
	for what, by := range map[string]string{
		`{"version"`: `{"since":"2027.1.1.1","version"`,
		`"files":{`:  `"files":{"web":["1.0.0","cloudvault-web.zip"],"linux-riscv64":{"name":7,"size":"47"},"all":null,`,
		`"size":`:    `"packed":{"xz":3},"size":`,
	} {
		list := []byte(strings.Replace(string(marshal(t, goodList())), what, by, 1))
		if got, err := open(public, signed(list, ed25519.Sign(private, list))); err != nil || got.Files[Computer] != goodList().Files[Computer] {
			t.Errorf("everything for this computer is there: %+v, %v\n%s", got, err, list)
		}
	}
}

func TestNewer(t *testing.T) {
	for _, tc := range []struct {
		than, version string
		want          bool
	}{
		{"2027.1.5.2", "2027.1.5.3", true},
		{"2027.1.5.9", "2027.1.5.10", true},
		{"2027.1.31.14", "2027.2.1.1", true},
		{"2026.12.31.14", "2027.1.1.1", true},
		{"2027.1.5.2", "2027.1.5.2", false},
		{"2027.1.5.10", "2027.1.5.9", false},
		{"2027.1.1.1", "2026.12.31.14", false},
		{"0.0.0-dev", "2027.1.5.2", false},
		{"2027.1.5.1-dirty", "2027.1.5.2", false},
		{"2027.1.5.1", "2027.1.5.2-dirty", false},
		{"2027.1.5.1", "0.0.0-dev", false},
		{"", "2027.1.5.2", false},
		{"2027.1.5.1", "", false},
		{"2027.1.5.1", "2027.1.6", false},
		{"2027.1.5.1", "2027.1.5.1.1", false},
		{"2027.1.5.1", "2027.01.6.1", false},
		{"2027.1.5.1", "2027.1.+6.1", false},
		{"2027.1.5.1", "2027.1.6.-1", false},
		{"0.0.0.0", "2027.1.5.2", false},
		{"2027.1.5.1", "2027.1.6.1\n", false},
		{"2027.1.5.1", "99999999999999999999.1.1.1", false},
	} {
		if got := Newer(tc.than, tc.version); got != tc.want {
			t.Errorf("Newer(%q, %q) = %v", tc.than, tc.version, got)
		}
	}
}

// What scripts/release.sh makes and signs is what this package opens, and nothing it says or
// leaves behind has the private half of the key.
func TestTheScriptMakesASignedList(t *testing.T) {
	for _, tool := range []string{"bash", "git", "jq", "openssl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	repo, out := t.TempDir(), t.TempDir()
	home := t.TempDir()
	keysFile, keyFile := filepath.Join(repo, "internal/release/keys.pem"), filepath.Join(home, "release.key")
	env := append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_COMMITTER_DATE=2027-01-05T08:00:00Z")
	run := func(more string, args ...string) (string, error) {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir, cmd.Env = repo, append(env[:len(env):len(env)], more)
		said, err := cmd.CombinedOutput()
		return string(said), err
	}
	must := func(more string, args ...string) string {
		t.Helper()
		said, err := run(more, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, said)
		}
		return said
	}
	read := func(path string) []byte {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"scripts", "internal/release"} {
		if err := os.MkdirAll(filepath.Join(repo, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"scripts/release.sh", "scripts/version.sh", "internal/release/keys.pem"} {
		write(filepath.Join(repo, f), string(read(filepath.Join("../..", f))))
	}
	write(keysFile, "Stand-in: no key yet.\n")
	write(filepath.Join(out, "cloudvault-linux-amd64"), "a program")
	write(filepath.Join(out, "cloudvault-linux-arm64"), "a smaller one")
	commit := func() {
		t.Helper()
		must("", "git", "add", ".")
		must("", "git", "commit", "-q", "-m", "c")
	}
	must("", "git", "init", "-q", "-b", "main")
	commit()

	webFile := filepath.Join(repo, "internal/release/web.go")
	write(webFile, `SHA256: "`+strings.Repeat("0", 64)+`"`)
	news := ` Says "hello" & $HOME; ;Knows ümlauts `
	if said, err := run("", "bash", "scripts/release.sh", "list", out, news); err == nil || !strings.Contains(said, "no key") {
		t.Errorf("a list without a key that could sign it: %s", said)
	}
	said := must("", "bash", "scripts/release.sh", "key", keyFile)
	if said, err := run("", "bash", "scripts/release.sh", "list", out, news); err == nil || !strings.Contains(said, "web app") {
		t.Errorf("a list, and the web app is still the stand-in: %s", said)
	}
	write(webFile, `SHA256: "`+strings.Repeat("ab", 32)+`"`)
	commit()
	private := string(read(keyFile))
	if fi, err := os.Stat(keyFile); err != nil || fi.Mode().Perm() != 0o600 || !strings.Contains(private, "PRIVATE KEY") {
		t.Fatalf("the key: %v, %v", fi.Mode(), err)
	}
	if said2, err := run("", "bash", "scripts/release.sh", "key", keyFile); err == nil || string(read(keyFile)) != private {
		t.Errorf("a key that is there was made anew: %s", said2)
	}
	if said, err := run("", "bash", "scripts/release.sh", "key", filepath.Join(repo, "release.key")); err == nil {
		t.Errorf("the key lies in the repository, where it would be published: %s", said)
	}

	said += must("", "bash", "scripts/release.sh", "list", out, news)
	said += must("RELEASE_KEY="+private, "bash", "scripts/release.sh", "sign", out)
	list := read(filepath.Join(out, "release.txt"))
	l, err := open(read(keysFile), list)
	if err != nil {
		t.Fatalf("%v\n%s", err, list)
	}
	if l.Version != "2027.1.5.2" || strings.Join(l.News, "|") != `Says "hello" & $HOME|Knows ümlauts` {
		t.Errorf("the list: %s", list)
	}
	hash := sha256.Sum256([]byte("a smaller one"))
	if all := everyFile(t, list); len(all) != 2 || all["linux-arm64"] != (File{"cloudvault-linux-arm64", 13, hex.EncodeToString(hash[:])}) {
		t.Errorf("the files: %+v", all)
	}
	for line := range strings.Lines(private) {
		if line = strings.TrimSpace(line); !strings.HasPrefix(line, "---") && strings.Contains(said+string(list)+string(read(keysFile)), line) {
			t.Error("the private half of the key was told")
		}
	}

	// What may be published is what the signed list names, and nothing that lies beside it.
	publish := func() (string, error) { return run("", "bash", "scripts/release.sh", "check", out) }
	write(filepath.Join(out, "something-else"), "x")
	const names = "cloudvault-linux-amd64\ncloudvault-linux-arm64\nrelease.txt\n"
	if said, err := publish(); err != nil || said != names {
		t.Errorf("to be published: %q, %v", said, err)
	}
	for _, name := range []string{"cloudvault-linux-arm64", "release.txt"} {
		right := string(read(filepath.Join(out, name)))
		write(filepath.Join(out, name), right+" ")
		if said, err := publish(); err == nil || strings.Contains(said, "amd64\n") {
			t.Errorf("%s was changed, and is published: %s", name, said)
		}
		write(filepath.Join(out, name), right)
	}
	write(filepath.Join(out, "release.txt"), "A"+string(list))
	if said, err := publish(); err == nil {
		t.Errorf("the signature was changed, and it is published: %s", said)
	}
	line, rest, _ := strings.Cut(string(list), "\n")
	write(filepath.Join(out, "release.txt"), "mldsa:abc * "+line+"\n"+rest)
	if said, err := publish(); err != nil || said != names {
		t.Errorf("one of several signatures is right: %q, %v", said, err)
	}
	write(filepath.Join(out, "release.txt"), string(list))
	spare := filepath.Join(home, "spare.key")
	must("", "bash", "scripts/release.sh", "key", spare)
	must("RELEASE_KEY="+string(read(spare)), "bash", "scripts/release.sh", "sign", out)
	if said, err := publish(); err != nil || said != names {
		t.Errorf("signed with the spare: %q, %v", said, err)
	}

	// A key that no CloudVault knows signs nothing, and neither is a list made of what is not committed.
	strangers := filepath.Join(home, "stranger.key")
	must("", "openssl", "genpkey", "-algorithm", "ed25519", "-out", strangers)
	for _, key := range []string{"", "nonsense", string(read(strangers))} {
		if said, err := run("RELEASE_KEY="+key, "bash", "scripts/release.sh", "sign", out); err == nil {
			t.Errorf("signed with a key that is not in keys.pem: %s", said)
		}
	}
	write(filepath.Join(repo, "new.txt"), "not committed")
	if said, err := run("", "bash", "scripts/release.sh", "list", out, news); err == nil {
		t.Errorf("a list of what is not committed: %s", said)
	}
}

// everyFile is what a release.txt says of all kinds of computer.
func everyFile(t *testing.T, text []byte) map[string]File {
	t.Helper()
	var l struct{ Files map[string]File }
	_, list, _ := bytes.Cut(text, []byte("\n"))
	if err := json.Unmarshal(list, &l); err != nil {
		t.Fatal(err)
	}
	return l.Files
}

// Every key in the code is one: a line that is lost would go unnoticed until the next release.
// There is one in use and a spare; a third would be one that should be gone.
func TestTheKeysInTheCode(t *testing.T) {
	if begun, usable := bytes.Count(keys, []byte("BEGIN")), len(known(keys)); begun != usable || usable > 2 {
		t.Errorf("%d keys in keys.pem, of which %d can be used, and there may be two", begun, usable)
	}
	list := marshal(t, goodList())
	private, _ := throwAwayKey(t)
	if _, err := Open(signed(list, ed25519.Sign(private, list))); err == nil {
		t.Error("a key that nobody knows opens a list")
	}
}

// For .github/workflows/release.yml, before anything is published: this CloudVault opens the
// list with the keys it has, and the files are the ones in the list.
func TestTheReleaseThatIsBeingMade(t *testing.T) {
	dir := os.Getenv("CLOUDVAULT_RELEASE_DIR")
	if dir == "" {
		t.Skip("CLOUDVAULT_RELEASE_DIR is not set")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	list, err := root.ReadFile("release.txt")
	if err != nil {
		t.Fatal(err)
	}
	l, err := Open(list)
	all := everyFile(t, list)
	if err != nil || len(all) != 2 || len(l.News) == 0 {
		t.Fatalf("%v\n%s", err, list)
	}
	for _, f := range all {
		data, err := root.ReadFile(f.Name)
		if hash := sha256.Sum256(data); err != nil || int64(len(data)) != f.Size || hex.EncodeToString(hash[:]) != f.SHA256 {
			t.Errorf("%s is not the file in the list: %v", f.Name, err)
		}
	}
}

// In the workflow, who may write to the repository or sees the key runs no code of others: no
// tests, whose libraries could change what is signed or published.
func TestWhoMayPublishRunsNoCodeOfOthers(t *testing.T) {
	data, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	trusted := 0
	for _, job := range regexp.MustCompile(`(?m)^  [a-z]+:$`).Split(string(data), -1) {
		if !strings.Contains(job, ": write") && !strings.Contains(job, "secrets.") {
			continue
		}
		trusted++
		if m := regexp.MustCompile(`go test|setup-go|npm|build\.sh|go run`).FindString(job); m != "" {
			t.Errorf("%s in\n%s", m, job)
		}
	}
	if trusted != 2 {
		t.Errorf("%d jobs may write or see the key, and those that sign and publish are two", trusted)
	}
}
