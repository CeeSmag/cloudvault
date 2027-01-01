package addons

import (
	"context"
	"strconv"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [11] Trash Retention. A running server is told at once; the row says so when it was not.
var trashdaysOpt = stdaddons.Number[dashboard.State]{
	ID: "trashdays", Label: "Trash Retention",
	Unit: "days",
	Min:  1,
	Max:  3650,
	Help: "Days a deleted file stays in the trash before it is permanently deleted. " +
		"A longer period also applies to files already in the trash; a shorter one only to files deleted from now on.",
	Status: func(s dashboard.State) dashygotui.Status {
		return s.Applied(strconv.Itoa(s.Snap.Settings.TrashDays)+" days", s.Snap.Service.Pending.TrashDays)
	},
	Get: func(s dashboard.State) int { return s.Snap.Settings.TrashDays },
	Save: func(ctx context.Context, s dashboard.State, days int) (string, error) {
		return s.Settings.SetTrashDays(ctx, strconv.Itoa(days))
	},
}
