package system

import (
	"context"
	"fmt"
	"os"
)

// awakePath is CloudVault's own file among the settings of systemd (a variable for tests).
var awakePath = "/etc/systemd/sleep.conf.d/60-cloudvault.conf"

const awakeConf = `# Made by CloudVault: this computer does not go to sleep, so that the cloud can be reached.
# Without this file it sleeps again as before.
[Sleep]
AllowSuspend=no
AllowHibernation=no
AllowHybridSleep=no
AllowSuspendThenHibernate=no
`

// KeepAwake keeps this computer from going to sleep, also with the lid closed, or lets it
// sleep again as before.
func (Service) KeepAwake(_ context.Context, on bool) (string, error) {
	if !on {
		if err := runPrivilegedQuiet("rm", "-f", awakePath); err != nil {
			return "", fmt.Errorf("could not let this computer sleep again: %w", err)
		}
		return "This computer goes to sleep again as it did before.", nil
	}
	tmp, err := writeTempServiceUnit(awakeConf)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	if err := runPrivilegedQuiet("install", "-D", "-m", "0644", tmp, awakePath); err != nil {
		return "", fmt.Errorf("could not turn sleep off: %w", err)
	}
	return "This computer no longer goes to sleep.", nil
}
