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
	startable := !setup.Storage.IsWrong() && !setup.Password.IsTodo()
	running := func(when bool) bool { return svc.Online && when }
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
		{startable && setup.Server.IsWrong(), Advice{true, "It runs, but does not answer", "Restart it", "restart",
			"Nobody can reach your files now. If a restart does not help, the logs say what went wrong."}},
		{startable && setup.Server.IsTodo(), Advice{true, "Your cloud is stopped", "Start it", "start",
			"Nobody can reach your files until it runs. The files themselves are safe on this computer."}},
		{!gone && room == 0, Advice{true, "No room for new files", helps, row,
			"New uploads are refused. What is stored already is safe and can be opened." + more}},
		{running(setup.Network.IsWrong()), Advice{true, "Closed to your home network", "Open the firewall", "network.firewall",
			"The firewall of this computer keeps phones and computers at home out, as it also does after a new router. Opening it lets in your home network and nobody else."}},
		// a tenth of a big disk is still enough for a long time
		{!gone && room > 0 && room < 20<<30 && room*10 < room+used, Advice{false, "Nearly full: " + formatBytes(room) + " left", helps, row,
			"When nothing is left, new uploads are refused." + more}},
		{running(setup.Password.IsWrong()), Advice{false, "Old password still in use", "Restart it", "restart",
			"The new password is saved, but your cloud takes it over only when it restarts. Until then the old one opens it."}},
		{svc.Pending.Any(), Advice{false, "Changes wait for a restart", "Restart it", "restart",
			"Saved, but your cloud takes them over only when it restarts: " + strings.Join(svc.Pending.names(), ", ") + "."}},
		{running(setup.Remote.IsTodo()), Advice{false, "Remote access: not logged in", "Log in", "tailscale.login",
			"Away from home nobody reaches your cloud until you log in and approve this server. Tailscale also asks for a new login every few months. At home it works as before."}},
		{running(setup.Remote.IsWrong()), Advice{false, "No address from outside", "See Away From Home", "tailscale",
			"Your Tailscale account gives out no certificate, so nobody gets in from outside. Switch on HTTPS in the account (login.tailscale.com, page DNS), or switch Safe Address off here. At home it works as before."}},
		{running(svc.Unit.Active && setup.Boot.IsTodo()), Advice{false, "Stays off after a power cut", "Start it with the PC", "boot",
			"Your cloud runs now, but nothing starts it again when this computer has been off."}},
	} {
		if a.when {
			out = append(out, a.Advice)
		}
	}
	return out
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

// names are the settings that wait.
func (p Pending) names() (out []string) {
	names := []string{"files folder", "who can connect", "storage limits", "how long deleted files are kept", "videos", "junk files", "browser access", "files at once"}
	for i, waits := range []bool{p.StorageDir, p.Listen, p.StorageLimit || p.DiskReserve, p.TrashDays, p.Transcode, p.Junk, p.Webapp, p.Workers} {
		if waits {
			out = append(out, names[i])
		}
	}
	return out
}
