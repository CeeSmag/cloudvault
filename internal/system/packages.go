package system

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
)

// packageManager is how one family of systems installs the video tools.
type packageManager struct {
	program string
	ffmpeg  string // the package with ffmpeg and ffprobe
	poppler string // the package with pdftoppm
	install string // a line for the shell, without quotes, that asks nothing; the packages come after it
}

var packageManagers = []packageManager{
	{"apt-get", "ffmpeg", "poppler-utils", "dpkg --force-confold --configure -a; apt-get update; apt-get install -y -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confold"},
	{"zypper", "ffmpeg", "poppler-tools", "zypper --non-interactive install"},
	{"dnf", "ffmpeg-free", "poppler-utils", "dnf install -y"},
	// Never with -y: a new list of packages without an update of the whole system breaks Arch.
	{"pacman", "ffmpeg", "poppler", "pacman -S --needed --noconfirm --noprogressbar"},
}

// installTroubles say in plain words why a package manager failed, where that is known. One
// line may show two of them: then it is the first.
var installTroubles = []struct {
	sign *regexp.Regexp
	says string
}{
	{regexp.MustCompile(`(?i)(could not|couldn't|cannot) (resolve|connect)|temporary failure|(unable|failed) to (fetch|download)|network is unreachable`),
		"nothing could be fetched; look at the internet connection of this computer, then try again"},
	{regexp.MustCompile(`timeout: sending signal`), "it was not done after 30 minutes and was told to end; is the internet connection slow? Trying again goes on with what is there"},
	{regexp.MustCompile(`(?i)not get lock|frontend lock|unable to lock|is locked by|already loaded`), "another program is installing something right now; wait until it is done, then try again"},
	{regexp.MustCompile(`failed retrieving file|database file for`), "the list of packages is too old: update this computer first (sudo pacman -Syu), then try again"},
}

// lookPath finds a program (a variable so that tests choose what is installed).
var lookPath = exec.LookPath

// Tools are the programs for videos and PDF files that CloudVault uses.
type Tools struct {
	Missing  []string // of ffmpeg, ffprobe and pdftoppm
	Packages []string // what brings them
	Manager  string   // the program that installs those, "" when CloudVault knows none here
	install  string
}

// readTools reports which tools are missing, and where they would come from.
func readTools() Tools {
	has := func(program string) bool { _, err := lookPath(program); return err == nil }
	var pm packageManager
	if i := slices.IndexFunc(packageManagers, func(pm packageManager) bool { return has(pm.program) }); i >= 0 {
		pm = packageManagers[i]
	}
	t := Tools{Manager: pm.program, install: pm.install}
	for _, tool := range [][2]string{{"ffmpeg", pm.ffmpeg}, {"ffprobe", pm.ffmpeg}, {"pdftoppm", pm.poppler}} {
		if !has(tool[0]) {
			t.Missing, t.Packages = append(t.Missing, tool[0]), append(t.Packages, tool[1])
		}
	}
	t.Packages = slices.Compact(t.Packages)
	return t
}

// installScript runs a package manager, and reads what it says also when nobody else does any
// more: dpkg gives up when it cannot write.
const installScript = "timeout --verbose 30m sh -c '%s %s' 2>&1 | (cat; cat >/dev/null)"

// InstallTools installs the packages of t, as the user has read them. A package manager that
// is stopped halfway leaves the packages of this computer broken, so it cannot be: it runs as a
// unit of the system, which outlives the login of the user, and after 30 minutes, ten of which
// it may wait for another one, it is told to end, and never killed.
func (Service) InstallTools(ctx context.Context, t Tools) (string, error) {
	switch {
	case len(t.Missing) == 0:
		return "No video tool is known to be missing.", nil
	case t.Manager == "":
		return "", errors.New("CloudVault does not know the package manager of this computer; install ffmpeg and poppler with it yourself")
	}
	said, err := runPrivilegedTo(TaskOutput(ctx), "systemd-run", "--quiet", "--collect", "--wait", "--pipe", "--unit", "cloudvault-tools",
		"env", "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive", "NEEDRESTART_MODE=l", "ZYPP_LOCK_TIMEOUT=600",
		"bash", "-o", "pipefail", "-c", fmt.Sprintf(installScript, t.install, strings.Join(t.Packages, " ")))
	left := readTools().Missing
	switch {
	case len(left) == 0:
		return "The video tools are installed.", nil
	case err != nil:
		for _, line := range slices.Backward(strings.Split(said, "\n")) { // what comes last has ended it
			for _, trouble := range installTroubles {
				if trouble.sign.MatchString(line) {
					return "", errors.New(trouble.says)
				}
			}
		}
		return "", fmt.Errorf("installing the video tools: %w", err)
	}
	return "", fmt.Errorf("%s reported no error, but %s is still missing", t.Manager, strings.Join(left, " and "))
}
