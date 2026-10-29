# Add-ons Developer Guide (`internal/tui/addons`)

Welcome to the CloudVault TUI Add-ons package! This directory contains all self-contained dashboard pages, widget panels, menu options, and interactive modals.

---

## 1. File Naming Taxonomy

All files in this directory belong to `package addons`. To make navigating the codebase effortless, files are named with semantic prefixes:

| Prefix | Role | Examples | Purpose |
| :--- | :--- | :--- | :--- |
| `page_*.go` | **Dashboard Pages** | `page_monitor.go`, `page_setup.go`, `page_diagnostics.go` | Full tabs/screens reachable via `Tab` / `Shift+Tab`. |
| `sec_*.go` | **Section Panels** | `sec_cv_system.go`, `sec_ts_mesh.go`, `sec_disk_io.go` | Telemetry or menu boxes rendered on a page. |
| `opt_*.go` | **Menu Options** | `opt_storage.go`, `opt_trash.go`, `opt_danger.go` | Numbered items in menus (`[10]`, `[12]`, `[99]`). |
| `comp_*.go` | **Components** | `comp_single_waveform.go`, `comp_dual_waveform.go`, `wave_scaler.go` | Swappable visualizer, waveform, and range-optimization components. |
| *(core)* | **Registries & Base** | `install.go`, `prompts.go`, `theme.go` | Bootstrap setup and modal re-exports. |

---

## 2. Quickstart: Adding a New Menu Option (3 Steps)

You can add a new option to **Quick Actions** or **Settings** in a single file with **zero edits to any existing file**:

1. Copy [`template_option.go.example`](template_option.go.example) to `addons/opt_myfeature.go`.
2. Register your option in `init()`:
   ```go
   func init() {
       RegisterAddonInstaller(func(m *tui.Model) {
           m.RegisterAddon("settings", tui.NewItem(
               25,                     // Option number [25]
               "My Feature Setting",   // Menu label
               MyBadgeFunc,            // Badge callback
               OpenMyModal,            // Action on Enter
           ))
       })
   }
   ```
3. Run `go test ./...` and `scripts/build.sh --backend`. Done! Your option is live.

---

## 3. Quickstart: Adding a New Live Telemetry Widget (3 Steps)

To add a new live monitoring panel to **Page 1 (Monitor)**:

1. Copy [`template_widget.go.example`](template_widget.go.example) to `addons/sec_mywidget.go`.
2. Register the builder and attach it to the page in `init()`:
   ```go
   func init() {
       RegisterAddonInstaller(func(m *tui.Model) {
           m.RegisterSectionBuilder("my_widget", BuildMyWidgetSection)
           m.RegisterPageSection(tui.DashMonitor, "my_widget")
       })
   }
   ```
3. Implement `BuildMyWidgetSection` and its render callback using `tui.Row(...)`, `tui.Meter(...)`, or `tui.Braille(...)`.

---

## 4. UI Engine Building Blocks

When building add-on content, you have access to the engine's built-in formatting and styling primitives:

### Rows & Layout
- `tui.Row("Label", value)`: Formats a standard 2-column key-value row (`Label  Value`).
- `tui.Panel(title, badge, sub, w, h, content)`: Renders a framed panel with top inverted tab and bottom border.
- `tui.Meter(percent, width)`: Renders a segmented colored progress meter (`[■■■■■■······]`).
- `tui.MeterWidth(inner)`: Calculates the ideal meter cell width for the current panel width.
- `tui.Braille(values, scale, w, h)`: Renders an ultra-compact braille sparkline chart.
- `tui.Rate(bps)` / `tui.RateShort(bps)`: Formats transfer rates (`▲ 1.2 MB/s`).
- `tui.Bytes(bytes)`: Formats data size (`14.2 GB`).

### Interactive Modals (`addons/prompts.go`)
- `OpenConfirm(m, &ConfirmModal{...})`: Displays a clean Y/N confirmation pop-up.
- `OpenEdit(m, &EditModal{...})`: Displays a single-line text or password input field.
- `OpenTyped(m, &TypedModal{...})`: Requires the user to type a specific word to proceed (e.g. `delete-storage`).
- `OpenNotice(m, &NoticeModal{...})`: Displays a scrollable read-only card or report.

### Styles & Colors (`tui.*`)
- `tui.StWhite`, `tui.StGreen`, `tui.StCyan`, `tui.StAmber`, `tui.StRed`, `tui.StMuted`, `tui.StBorder`
- `tui.OnOff(bool)`: Returns `[ON ✓]` in green or `[OFF ✗]` in red.
