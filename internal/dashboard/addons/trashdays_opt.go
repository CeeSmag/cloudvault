package addons

import (
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [11] Keep Deleted Files: how many days a deleted file waits in the trash
// before the server removes it for good. The library's ready-made number
// setting; the config file keeps it (cloudvault.trash_days).
var trashdaysOpt = stdaddons.Number[dashboard.State]{
	Key:     "cloudvault.trash_days",
	Label:   "Keep Deleted Files",
	Unit:    "days",
	Min:     1,
	Max:     3650,
	Default: 30,
	Help:    "Days a deleted file or folder waits in the trash before the server removes it for good (1 to 3650).",
}
