package system

// A new version of CloudVault: whether there is one, and putting it in the place of this one.
//
// The new program is fetched to a folder beside the installed one, and has to run there first.
// Then the installed one is kept as cloudvault.old, and the new one takes its place in one go.
// Whoever does this may be gone by then, as after a power cut, so the new one looks after the
// rest: a server that starts beside an .old makes it .tried, and removes it when it has served
// for some seconds. One that finds a .tried did not come so far the last time, and puts it back.

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/fsatomic"
	"cloudvault/internal/release"
	"cloudvault/internal/rows"
	"cloudvault/internal/termstyle"
)

// look asks for the newest version (a variable so that no test asks GitHub).
var look = release.Look

// fetchLimit is how long the download may take as a whole: in the dashboard nobody can stop it.
var fetchLimit = time.Hour

// The steps of an update after the download.
const (
	stepTry     = "Verify the new binary"
	stepRestart = "Restart the service"
	stepWatch   = "Run health check"
)

// Update is what is known of a new version.
type Update struct {
	Now    string    // the version of this cloud
	New    string    // a newer one, "" when none is known
	News   []string  // what is new in it
	Size   string    // how large it is
	ByHand string    // what to do where CloudVault does not install it by itself, "" where it does
	Failed bool      // it was installed, and the version of before came back
	On     bool      // the server looks every day, and the owner is told
	Looked time.Time // when somebody has looked last
}

// Told is the new version for somebody who has not asked for it.
func (u Update) Told() string {
	if !u.On {
		return ""
	}
	return u.New
}

// notRun is all that is known of a version that Failed: from a power cut nobody can tell it.
const notRun = "This version was installed before and failed to start. A power loss during the update can also be the cause. You can install it again."

// Question is what the owner reads before a yes. Where it cannot be installed it says why.
func (u Update) Question() []string {
	var lines []string
	if u.Failed {
		lines = []string{notRun, ""}
	}
	lines = append(lines, "Release notes:")
	for _, news := range u.News {
		lines = append(lines, "- "+news)
	}
	if u.ByHand != "" {
		return append(lines, "", u.ByHand)
	}
	return append(lines, "", "Download: "+u.Size+" from github.com, plus the web app if its version changes.",
		"", "A running service restarts: a few seconds of downtime, active uploads and streams are interrupted. Files and configuration are kept. "+
			"If the health check fails, CloudVault rolls back to "+u.Now+" automatically.")
}

// ReadUpdate reads what was found last, and asks nobody.
func ReadUpdate(cfg config.Config) Update {
	found := release.ReadFound()
	u := Update{Now: config.Version, On: cfg.UpdateCheck, Looked: found.Looked}
	isNew := func() bool {
		built := strings.TrimSuffix(u.Now, "-dirty") // from a version and changed files
		return release.Newer(built, found.Version) || !release.Numbered(built) && release.Numbered(found.Version)
	}
	if isNew() { // for this program, and not for the cloud when it was updated while a dashboard was open
		u.Now = cmp.Or(serviceVersion(cfg.ListenAddr), u.Now)
	}
	if isNew() {
		u.New, u.News, u.Size, u.ByHand, u.Failed = found.Version, found.News, found.Size(), byHand(), found.Failed == found.Version
	}
	return u
}

// byHand is what to do for a new version of a CloudVault that is not replaced by itself: it is
// somebody else's to replace, or would be replaced again by what it came from.
func byHand() string {
	if geteuid() == 0 && os.Getenv("SUDO_USER") != "" { // the files would be root's
		return "Run CloudVault without sudo to install it."
	}
	for _, command := range []string{CurrentExecutable(), userCommandLink(), systemCommandLink, packagedCommand} {
		program, err := filepath.EvalSymlinks(command)
		switch {
		case err != nil: // there is none
		case inWorkspace(program), !release.Numbered(config.Version):
			return "This binary was built from source on this host. Get the source of the new release and build it again."
		case syscall.Access(program, 2) != nil: // W_OK
			return "This binary was installed by the package manager or system-wide. Update it in the same way."
		}
	}
	switch err := othersService(); {
	case fileExists(InstalledBinaryPath()):
		return ""
	case err != nil:
		return "Update not possible: " + err.Error() + "."
	}
	return "CloudVault is not installed for this user yet. Download the new release from github.com/CeeSmag/cloudvault and run it."
}

// JustInstalled is what a new version says once, in the first dashboard after the update, and "" at
// any other time.
func JustInstalled(cfg config.Config) string {
	switch {
	case !release.SayInstalled():
		return ""
	case serviceVersion(cfg.ListenAddr) == config.Version:
		return "Version " + config.Version + " is installed and the service is running it."
	}
	return "Version " + config.Version + " is installed. The service uses it from the next start."
}

// LookForUpdate asks for the newest version at once.
func (Service) LookForUpdate(ctx context.Context) (string, error) {
	if _, err := look(ctx); err != nil {
		return "", err
	}
	switch u := ReadUpdate(loadConfig()); {
	case waitsForRestart(serviceStatus().PID):
		return "An update is already installed. Restart required: " + rows.Restart + ".", nil
	case u.New == "":
		return "CloudVault is up to date: " + u.Now + ".", nil
	case u.ByHand != "":
		return "Update available: " + u.New + ". " + u.ByHand, nil
	default:
		return "Update available: " + u.New + ". To install it: " + rows.Update + ".", nil
	}
}

// LookForUpdates looks once a day until ctx ends. That it could not is no news for anybody.
func LookForUpdates(ctx context.Context) {
	for wait := 5 * time.Minute; ; wait = time.Hour {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		if !loadConfig().UpdateCheck || time.Since(release.ReadFound().Looked).Abs() < 24*time.Hour {
			continue
		}
		l, err := look(ctx)
		debugf("Update check: the latest release is %q (%v)", l.Version, err)
	}
}

// InstallUpdate installs version, which the owner has said yes to. What runs is restarted, and has
// the version of before again when the new one does not answer.
func (Service) InstallUpdate(ctx context.Context, version string) (string, error) {
	if how := byHand(); how != "" {
		return "", errors.New(how)
	}
	moment, stop := context.WithTimeout(ctx, time.Second) // for a server that has just started and tidies up
	defer stop()
	unlock, err := fsatomic.LockDir(moment, filepath.Dir(InstalledBinaryPath()))
	if err != nil {
		return "", errors.New("another update is already in progress. Retry when it has finished")
	}
	defer unlock()
	out, next := TaskOutput(ctx), []string{stepTry}
	if canSelfRestart(serviceStatus()) {
		next = append(next, stepRestart, stepWatch)
	}
	termstyle.Step(out, "Download version "+version, next...)
	list, err := look(ctx) // what was found before may have been taken back
	switch {
	case err != nil:
		return "", err
	case list.Version != version:
		return "", fmt.Errorf("the latest release is now %s, not %s. No changes made: check for updates again", list.Version, version)
	}
	is, _ := versionOf(ctx, InstalledBinaryPath())                    // it may be newer than this program
	if is = cmp.Or(is, config.Version); !release.Newer(is, version) { // an old list is signed as well
		return "", fmt.Errorf("version %s is already installed. If the service does not run it yet: %s", is, rows.Restart)
	}
	dir := beside("new")
	defer os.RemoveAll(dir)
	if err := errors.Join(os.RemoveAll(dir), os.Mkdir(dir, 0o755)); err != nil {
		return "", fmt.Errorf("no changes made: %w", release.Plain(err))
	}
	program := filepath.Join(dir, "cloudvault")
	short, enough := context.WithTimeout(ctx, fetchLimit)
	defer enough()
	switch err := list.FetchProgram(short, program, out); {
	case err != nil && short.Err() != nil && ctx.Err() == nil:
		return "", errors.New("download timed out, no changes made; retry with a faster connection")
	case err != nil:
		return "", err
	}
	termstyle.Step(out, stepTry)
	if err := tryOut(ctx, program, version); err != nil {
		return "", err
	}
	return Service{Wait: true}.alone(context.WithoutCancel(ctx), func(context.Context) (string, error) { return replace(program, version, out) })
}

// beside is the path of what an update needs next to the installed program.
func beside(ext string) string { return InstalledBinaryPath() + "." + ext }

// tryOut has the new program show that it runs on this computer, and get ready: see Prepare.
func tryOut(ctx context.Context, program, version string) error {
	is, err := versionOf(ctx, program)
	if err == nil && is != version {
		err = errors.New("it reports version " + is)
	}
	if err != nil {
		return fmt.Errorf("version %s failed binary verification on this host, no changes made: %w", version, err)
	}
	if err := runNew(ctx, 15*time.Minute, TaskOutput(ctx), program, "update", "--prepare"); err != nil {
		return fmt.Errorf("version %s failed its preparation, no changes made: %w", version, err)
	}
	return nil
}

// versionOf runs program, which says "cloudvault 2027.1.5.2 (5bc6545)".
func versionOf(ctx context.Context, program string) (string, error) {
	var says bytes.Buffer
	if err := runNew(ctx, time.Minute, &says, program, "version"); err != nil {
		return "", err
	}
	version, _, _ := strings.Cut(strings.TrimPrefix(says.String(), "cloudvault "), " ")
	return version, nil
}

// runNew runs program for limit at most. The error is what it says to standard error.
func runNew(ctx context.Context, limit time.Duration, out io.Writer, program string, args ...string) error {
	short, stop := context.WithTimeout(ctx, limit)
	defer stop()
	var why bytes.Buffer
	cmd := detached(exec.CommandContext(short, program, args...))
	cmd.Stdout, cmd.Stderr = out, &why
	err := cmd.Run()
	switch {
	case ctx.Err() != nil:
		return errors.New("canceled")
	case short.Err() != nil:
		return errors.New("timed out")
	}
	if err != nil {
		return errors.New(cmp.Or(strings.TrimPrefix(strings.TrimSpace(why.String()), "Error: "), "no error message"))
	}
	return nil
}

// Prepare is what a new version does while the one before still runs: it says whether it could
// go on from here, and fetches what goes with it. Nothing changes for the one that runs.
func (Service) Prepare(ctx context.Context) error {
	if serviceStatus().Active {
		if err := startProblem(loadConfig()); err != nil {
			return err
		}
	}
	if release.InstalledWeb() == "" {
		return nil // nobody wants a web app
	}
	return release.FetchWeb(ctx, TaskOutput(ctx))
}

// replace puts program in the place of the installed one, and restarts what runs. When it does
// not go on answering, the one of before comes back.
func replace(program, version string, out io.Writer) (string, error) {
	installed, old := InstalledBinaryPath(), beside("old")
	_, _ = os.Remove(old), os.Remove(beside("tried")) // of an update that nobody has seen the end of
	err := os.Link(installed, old)
	if err == nil {
		err = os.Rename(program, installed)
	}
	if err != nil {
		_ = os.Remove(old)
		return "", fmt.Errorf("could not replace the installed binary, no changes made: %w", release.Plain(err))
	}
	_ = config.SyncDir(filepath.Dir(installed)) // else a power cut finds both as they were
	cfg, isIn := loadConfig(), "CloudVault "+version+" is installed. "
	switch err := selfRestart(cfg, out, stepRestart); {
	case errors.Is(err, errNotStopped):
		return "", errors.New(isIn + "But the service did not stop for the restart. If it still runs the previous version: " + rows.Restart)
	case errors.Is(err, errNoSelfRestart): // also when it is off, and stays so
		return isIn + "The service uses it from the next start.", nil
	}
	termstyle.Step(out, stepWatch)
	pid, runs := 0, ""
	answers := func() bool {
		pid, runs = serviceStatus().PID, serviceVersion(cfg.ListenAddr)
		return runs != ""
	}
	waitFor(restartTiming.upWithin, answers) // twice the time of a restart: the system gives up a start only after 35 seconds
	if first := pid; runs == version {
		time.Sleep(restartTiming.settle)
		if answers() && pid == first && runs == version {
			return isIn + "The service has restarted and is running it.", nil
		}
	}

	fmt.Fprintln(out, "Health check failed. Rolling back...")
	release.NoteFailed(version)
	err = goBack()
	if pid > 0 && (runs == "" || runs == version) {
		_ = signalProcess(pid, syscall.SIGKILL) // the system starts the one of before in its place
	}
	if err == nil && waitFor(restartTiming.upWithin, func() bool { return answers() && runs != version }) {
		return "", fmt.Errorf("update to %s failed the health check; rolled back to %s. Stored files are unchanged. See the logs: %s", version, runs, rows.Diagnostics)
	}
	return "", fmt.Errorf("update to %s failed the health check, and the previous version does not respond yet: the server is offline. To start it: %s", version, rows.Start)
}

// kept is the program of before, as long as it is not known whether the new one works, or nil.
func kept() os.FileInfo {
	for _, ext := range []string{"old", "tried"} {
		if old, err := os.Stat(beside(ext)); err == nil {
			return old
		}
	}
	return nil
}

// goBack puts the program of before in its place again, unless the new one has done so itself.
func goBack() (err error) {
	for _, ext := range []string{"tried", "old", "tried"} { // it may get the other name meanwhile
		if err = os.Rename(beside(ext), InstalledBinaryPath()); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// installedIs reports whether the program exe, a real path, is the installed one.
func installedIs(exe string) bool {
	installed, err := filepath.EvalSymlinks(InstalledBinaryPath())
	return err == nil && installed == exe
}

// waitsForRestart reports whether the service, which runs as pid, runs another program than the
// installed one, as when an update was cut off before the restart.
func waitsForRestart(pid int) bool {
	runs, err := os.Stat(fmt.Sprintf("/proc/%d/exe", pid))
	installed, ierr := os.Stat(InstalledBinaryPath())
	return err == nil && ierr == nil && !os.SameFile(runs, installed) && serviceRunsBinary(DetectServiceScope(), InstalledBinaryPath())
}

// UndoFailedUpdate is the first thing that the server exe does. It reports whether that is a new
// version which did not come to serve the last time: then the one of before is in its place
// again, and is what has to be started. No version can start without the folder with the files,
// so then nothing is tried.
func UndoFailedUpdate(exe string) (undone bool) {
	if !installedIs(exe) || CheckStorageFolder(loadConfig()) != nil {
		return false
	}
	if os.Rename(beside("tried"), InstalledBinaryPath()) == nil {
		_ = os.Remove(beside("tried")) // it is still there when both were the same file, as after a power cut
		release.NoteFailed(config.Version)
		return true
	}
	_ = os.Rename(beside("old"), beside("tried")) // there is one only after an update
	return false
}

// FinishUpdate is called once the server exe takes requests. When it has served for some seconds
// nobody needs the one of before any more, but for somebody who updates now and looks as well.
func FinishUpdate(ctx context.Context, exe string) {
	if !installedIs(exe) {
		return
	}
	select {
	case <-ctx.Done(): // it was stopped, and did not fail
	case <-time.After(restartTiming.settle):
	}
	_ = os.Rename(beside("tried"), beside("old"))
	unlock, err := fsatomic.LockDir(ctx, filepath.Dir(InstalledBinaryPath()))
	if err != nil {
		return
	}
	defer unlock()
	_, _ = os.Remove(beside("old")), os.RemoveAll(beside("new")) // the second is what a power cut has left
	if release.InstalledWeb() == release.Web.Version {
		_ = release.InstallWeb(ctx, io.Discard) // it is there, so this only removes the others
	}
}
