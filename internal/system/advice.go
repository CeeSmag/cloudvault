package system

import (
	"fmt"
	"strings"

	"cloudvault/internal/rows"
)

// Advice is one thing to tell the owner about their cloud. No two have the same Row.
type Advice struct {
	Urgent bool   // until it is put right the cloud does not work, or not for everybody
	What   string // what is wrong, in 28 letters
	Do     string // what helps, in 20
	Row    string // the ID of the dashboard row that puts it right
	Why    string // a sentence or two more
}

// ReadAdvice lists what the owner should know now, the most urgent first. A
// wrong line is worse than none: what is not known is not in the list, and
// neither is what cannot be done yet, such as starting without a password.
func ReadAdvice(svc ServiceState, set SettingsState, setup Setup) []Advice {
	gone, room, used := svc.StorageGone != "", set.RoomBytes, set.Vault.UsedBytes()
	running := func(when bool) bool { return svc.Online && when }
	now := readTroubles(svc, setup)
	helps, row, more := makeRoom(set)

	var out []Advice
	for _, a := range []struct {
		when bool
		Advice
	}{
		{gone, Advice{true, "Files folder not found", "Connect or choose it", "folder", rows.Plain(svc.StorageGone)}},
		{!gone && setup.Storage.IsWrong(), Advice{true, "Files folder cannot be used", "Choose another one", "folder",
			fmt.Sprintf("Your cloud can save nothing in %s: %s.", svc.StorageDir, svc.StorageProblem)}},
		{setup.Password.IsTodo(), Advice{true, "No master password", "Choose one", "password",
			"Without one your cloud lets nobody in, you included."}},
		{now.silent, Advice{true, "It runs, but does not answer", "Restart it", "restart",
			"Nobody can reach your files now. If a restart does not help, the logs say what went wrong."}},
		{now.stopped, Advice{true, "Your cloud is stopped", "Start it", "start",
			"Nobody can reach your files until it runs. The files themselves are safe on this computer."}},
		{!gone && room == 0, Advice{true, "No room for new files", helps, row,
			"New uploads are refused. What is stored already is safe and can be opened." + more}},
		{running(now.shut), Advice{true, "Closed to your home network", "Open the firewall", "network.firewall",
			"The firewall of this computer keeps phones and computers at home out, as it also does after a new router. Opening it lets in your home network and nobody else."}},
		// a tenth of a big disk is still enough for a long time
		{!gone && room > 0 && room < 20<<30 && room*10 < room+used, Advice{false, "Nearly full: " + formatBytes(room) + " left", helps, row,
			"When nothing is left, new uploads are refused." + more}},
		{running(now.oldPassword), Advice{false, "Old password still in use", "Restart it", "restart",
			"The new password is saved, but your cloud takes it over only when it restarts. Until then the old one opens it."}},
		{now.waits, Advice{false, "Changes wait for a restart", "Restart it", "restart",
			"Saved, but your cloud takes them over only when it restarts: " + strings.Join(svc.Pending.names(), ", ") + "."}},
		{running(now.loggedOut), Advice{false, "Remote access: not logged in", "Log in", "tailscale.login",
			"Away from home nobody reaches your cloud until you log in and approve this server. Tailscale also asks for a new login every few months. At home it works as before."}},
		{running(now.noAddress), Advice{false, "No address from outside", "See Away From Home", "tailscale",
			"Your Tailscale account gives out no certificate, so nobody gets in from outside. Switch on HTTPS in the account (login.tailscale.com, page DNS), or switch Safe Address off here. At home it works as before."}},
		{running(setup.Web.IsTodo()), Advice{false, "Web app not installed", "Install it", "webapp",
			"Browsers find only a page that says so. VaultDrive works. If nobody needs a browser, choose Off there."}},
		{running(setup.Web.IsWrong()), Advice{false, "Web app of another version", "Get the new one", "webapp",
			"It was made for another CloudVault than this one, and goes on until the new one is there."}},
		{running(svc.Unit.Active && setup.Boot.IsTodo()), Advice{false, "Stays off after a power cut", "Start it with the PC", "boot",
			"Your cloud runs now, but nothing starts it again when this computer has been off."}},
		// nothing is wrong, so it comes last
		{svc.Update.Told() != "", Advice{false, "New version " + svc.Update.New, svc.Update.helps(), "update",
			map[bool]string{true: notRun + " "}[svc.Update.Failed] + "What is new: " + strings.Join(svc.Update.News, " ")}},
	} {
		if a.when {
			out = append(out, a.Advice)
		}
	}
	return out
}

// helps is what helps where there is a new version.
func (u Update) helps() string {
	switch {
	case u.Failed:
		return "Install it again"
	case u.ByHand != "":
		return "See what to do"
	}
	return "Install it"
}

// makeRoom is what helps when there is little room left, and which row leads there.
func makeRoom(set SettingsState) (helps, row, more string) {
	switch used, trash, limit := set.Vault.UsedBytes(), set.Vault.TrashBytes, set.StorageLimitMB<<20; {
	case trash > 0 && trash*20 >= used:
		return "Empty the trash", "trash", " The trash holds " + formatBytes(trash) + "."
	case limit == 0 || limit-used > set.RoomBytes: // it is the disk that is full
		return "Delete some files", "trash", " Delete files and then empty the trash, or use a larger disk."
	}
	return "Make room", "storagelimits", ""
}

// troubles are those that no single fact tells.
type troubles struct{ stopped, silent, oldPassword, waits, shut, loggedOut, noAddress bool }

func readTroubles(svc ServiceState, setup Setup) troubles {
	startable := !setup.Storage.IsWrong() && !setup.Password.IsTodo()
	off, waits := startable && !svc.Online, startable && svc.Pending.Any()
	loggedOut := setup.Remote.IsTodo() || setup.Remote.Detail == "Log in again"
	return troubles{
		stopped: off && !svc.Unit.Active, silent: off && svc.Unit.Active,
		oldPassword: waits && svc.Pending.Password, waits: waits && !svc.Pending.Password,
		shut:      setup.Network.IsWrong() && !svc.Firewall.Unknown(), // one that nobody can read may be open
		loggedOut: loggedOut, noAddress: setup.Remote.IsWrong() && !loggedOut,
	}
}

// names are the settings that wait.
func (p Pending) names() (out []string) {
	names := []string{"files folder", "who can connect", "storage limits", "how long deleted files are kept", "videos", "junk files", "browser access", "files at once", "master password", "the new version", "everything, as it was reset"}
	for i, waits := range []bool{p.StorageDir, p.Listen, p.StorageLimit || p.DiskReserve, p.TrashDays, p.Transcode, p.Junk, p.Webapp, p.Workers, p.Password, p.Program, p.Locked} {
		if waits {
			out = append(out, names[i])
		}
	}
	return out
}
