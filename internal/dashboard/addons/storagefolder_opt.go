package addons

import (
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [2] Choose Storage Folder: where the uploaded files are kept.
var storagefolderOpt = dashboard.Option{
	Label: "Choose Storage Folder",
	Badge: func(c *dashboard.Ctx) string {
		th, st := c.Theme(), c.State().Snap.Setup.Storage
		switch {
		case st.IsDone():
			return th.Green.Render("[" + th.G.Check + " " + st.Detail + "]")
		case st.IsWrong():
			return th.Amber.Render("[! " + st.Detail + "]")
		}
		return th.Red.Render("[" + th.G.Cross + " " + st.Detail + "]")
	},
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		return &modal.Edit[dashboard.State]{
			Title:   "Choose Storage Folder",
			Current: c.State().Snap.Settings.StorageDir,
			Help:    "Where your uploaded files are kept. It is created if it does not exist. Restart the server ([8]) after changing it.",
			Pending: "Saving the storage folder...",
			Save:    c.State().Settings.SetStorageFolder,
		}
	},
}
