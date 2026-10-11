package main

// The two things that cannot be undone: resetting every setting, and
// uninstalling CloudVault. Both make the user type a word rather than press a
// key, both list exactly what they touch and what they leave alone, and the
// uninstall ends by leaving the dashboard so the uninstaller runs in a plain
// terminal rather than under a half-torn-down frame.

import tea "charm.land/bubbletea/v2"

// openResetAll asks before clearing every setting.
func (m *btModel) openResetAll() tea.Cmd {
	return m.openTyped(&btTyped{
		title: "Reset All Settings",
		lines: []string{
			"This clears " + stWhite.Render(btShortPath(m.snap.ConfigFile, 40)) + " and starts over.",
			"",
			"It deletes: the master password, the port, the storage folder setting,",
			"the upload and trash limits, every Tailscale setting and this server's",
			"Tailscale identity.",
			"",
			stMuted.Render("It does not touch your stored files, the trash, or the installed"),
			stMuted.Render("program and its service."),
			"",
			stAmber.Render("The server locks itself until a new master password is set."),
		},
		word:   "reset",
		prompt: "Type reset and press Enter to confirm:",
		action: func(m *btModel) tea.Cmd {
			return m.do(actResetAll, "", "Resetting all settings…")
		},
	})
}

// askNewPassword is what follows a reset: without a password the server stays
// locked, so the dashboard asks for one straight away.
func (m *btModel) askNewPassword() tea.Cmd {
	return m.openEdit(&btEdit{
		key:    setPassword,
		title:  "Set a New Master Password",
		secret: true,
		help:   "The settings were cleared, so the server has no password and refuses every request. Set one now; the server uses it after a restart.",
		submit: (*btModel).saveNewPassword,
	})
}

// saveNewPassword saves the post-reset password and offers the restart that
// makes it live.
func (m *btModel) saveNewPassword(value string) tea.Cmd {
	if value == "" {
		m.closeModal()
		m.setFlash("No password set yet: the server stays locked until [1] sets one.", true, btFlashResult)
		return nil
	}
	m.edit.token = m.token + 1
	return m.set(setPassword, value)
}

// confirmRestartAfterPassword asks whether to restart now, which is when the
// new password starts being used.
func (m *btModel) confirmRestartAfterPassword() tea.Cmd {
	return m.openConfirm(&btConfirm{
		title: "Restart CloudVault?",
		lines: []string{
			"The new password is saved. The running server still uses the old one",
			"until it restarts.",
		},
		accept: "Restart now",
		action: func(m *btModel) tea.Cmd { return m.do(actRestart, "", "Restarting CloudVault…") },
	})
}

// openUninstall asks for the word "uninstall", listing everything that goes.
func (m *btModel) openUninstall() tea.Cmd {
	return m.openTyped(&btTyped{
		title: "Full Uninstall",
		lines: []string{
			stRed.Render("This removes CloudVault from this computer."),
			"",
			"• Stops and removes the cloudvault service.",
			"• Resets the Tailscale serve settings and disconnects from the mesh.",
			"• Disables tailscaled and uninstalls the Tailscale package.",
			"• Removes the command links and the installed copy of the program.",
			"• Deletes " + stWhite.Render(btShortPath(m.snap.ConfigFile, 40)) + " and the Tailscale identity.",
			"",
			stMuted.Render("Your files in " + btShortPath(m.cfg.StorageDir, 30) + " are dealt with next."),
		},
		word:   "uninstall",
		prompt: "Type uninstall and press Enter to confirm:",
		action: (*btModel).askKeepFiles,
	})
}

// askKeepFiles is the second half of the uninstall: the files are the one
// thing worth a separate question, so keeping them is the default and
// deleting them needs its own word.
func (m *btModel) askKeepFiles() tea.Cmd {
	return m.openTyped(&btTyped{
		title: "Keep your files?",
		lines: []string{
			"The storage folder is " + stWhite.Render(m.cfg.StorageDir) + ".",
			"",
			"Press Enter to keep every file in it.",
			"Type " + stRed.Render("delete-storage") + " to delete the folder and everything in it.",
		},
		word:   "delete-storage",
		prompt: "Enter keeps the files; delete-storage deletes them:",
		action: func(m *btModel) tea.Cmd {
			m.deleteStorage = true
			return m.leaveForUninstall()
		},
		onEmpty: func(m *btModel) tea.Cmd {
			m.deleteStorage = false
			return m.leaveForUninstall()
		},
	})
}

// leaveForUninstall quits the dashboard and lets the caller run the
// uninstaller in the restored terminal.
func (m *btModel) leaveForUninstall() tea.Cmd {
	m.exit = btExitUninstall
	m.quitting = true
	return tea.Quit
}
