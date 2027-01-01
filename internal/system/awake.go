package system

import (
	"context"
	"fmt"
	"os"
)

// awakePath is CloudVault's own file among the settings of systemd (a variable for tests).
var awakePath = "/etc/systemd/sleep.conf.d/60-cloudvault.conf"

const awakeConf = `# Created by CloudVault: disables suspend and hibernation, so that the server stays reachable.
# Delete this file to restore the previous sleep settings.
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
			return "", fmt.Errorf("could not enable system sleep: %w", err)
		}
		return "System sleep enabled. The previous sleep settings apply again.", nil
	}
	tmp, err := writeTempServiceUnit(awakeConf)
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	if err := runPrivilegedQuiet("install", "-D", "-m", "0644", tmp, awakePath); err != nil {
		return "", fmt.Errorf("could not disable system sleep: %w", err)
	}
	return "System sleep disabled.", nil
}
