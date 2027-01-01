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
		{gone, Advice{true, "Storage directory not found", "Mount or change path", "folder", rows.Plain(svc.StorageGone)}},
		{!gone && setup.Storage.IsWrong(), Advice{true, "Storage path not writable", "Change storage path", "folder",
			fmt.Sprintf("CloudVault cannot write to %s: %s.", svc.StorageDir, svc.StorageProblem)}},
		{setup.Password.IsTodo(), Advice{true, "Master password not set", "Set password", "password",
			"All logins are rejected until a master password is set."}},
		{now.silent, Advice{true, "Service not responding", "Restart service", "restart",
			"The process is running, but the HTTP port does not respond. If a restart does not fix it, check the logs."}},
		{now.stopped, Advice{true, "Service stopped", "Start service", "start",
			"The server is offline. Stored files are not affected."}},
		{!gone && room == 0, Advice{true, "Storage full: no uploads", helps, row,
			"New uploads are rejected. Stored files are not affected and can still be opened." + more}},
		{running(now.shut), Advice{true, "LAN blocked by firewall", "Add firewall rule", "network.firewall",
			"The firewall blocks the HTTP port for your LAN subnet. This also happens when the subnet changes, for example with a new router. The rule allows only your LAN subnet."}},
		// a tenth of a big disk is still enough for a long time
		{!gone && room > 0 && room < 20<<30 && room*10 < room+used, Advice{false, "Low storage: " + formatBytes(room) + " free", helps, row,
			"Uploads are rejected when no space is left." + more}},
		{running(now.oldPassword), Advice{false, "Password change pending", "Restart service", "restart",
			"The new password is saved, but not active until the service restarts. Until then logins need the old password."}},
		{now.waits, Advice{false, "Config changes pending", "Restart service", "restart",
			"Saved, but not applied until the service restarts: " + strings.Join(svc.Pending.names(), ", ") + "."}},
		{running(now.loggedOut), Advice{false, "Tailscale: not authenticated", "Log in", "tailscale.login",
			"The server is not reachable through Tailscale until this node is authenticated. Node keys expire after some months and then need a new login. LAN access is not affected."}},
		{running(now.noAddress), Advice{false, "No Tailscale TLS certificate", "Check HTTPS settings", "tailscale",
			"Tailscale issues no TLS certificate for this node, so the Tailscale URL does not work. Enable HTTPS certificates in the Tailscale admin console (login.tailscale.com, page DNS), or turn HTTPS off here. LAN access is not affected."}},
		{running(setup.Web.IsTodo()), Advice{false, "Web app not installed", "Install web app", "webapp",
			"Browsers only get a placeholder page. API clients such as VaultDrive are not affected. If you do not need the web app, select Off."}},
		{running(setup.Web.IsWrong()), Advice{false, "Web app version mismatch", "Update web app", "webapp",
			"The installed web app belongs to another CloudVault version. It stays in use until the matching version is installed."}},
		{running(svc.Unit.Active && setup.Boot.IsTodo()), Advice{false, "Start on boot disabled", "Enable start on boot", "boot",
			"The service is running, but it does not start after a reboot or power loss."}},
		// nothing is wrong, so it comes last
		{svc.Update.Told() != "", Advice{false, "New release: " + svc.Update.New, svc.Update.helps(), "update",
			map[bool]string{true: notRun + " "}[svc.Update.Failed] + "Release notes: " + strings.Join(svc.Update.News, " ")}},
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
		return "Retry the update"
	case u.ByHand != "":
		return "See instructions"
	}
	return "Install update"
}

// makeRoom is what helps when there is little room left, and which row leads there.
func makeRoom(set SettingsState) (helps, row, more string) {
	switch used, trash, limit := set.Vault.UsedBytes(), set.Vault.TrashBytes, set.StorageLimitMB<<20; {
	case trash > 0 && trash*20 >= used:
		return "Empty trash", "trash", " Trash size: " + formatBytes(trash) + "."
	case limit == 0 || limit-used > set.RoomBytes: // it is the disk that is full
		return "Delete files", "trash", " Delete files and empty the trash, or use a larger disk."
	}
	return "Raise storage limit", "storagelimits", ""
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
	names := []string{"storage path", "listen address", "storage limits", "trash retention", "transcoding", "junk file filter", "web app", "upload workers", "master password", "installed update", "configuration reset"}
	for i, waits := range []bool{p.StorageDir, p.Listen, p.StorageLimit || p.DiskReserve, p.TrashDays, p.Transcode, p.Junk, p.Webapp, p.Workers, p.Password, p.Program, p.Locked} {
		if waits {
			out = append(out, names[i])
		}
	}
	return out
}
