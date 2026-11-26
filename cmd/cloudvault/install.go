package main

import "cloudvault/internal/install"

func checkAndPromptSelfInstall(opts cliOptions) {
	install.CheckAndPrompt(install.Options{
		Force: opts.forceInstall,
		Skip:  opts.forceServer || opts.noInstall,
	})
}
