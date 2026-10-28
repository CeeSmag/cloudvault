package addons

// [17] Reset All Settings and [99] Uninstall CloudVault self-contained add-on:
// registers options [17] and [99] in Settings and the post-reset result hook.

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterResultHook(HandleDangerResult)
		m.RegisterAddon(
			"settings",
			tui.NewItem(17, "Reset All Settings", func(*tui.Model) string {
				return tui.StAmber.Render("[Caution]")
			}, OpenResetAll).WithOrder(98),
			tui.NewItem(99, "Uninstall CloudVault", func(*tui.Model) string {
				return tui.StRed.Render("[Danger]")
			}, OpenUninstall),
		)
	})
}

// OpenResetAll asks before clearing every setting ([17]).
func OpenResetAll(m *tui.Model) tea.Cmd {
	return OpenTyped(m, &TypedModal{
		Title: "Reset All Settings",
		Lines: []string{
			"This clears " + tui.StWhite.Render(ShortPath(m.Snap().ConfigFile, 40)) + " and starts over.",
			"",
			"It deletes: the master password, the port, the storage folder setting,",
			"the upload and trash limits, every Tailscale setting and this server's",
			"Tailscale identity.",
			"",
			tui.StMuted.Render("It does not touch your stored files, the trash, or the installed"),
			tui.StMuted.Render("program and its service."),
			"",
			tui.StAmber.Render("The server locks itself until a new master password is set."),
		},
		Word:   "reset",
		Prompt: "Type reset and press Enter to confirm:",
		Action: func(m *tui.Model) tea.Cmd {
			return m.Do(tui.ActResetAll, "", "Resetting all settings…")
		},
	})
}

// HandleDangerResult handles the post-reset password prompt and post-password
// restart confirmation.
func HandleDangerResult(m *tui.Model, msg tui.ResultMsg) (bool, tea.Cmd) {
	switch {
	case msg.Kind() == "set" && msg.Tag() == tui.SetPassword && msg.Err() == nil && m.AfterReset():
		m.SetAfterReset(false)
		m.FlashResult(msg.Text(), nil)
		if m.Snap().CVOnline {
			return true, confirmRestartAfterPassword(m)
		}
		return true, m.Refresh()

	case msg.Kind() == "do" && msg.Tag() == tui.ActResetAll && msg.Err() == nil:
		m.FlashResult(msg.Text(), nil)
		m.SetAfterReset(true)
		return true, askNewPassword(m)
	}
	return false, nil
}

func askNewPassword(m *tui.Model) tea.Cmd {
	return OpenEdit(m, &EditModal{
		Key:    tui.SetPassword,
		Title:  "Set a New Master Password",
		Secret: true,
		Help:   "The settings were cleared, so the server has no password and refuses every request. Set one now; the server uses it after a restart.",
		Submit: saveNewPassword,
	})
}

func saveNewPassword(m *tui.Model, value string) tea.Cmd {
	if value == "" {
		m.CloseModal()
		m.SetFlash("No password set yet: the server stays locked until [1] sets one.", true, tui.FlashResult)
		return nil
	}
	if ed, ok := m.ActiveModal().(*EditModal); ok && ed != nil {
		ed.Token = m.Token() + 1
	}
	return m.Set(tui.SetPassword, value)
}

func confirmRestartAfterPassword(m *tui.Model) tea.Cmd {
	return OpenConfirm(m, &ConfirmModal{
		Title: "Restart CloudVault?",
		Lines: []string{
			"The new password is saved. The running server still uses the old one",
			"until it restarts.",
		},
		Accept: "Restart now",
		Action: func(m *tui.Model) tea.Cmd { return m.Do(tui.ActRestart, "", "Restarting CloudVault…") },
	})
}

// OpenUninstall asks for the word "uninstall", listing everything that goes ([99]).
func OpenUninstall(m *tui.Model) tea.Cmd {
	return OpenTyped(m, &TypedModal{
		Title: "Full Uninstall",
		Lines: []string{
			tui.StRed.Render("This removes CloudVault from this computer."),
			"",
			"• Stops and removes the cloudvault service.",
			"• Resets the Tailscale serve settings and disconnects from the mesh.",
			"• Disables tailscaled and uninstalls the Tailscale package.",
			"• Removes the command links and the installed copy of the program.",
			"• Deletes " + tui.StWhite.Render(ShortPath(m.Snap().ConfigFile, 40)) + " and the Tailscale identity.",
			"",
			tui.StMuted.Render("Your files in " + ShortPath(m.Cfg().StorageDir, 30) + " are dealt with next."),
		},
		Word:   "uninstall",
		Prompt: "Type uninstall and press Enter to confirm:",
		Action: askKeepFiles,
	})
}

func askKeepFiles(m *tui.Model) tea.Cmd {
	return OpenTyped(m, &TypedModal{
		Title: "Keep your files?",
		Lines: []string{
			"The storage folder is " + tui.StWhite.Render(m.Cfg().StorageDir) + ".",
			"",
			"Press Enter to keep every file in it.",
			"Type " + tui.StRed.Render("delete-storage") + " to delete the folder and everything in it.",
		},
		Word:   "delete-storage",
		Prompt: "Enter keeps the files; delete-storage deletes them:",
		Action: func(m *tui.Model) tea.Cmd {
			return m.LeaveForUninstall(true)
		},
		OnEmpty: func(m *tui.Model) tea.Cmd {
			return m.LeaveForUninstall(false)
		},
	})
}
