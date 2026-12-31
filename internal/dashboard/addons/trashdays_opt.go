package addons

import (
	"context"
	"strconv"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [11] Keep Deleted Files. A running server is told at once; the row says so when it was not.
var trashdaysOpt = stdaddons.Number[dashboard.State]{
	ID: "trashdays", Label: "Keep Deleted Files",
	Unit: "days",
	Min:  1,
	Max:  3650,
	Help: "How many days a deleted file waits in the trash, where you can still bring it back. After that it is gone for good. " +
		"More days also count for what is in the trash already; with fewer, a file keeps the days it had when it was deleted.",
	Status: func(s dashboard.State) dashygotui.Status {
		return s.Applied(strconv.Itoa(s.Snap.Settings.TrashDays)+" days", s.Snap.Service.Pending.TrashDays)
	},
	Get: func(s dashboard.State) int { return s.Snap.Settings.TrashDays },
	Save: func(ctx context.Context, s dashboard.State, days int) (string, error) {
		return s.Settings.SetTrashDays(ctx, strconv.Itoa(days))
	},
}
