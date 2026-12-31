package system

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// realPrivilegedTo is the runner as it is outside tests: TestMain replaces it.
var realPrivilegedTo = runPrivilegedTo

// The command that takes a while: it never asks, what it says is shown as it comes, and the
// last line is the reason.
func TestRunPrivilegedToNeverAsksAndPassesOnWhatIsSaid(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\"\necho trouble >&2\nexit 3\n"
	if err := os.WriteFile(filepath.Join(dir, "sudo"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	var out bytes.Buffer
	said, err := realPrivilegedTo(&out, "dnf", "install")
	if want := "-n dnf install\ntrouble\n"; said != want || out.String() != want {
		t.Fatalf("said %q, shown %q", said, out.String())
	}
	if err == nil || err.Error() != "trouble" {
		t.Fatalf("the reason: %v", err)
	}
}

// The runners as they are outside tests.
var realPrivileged, realQuiet, realOutput, realReady = runPrivileged, runPrivilegedQuiet, runPrivilegedOutput, sudoReady

// Root runs the command itself: there may be no sudo, and there is no question.
func TestRootNeedsNoSudo(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // without sudo
	prev := geteuid
	t.Cleanup(func() { geteuid = prev })
	mark := filepath.Join(t.TempDir(), "mark")
	runs := map[string]func(...string) error{
		"in the terminal": realPrivileged, "quietly": realQuiet,
		"with its output": func(args ...string) error { _, err := realOutput(args...); return err },
		"as it comes":     func(args ...string) error { _, err := realPrivilegedTo(io.Discard, args...); return err },
	}
	for name, run := range runs {
		geteuid = func() int { return 1000 }
		if err := run("/bin/sh", "-c", ": > "+mark); err == nil || !strings.Contains(err.Error(), "sudo is not installed") {
			t.Errorf("%s, not as root: %v", name, err)
		}
		geteuid = func() int { return 0 }
		if err := run("/bin/sh", "-c", ": > "+mark); err != nil || !fileExists(mark) {
			t.Errorf("%s: %v", name, err)
		}
		_ = os.Remove(mark)
		if err := run("no-such-ufw", "allow"); err == nil || strings.Contains(err.Error(), "sudo") || !strings.Contains(err.Error(), "no-such-ufw") {
			t.Errorf("%s, a command that is missing: %v", name, err)
		}
	}
	if !realReady() {
		t.Error("root is asked for a password")
	}
}

// The dashboard cannot answer a sudo that asks again, right after the password was given. It
// says where the same can be done.
func TestSudoThatAsksEveryTime(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	t.Setenv("LC_ALL", "de_DE.UTF-8")
	for _, says := range []string{"a password is required", "interactive authentication is required"} {
		script := "#!/bin/sh\n[ \"$LC_ALL\" = C ] || says='Ein Passwort ist notwendig'\necho \"sudo: ${says:-" + says + "}\" >&2\nexit 1\n"
		if err := os.WriteFile(filepath.Join(bin, "sudo"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		_, toErr := realPrivilegedTo(io.Discard, "true")
		_, outErr := realOutput("true")
		for _, err := range []error{realQuiet("true"), toErr, outErr} {
			if err == nil || !strings.Contains(err.Error(), "asks for it every time") || !strings.Contains(err.Error(), "cloudvault start") || !strings.Contains(err.Error(), "cloudvault service boot on") {
				t.Errorf("%s: %v", says, err)
			}
		}
	}
}

// taskOutput collects what actions write for the user.
func taskOutput(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	prev := TaskOutput
	TaskOutput = func(context.Context) io.Writer { return &out }
	t.Cleanup(func() { TaskOutput = prev })
	return &out
}

// programs makes the named programs be there. The package manager says what is given, and
// installs everything when brings is set. It returns the commands that ran.
func programs(t *testing.T, there []string, said string, failed error, brings bool) *[]string {
	t.Helper()
	prevPath, prevRun := lookPath, runPrivilegedTo
	t.Cleanup(func() { lookPath, runPrivilegedTo = prevPath, prevRun })
	lookPath = func(name string) (string, error) {
		if slices.Contains(there, name) {
			return "/usr/bin/" + name, nil
		}
		return "", errors.New("not found")
	}
	ran := &[]string{}
	runPrivilegedTo = func(out io.Writer, args ...string) (string, error) {
		*ran = append(*ran, strings.Join(args, " "))
		if brings {
			there = append(there, "ffmpeg", "ffprobe", "pdftoppm")
		}
		_, _ = io.WriteString(out, said)
		return said, failed
	}
	return ran
}

func TestInstallToolsOnEachSystem(t *testing.T) {
	const run = "systemd-run --quiet --collect --wait --pipe --unit cloudvault-tools env LC_ALL=C DEBIAN_FRONTEND=noninteractive NEEDRESTART_MODE=l ZYPP_LOCK_TIMEOUT=600 " +
		"bash -o pipefail -c timeout --verbose 30m sh -c '%s' 2>&1 | (cat; cat >/dev/null)"
	tests := map[string]struct {
		there []string
		runs  string
	}{
		"Debian":              {[]string{"apt-get"}, "dpkg --force-confold --configure -a; apt-get update; apt-get install -y -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confold ffmpeg poppler-utils"},
		"Fedora":              {[]string{"dnf"}, "dnf install -y ffmpeg-free poppler-utils"},
		"openSUSE":            {[]string{"zypper"}, "zypper --non-interactive install ffmpeg poppler-tools"},
		"Arch":                {[]string{"pacman"}, "pacman -S --needed --noconfirm --noprogressbar ffmpeg poppler"},
		"Arch, only PDF":      {[]string{"pacman", "ffmpeg", "ffprobe"}, "pacman -S --needed --noconfirm --noprogressbar poppler"},
		"Arch, only ffprobe":  {[]string{"pacman", "ffmpeg", "pdftoppm"}, "pacman -S --needed --noconfirm --noprogressbar ffmpeg"},
		"everything is there": {[]string{"pacman", "ffmpeg", "ffprobe", "pdftoppm"}, ""},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			ran, out := programs(t, tc.there, "Unpacking\n", nil, true), taskOutput(t)
			for range 2 { // the second time there is nothing to do
				if msg, err := (Service{}).InstallTools(t.Context(), readTools()); err != nil || msg == "" {
					t.Fatalf("%q %v", msg, err)
				}
			}
			if tc.runs == "" && len(*ran) > 0 || tc.runs != "" && !slices.Equal(*ran, []string{fmt.Sprintf(run, tc.runs)}) {
				t.Fatalf("ran %q", *ran)
			}
			if tc.runs != "" && out.String() != "Unpacking\n" {
				t.Fatal("the user does not see what is going on")
			}
		})
	}
}

func TestInstallToolsSaysWhyNot(t *testing.T) {
	failed := errors.New("exit status 100")
	tests := map[string]struct {
		manager, said string
		err           error
		want          string
	}{
		"apt is locked":     {"apt-get", "E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 4242 (unattended-upgr)\n", failed, "another program is installing"},
		"old apt is locked": {"apt-get", "E: Unable to acquire the dpkg frontend lock (/var/lib/dpkg/lock-frontend), is another process using it?\n", failed, "another program is installing"},
		"zypper is locked":  {"zypper", "System management is locked by the application with pid 4242 (zypper).\n", failed, "another program is installing"},
		"pacman is locked":  {"pacman", "error: failed to init transaction (unable to lock database)\nerror: could not lock database: File exists\n", failed, "another program is installing"},
		"it took too long":  {"dnf", "timeout: sending signal TERM to command 'sh'\n", failed, "30 minutes"},
		"an old Arch":       {"pacman", "error: failed retrieving file 'ffmpeg-1.pkg.tar.zst' from mirror : The requested URL returned error: 404\n", failed, "update this computer first"},
		"the lock was free again, but there is no network": {"apt-get", "Waiting for cache lock: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 4242 (apt)\nReading package lists...\nW: Failed to fetch http://deb.example.com/dists/trixie/InRelease  Temporary failure resolving 'deb.example.com'\nE: Unable to locate package ffmpeg\n", failed, "internet connection"},
		"there was no network, and then it is locked":      {"apt-get", "W: Failed to fetch http://deb.example.com/dists/trixie/InRelease  Temporary failure resolving 'deb.example.com'\nE: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 4242 (apt)\n", failed, "another program is installing"},
		"our own is still at it":                           {"apt-get", "Failed to start transient service unit: Unit cloudvault-tools.service was already loaded or has a fragment file.\n", failed, "another program is installing"},
		"no list on Arch":                                  {"pacman", "warning: database file for 'core' does not exist (use '-Sy' to download)\nerror: target not found: ffmpeg\nerror: target not found: poppler\n", failed, "update this computer first"},
		"something else":                                   {"dnf", "No match for argument\n", failed, "installing the video tools: exit status 100"},
		"it only says it did":                              {"dnf", "Complete!\n", nil, "ffmpeg and ffprobe and pdftoppm is still missing"},
		"an unknown system":                                {"", "", nil, "install ffmpeg and poppler with it yourself"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			programs(t, []string{tc.manager}, tc.said, tc.err, false)
			if msg, err := (Service{}).InstallTools(t.Context(), readTools()); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%q %v, want %q", msg, err, tc.want)
			}
		})
	}
}

// What the five systems have printed without a network, but for the names of the servers. Only
// the first line of Ubuntu is that of Debian, which has the same program.
func TestWithoutANetworkItSaysSo(t *testing.T) {
	for manager, said := range map[string][]string{
		"apt-get": {`W: Failed to fetch mirror+file:/etc/apt/mirrors/debian.list/dists/trixie/InRelease  Temporary failure resolving 'mirror.example.org'
W: Some index files failed to download. They have been ignored, or old ones used instead.
Reading package lists...
Ign:2 https://mirror.example.org/debian trixie/main amd64 poppler-data all 0.4.12-1
E: Unable to fetch some archives, maybe run apt-get update or try with --fix-missing?`,
			`W: Failed to fetch http://mirror.example.org/ubuntu/dists/resolute/InRelease  Temporary failure resolving 'mirror.example.org'
Reading package lists...
Building dependency tree...
Reading state information...
E: Unable to locate package ffmpeg`},
		"dnf": {`[290/290] Total                         100% |   0.0   B/s |   0.0   B |  00m00s
Failed to download packages
 Librepo error: Curl error (6): Could not resolve hostname for https://mirror.example.org/metalink?repo=updates-released-f45&arch=x86_64 [Could not resolve host: mirror.example.org]`},
		"zypper": {`Preloading: libva2-2.24.1-1.2.x86_64.rpm [Could not resolve host: mirror.example.org]
Preloading: libvmaf3-3.2.1-1.2.x86_64.rpm [Could not resolve host: mirror.example.org]
done]
Installation has completed with error.`},
		"pacman": {`error: failed retrieving file 'opus-1.6.1-1-x86_64.pkg.tar.zst' from mirror.example.org : Could not resolve host: mirror.example.org
warning: failed to retrieve some files
error: failed to commit transaction (failed to retrieve some files)
Errors occurred, no packages were upgraded.`},
	} {
		for _, said := range said {
			programs(t, []string{manager}, said+"\n", errors.New("exit status 1"), false)
			if _, err := (Service{}).InstallTools(t.Context(), readTools()); err == nil || !strings.Contains(err.Error(), "internet connection") {
				t.Errorf("%s: %v", manager, err)
			}
		}
	}
}

// Whoever closes the terminal reads no more of what the package manager says. It goes on, and
// is not even told: dpkg gives up when it cannot write.
func TestThePackageManagerOutlivesItsReader(t *testing.T) {
	programs(t, []string{"dnf"}, "", nil, true)
	var args []string
	record := runPrivilegedTo
	runPrivilegedTo = func(out io.Writer, all ...string) (string, error) { args = all; return record(out, all...) }
	if _, err := (Service{}).InstallTools(t.Context(), readTools()); err != nil {
		t.Fatal(err)
	}
	i := slices.Index(args, "bash")
	if i < 0 {
		t.Fatalf("ran %q", args)
	}
	bin := t.TempDir()
	dnf := filepath.Join(bin, "dnf")
	if err := os.WriteFile(dnf, []byte(`#!/bin/sh
for i in $(seq 20000); do echo "Unpacking $i" || : >"$0.broken"; done
: >"$0.done"
exit 7
`), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	cmd := exec.Command(args[i], args[i+1:]...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(out, make([]byte, 9)); err != nil {
		t.Fatal(err)
	}
	_ = out.Close()
	if err := cmd.Wait(); err == nil || err.Error() != "exit status 7" {
		t.Errorf("its result: %v", err)
	}
	if !fileExists(dnf+".done") || fileExists(dnf+".broken") {
		t.Errorf("to its end: %v, it could not write: %v", fileExists(dnf+".done"), fileExists(dnf+".broken"))
	}
}

// It counts whether the tools are there, whatever the last word was.
func TestInstallToolsGoesByTheTools(t *testing.T) {
	programs(t, []string{"apt-get"}, "dpkg: error writing to '<standard output>': Broken pipe\n", errors.New("exit status 100"), true)
	if msg, err := (Service{}).InstallTools(t.Context(), readTools()); err != nil || !strings.Contains(msg, "installed") {
		t.Errorf("%q %v", msg, err)
	}
}

// Where sudo asks for the password of root (openSUSE), %p names root, and %u would not.
func TestTheQuestionNamesWhosePasswordItIs(t *testing.T) {
	if !strings.Contains(sudoPrompt, "Password for %p: ") {
		t.Errorf("%q", sudoPrompt)
	}
}

// What the user has read is what happens, also when another tool has gone since.
func TestInstallToolsInstallsWhatWasShown(t *testing.T) {
	ran := programs(t, []string{"dnf", "ffmpeg", "ffprobe"}, "", nil, true)
	shown := readTools()
	lookPath = func(string) (string, error) { return "", errors.New("not found") }
	if _, err := (Service{}).InstallTools(t.Context(), shown); err == nil || len(*ran) != 1 || !strings.Contains((*ran)[0], "'dnf install -y poppler-utils'") {
		t.Fatalf("%v, ran %q", err, *ran)
	}
	if msg, err := (Service{}).InstallTools(t.Context(), Tools{}); err != nil || len(*ran) != 1 || !strings.Contains(msg, "known") {
		t.Fatalf("nobody has looked yet: %q %v, ran %q", msg, err, *ran)
	}
}
