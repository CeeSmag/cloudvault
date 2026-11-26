package main

import "cloudvault/internal/install"

var (
	forceInstall bool
	noInstall    bool
)

func checkAndPromptSelfInstall() {
	install.CheckAndPrompt(install.Options{
		Force: forceInstall,
		Skip:  forceServer || noInstall,
	})
}
