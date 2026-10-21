package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// versionRepo is a throwaway git repository for scripts/version.sh. Git runs
// with an empty configuration so nothing of the real system is read.
type versionRepo struct {
	t   *testing.T
	dir string
	env []string
}

func newVersionRepo(t *testing.T) *versionRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not installed")
	}
	r := &versionRepo{t: t, dir: t.TempDir()}
	r.env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + r.dir,
		// The script must not depend on the local zone.
		"TZ=Asia/Riyadh",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
	}
	r.git("init", "-q", "-b", "main")
	return r
}

func (r *versionRepo) git(args ...string) string {
	r.t.Helper()
	return r.gitEnv(nil, args...)
}

func (r *versionRepo) gitEnv(extra []string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(append([]string{}, r.env...), extra...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commitAt makes a commit whose committer date is the given RFC 3339 time.
func (r *versionRepo) commitAt(when string) {
	r.t.Helper()
	f := filepath.Join(r.dir, "f.txt")
	prev, _ := os.ReadFile(f)
	if err := os.WriteFile(f, append(prev, 'x'), 0644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", "f.txt")
	r.gitEnv([]string{"GIT_AUTHOR_DATE=" + when, "GIT_COMMITTER_DATE=" + when}, "commit", "-q", "-m", "c")
}

func (r *versionRepo) version() (string, error) {
	r.t.Helper()
	cmd := exec.Command("bash", filepath.Join("..", "..", "scripts", "version.sh"), r.dir)
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (r *versionRepo) want(want string) {
	r.t.Helper()
	got, err := r.version()
	if err != nil || got != want {
		r.t.Fatalf("version = %q (err %v), want %q", got, err, want)
	}
}

func TestVersionCountsCommitsPerUTCDay(t *testing.T) {
	r := newVersionRepo(t)
	r.commitAt("2026-10-19T08:00:00Z")
	r.want("2026.10.19.1")
	r.commitAt("2026-10-19T09:30:00Z")
	r.want("2026.10.19.2")
	r.commitAt("2026-10-19T23:59:59Z")
	r.want("2026.10.19.3")
	r.commitAt("2026-10-20T00:00:00Z")
	r.want("2026.10.20.1")
}

func TestVersionHasNoZeroPadding(t *testing.T) {
	r := newVersionRepo(t)
	r.commitAt("2027-03-05T12:00:00Z")
	r.want("2027.3.5.1")
}

// The date is UTC whatever the zone of the committer.
func TestVersionDateIsUTC(t *testing.T) {
	r := newVersionRepo(t)
	// 23:30 on the 19th in UTC-5 is already the 20th in UTC.
	r.commitAt("2026-10-19T23:30:00-05:00")
	r.want("2026.10.20.1")
	// 01:00 on the 20th in UTC+3 is still the 19th in UTC.
	r2 := newVersionRepo(t)
	r2.commitAt("2026-10-20T01:00:00+03:00")
	r2.want("2026.10.19.1")
}

func TestVersionMarksUncommittedChangesDirty(t *testing.T) {
	r := newVersionRepo(t)
	r.commitAt("2026-10-19T08:00:00Z")
	if err := os.WriteFile(filepath.Join(r.dir, "f.txt"), []byte("changed"), 0644); err != nil {
		t.Fatal(err)
	}
	r.want("2026.10.19.1-dirty")
	r.git("checkout", "--", "f.txt")
	if err := os.WriteFile(filepath.Join(r.dir, "new.txt"), []byte("untracked"), 0644); err != nil {
		t.Fatal(err)
	}
	r.want("2026.10.19.1-dirty")
}

// graphify-out/ is rewritten by a hook after every commit, so changes in it
// (edited, new and untracked files) must not make a build dirty.
func TestVersionIgnoresGeneratedGraphifyOutput(t *testing.T) {
	r := newVersionRepo(t)
	out := filepath.Join(r.dir, "graphify-out")
	if err := os.MkdirAll(out, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "graph.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	r.git("add", "graphify-out/graph.json")
	r.gitEnv([]string{"GIT_AUTHOR_DATE=2026-10-19T08:00:00Z", "GIT_COMMITTER_DATE=2026-10-19T08:00:00Z"}, "commit", "-q", "-m", "c")
	r.want("2026.10.19.1")

	if err := os.WriteFile(filepath.Join(out, "graph.json"), []byte(`{"changed":1}`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(out, "2026-10-19"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(out, "2026-10-19", "backup.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	r.want("2026.10.19.1")

	// Anything else still counts, next to the ignored folder.
	if err := os.WriteFile(filepath.Join(r.dir, "new.txt"), []byte("untracked"), 0644); err != nil {
		t.Fatal(err)
	}
	r.want("2026.10.19.1-dirty")
}

func TestVersionOutsideGitIsDev(t *testing.T) {
	r := newVersionRepo(t)
	empty := t.TempDir()
	cmd := exec.Command("bash", filepath.Join("..", "..", "scripts", "version.sh"), empty)
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "0.0.0-dev" {
		t.Fatalf("not a repository: %q (err %v), want 0.0.0-dev", out, err)
	}
	// A repository without any commit has no version either.
	r.want("0.0.0-dev")
}

// A shallow clone has lost the commits it would have to count.
func TestVersionRefusesShallowClone(t *testing.T) {
	r := newVersionRepo(t)
	r.commitAt("2026-10-19T08:00:00Z")
	r.commitAt("2026-10-19T09:00:00Z")
	shallow := filepath.Join(t.TempDir(), "shallow")
	r.git("clone", "-q", "--depth", "1", "file://"+r.dir, shallow)

	cmd := exec.Command("bash", filepath.Join("..", "..", "scripts", "version.sh"), shallow)
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "shallow") {
		t.Fatalf("shallow clone: %q (err %v), want a refusal", out, err)
	}
}

// What build.sh passes on must match the layout the rule documents.
func TestVersionHasTheDocumentedShape(t *testing.T) {
	r := newVersionRepo(t)
	r.commitAt("2026-12-31T22:00:00Z")
	got, err := r.version()
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(got, ".")
	if len(parts) != 4 || parts[0] != "2026" || parts[1] != "12" || parts[2] != "31" || parts[3] != "1" {
		t.Fatalf("version %q is not YYYY.M.D.N", got)
	}
}
