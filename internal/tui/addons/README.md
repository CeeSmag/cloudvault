# Add-ons Developer Guide (`internal/tui/addons`)

Welcome to the CloudVault TUI Add-ons package! This directory contains all self-contained dashboard pages, widget panels, menu options, and interactive modals.

---

## 1. File Naming Taxonomy

All files in this directory belong to `package addons`. To make navigating the codebase effortless, files are named with semantic prefixes:

| Prefix | Role | Examples | Purpose |
| :--- | :--- | :--- | :--- |
| `page<N>_*.go` | **Dashboard Pages** | `page1_monitor.go`, `page2_setup.go`, `page3_theme.go` | Full tabs/screens reachable via `Tab` / `Shift+Tab`. Number `<N>` reflects tab bar order. |
| `widget_*.go` | **Telemetry Widgets** | `widget_cv_system.go`, `widget_ts_status.go`, `widget_net_monitor.go`, `widget_disk_io.go` | Read-only visualizer, graph, and live telemetry panels (no menu options). |
| `sec_*.go` | **Section Panels** | `sec_setup.go`, `sec_actions.go`, `sec_settings.go`, `sec_theme.go` | Bordered panels containing interactive menu items (`items`). |
| `opt_*.go` | **Menu Options** | `opt_storage.go`, `opt_trash.go`, `opt_diagnostics.go`, `opt_network.go` | Numbered items in menus (`[10]`, `[12]`, `[16]`) with modals and sub-views. |
| `comp_*.go` | **Components** | `comp_single_waveform.go`, `comp_dual_waveform.go` | Swappable visualizer, waveform, and range-optimization components. |
| *(core)* | **Registries & Base** | `install.go`, `prompts.go` | Bootstrap setup and modal re-exports. |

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

1. Copy [`template_widget.go.example`](template_widget.go.example) to `addons/widget_mywidget.go`.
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
