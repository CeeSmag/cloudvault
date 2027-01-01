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
	"strconv"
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
	stepTry     = "Check that it runs on this computer"
	stepRestart = "Restart your cloud"
	stepWatch   = "See whether it works"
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
const notRun = "It was installed before, and did not come to run. That can also be because the computer went off at that moment. It can be installed again."

// Question is what the owner reads before a yes. Where it cannot be installed it says why.
func (u Update) Question() []string {
	var lines []string
	if u.Failed {
		lines = []string{notRun, ""}
	}
	lines = append(lines, "What is new:")
	for _, news := range u.News {
		lines = append(lines, "- "+news)
	}
	if u.ByHand != "" {
		return append(lines, "", u.ByHand)
	}
	return append(lines, "", "It is "+u.Size+", and a little more when it goes with another web app. It comes from github.com.",
		"", "When your cloud runs, it is gone for some seconds then, and what is being uploaded or watched is cut off. Your files and settings stay as they are. "+
			"If the new version does not answer after its start, "+u.Now+" comes back by itself.")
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
		return "Start CloudVault without sudo to install it."
	}
	for _, command := range []string{CurrentExecutable(), userCommandLink(), systemCommandLink, packagedCommand} {
		program, err := filepath.EvalSymlinks(command)
		switch {
		case err != nil: // there is none
		case inWorkspace(program), !release.Numbered(config.Version):
			return "This CloudVault was built from its source on this computer. Get the source of the new version, and build it as you did before."
		case syscall.Access(program, 2) != nil: // W_OK
			return "This CloudVault came with a package of this system, or was installed for everybody on this computer. Update it in the same way."
		}
	}
	switch err := othersService(); {
	case fileExists(InstalledBinaryPath()):
		return ""
	case err != nil:
		return "Not possible from here: " + err.Error() + "."
	}
	return "CloudVault is not installed for this account yet. Fetch the new version from github.com/CeeSmag/cloudvault, and start it."
}

// JustInstalled is what a new version says first in the dashboard that has installed it, and "" for
// everybody else. That dashboard goes on as the new program, so its process is older than the file
// that it runs, and nothing has to be handed over.
func JustInstalled(cfg config.Config) string {
	program, err := os.Stat("/proc/self/exe")
	stat, serr := os.ReadFile("/proc/self/stat")
	var computer syscall.Sysinfo_t
	if errors.Join(err, serr, syscall.Sysinfo(&computer)) != nil || release.ReadFound().Version != config.Version {
		return ""
	}
	ticks, _ := strconv.Atoi(strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))[19]) // hundredths of a second from its start to ours
	began := time.Now().Add(time.Duration(ticks)*10*time.Millisecond - time.Duration(computer.Uptime)*time.Second)
	switch {
	case !program.ModTime().After(began):
		return ""
	case serviceVersion(cfg.ListenAddr) == config.Version:
		return "Version " + config.Version + " is installed. Your cloud uses it."
	}
	return "Version " + config.Version + " is installed. Your cloud uses it when it starts next."
}

// LookForUpdate asks for the newest version at once.
func (Service) LookForUpdate(ctx context.Context) (string, error) {
	if _, err := look(ctx); err != nil {
		return "", err
	}
	switch u := ReadUpdate(loadConfig()); {
	case waitsForRestart(serviceStatus().PID):
		return "A new version is installed already, and is in use after a restart: " + rows.Restart + ".", nil
	case u.New == "":
		return "There is no newer version than yours, " + u.Now + ".", nil
	case u.ByHand != "":
		return "There is a new version, " + u.New + ". " + u.ByHand, nil
	default:
		return "There is a new version, " + u.New + ". To install it: " + rows.Update + ".", nil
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
		debugf("Looked for a new version: the newest is %q (%v)", l.Version, err)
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
		return "", errors.New("another update is under way already. Wait for its end, and look again")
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
		return "", fmt.Errorf("the newest version is %s now, and not %s. Nothing was changed: look at it again", list.Version, version)
	}
	is, _ := versionOf(ctx, InstalledBinaryPath())                    // it may be newer than this program
	if is = cmp.Or(is, config.Version); !release.Newer(is, version) { // an old list is signed as well
		return "", fmt.Errorf("version %s is installed already. If your cloud does not use it yet: %s", is, rows.Restart)
	}
	dir := beside("new")
	defer os.RemoveAll(dir)
	if err := errors.Join(os.RemoveAll(dir), os.Mkdir(dir, 0o755)); err != nil {
		return "", fmt.Errorf("nothing was changed: %w", release.Plain(err))
	}
	program := filepath.Join(dir, "cloudvault")
	short, enough := context.WithTimeout(ctx, fetchLimit)
	defer enough()
	switch err := list.FetchProgram(short, program, out); {
	case err != nil && short.Err() != nil && ctx.Err() == nil:
		return "", errors.New("the download took too long, so nothing was changed; try again with a faster connection")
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
		err = errors.New("it says that it is " + is)
	}
	if err != nil {
		return fmt.Errorf("version %s does not run on this computer, so nothing was changed: %w", version, err)
	}
	if err := runNew(ctx, 15*time.Minute, TaskOutput(ctx), program, "update", "--prepare"); err != nil {
		return fmt.Errorf("version %s cannot be used here, so nothing was changed: %w", version, err)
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
		return errors.New("it was stopped")
	case short.Err() != nil:
		return errors.New("it takes too long")
	}
	if err != nil {
		return errors.New(cmp.Or(strings.TrimPrefix(strings.TrimSpace(why.String()), "Error: "), "it gives no reason"))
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
		return "", fmt.Errorf("the new version could not be put in its place, so nothing was changed: %w", release.Plain(err))
	}
	_ = config.SyncDir(filepath.Dir(installed)) // else a power cut finds both as they were
	cfg, isIn := loadConfig(), "CloudVault "+version+" is installed. "
	if errors.Is(selfRestart(cfg, out, stepRestart), errNoSelfRestart) { // also when it is off, and stays so
		return isIn + "It is in use when your cloud starts next.", nil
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
			return isIn + "Your cloud has restarted and uses it.", nil
		}
	}

	fmt.Fprintln(out, "It does not go on answering. The version of before comes back...")
	release.NoteFailed(version)
	err = goBack()
	if pid > 0 && (runs == "" || runs == version) {
		_ = signalProcess(pid, syscall.SIGKILL) // the system starts the one of before in its place
	}
	if err == nil && waitFor(restartTiming.upWithin, func() bool { return answers() && runs != version }) {
		return "", fmt.Errorf("version %s did not work on this computer, so %s is back and runs. Your files are as they were. %s says why", version, runs, rows.Diagnostics)
	}
	return "", fmt.Errorf("version %s did not work on this computer, and the one before does not answer yet: nobody can reach your cloud now. %s tries again", version, rows.Start)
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
