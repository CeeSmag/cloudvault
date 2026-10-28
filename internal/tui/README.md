# CloudVault TUI — Engine & Add-on Architecture Guide

This document explains how the CloudVault Terminal User Interface (`internal/tui`) works, how the **Dashboard Engine** is decoupled from **Add-ons / Plugins** (`internal/tui/addons`), and how to modify or extend every layer of the TUI.

---

## 1. Architecture Overview

The TUI is split into two packages with a strict one-way dependency boundary:

```text
cmd/cloudvault/main.go
  ├── imports cloudvault/internal/tui          (Dashboard Engine)
  └── imports _ "cloudvault/internal/tui/addons" (Built-in Add-ons / Plugins)
```

1. **Dashboard Engine (`internal/tui`)**:
   - Owns the Bubble Tea v2 model (`btModel` / `tui.Model`), terminal frame sizing, page tab bar, multi-section layout engine (`page.go`), menu/telemetry section renderer (`section.go`), keyboard router (`keys.go`), modal overlay host, sub-view navigation stack, and backend system bridge (`backend.go`).
   - **Zero dependency on `internal/tui/addons`**: The engine never imports `internal/tui/addons`. This invariant is enforced automatically by `TestBTEngineIsIndependentOfAddons` in `bt_guard_test.go`.
2. **Add-ons Package (`internal/tui/addons`)**:
   - Owns all interactive options (`[1]`–`[19]` and `[99]`), section builders (`setup`, `actions`, `settings`, `theme`), pop-up modals (`Modal`), full-screen sub-views (`SubView`), keyboard shortcuts, and lifecycle hooks.
   - Registers itself with the engine at startup via `init()` in `addons/install.go`:
     ```go
     func init() {
         tui.RegisterPluginInstaller(Install)
     }
     ```
   - Whenever `newBTModel(b)` constructs a dashboard model, it runs all registered `PluginInstaller` functions on the new `*tui.Model`.

---

## 2. Visual & Structural Hierarchy

Every screen on the main dashboard follows a 4-level containment hierarchy, plus optional overlays and sub-views:

```text
Terminal Window (cols × rows)
 └─ [1] Terminal-to-Page Gap (0..6 cells, 4 directions: top/bottom/left/right)
     └─ Page (Header + Body + Footer)
         └─ [2] Page-to-Section Gap (0..6 cells, 4 directions: top/bottom/left/right)
             └─ Section Panels (arranged by SectionLayoutMode, separated by [3] Section-to-Section Gap 0..10)
                 └─ [4] Section-to-Option Gap (0..6 cells, 4 directions: top/bottom/left/right)
                     └─ Options / Items ([1], [2], ... with label and right-aligned state badge)
```

| Concept | Internal Type (`internal/tui`) | Exported Alias (`engine_api.go`) | Responsibility |
| :--- | :--- | :--- | :--- |
| **Model** | `btModel` | `tui.Model` | Root Bubble Tea state, active view/page/modal, cursor state, backend snapshot |
| **Page** | `btPage` | `tui.Page` | One tab in the main dashboard (`Monitor`, `First-Time Setup`, `Theme`) |
| **Section** | `btSection` | `tui.Section` | One bordered panel on a page (either an interactive option menu or a live telemetry panel) |
| **Option / Item** | `btItem` (`btOption`) | `tui.Item` (`tui.Option`) | One numbered, selectable row (`[1]`–`[19]`, `[99]`) with a label, live badge callback, and `run` action |
| **Pop-up Modal** | `Modal` / `ScrollableModal` / `ResultModal` | `tui.Modal` / `tui.ScrollableModal` / `tui.ResultModal` | Centered overlay box drawn on top of the active page |
| **Sub-View** | `SubView` | `tui.SubView` | Full-screen drill-down page (`ViewNet`, `ViewTS`, `ViewDiag`, `ViewLogs`, `ViewStreams`) |

---

## 3. File Map

### Engine (`internal/tui/`)

| File | Purpose |
| :--- | :--- |
| `dashboard.go` | Core `btModel` struct, `Init`/`Update`/`View` loop, header/footer rendering, automatic footer hint generation (`autoPageHints`), dynamic page navigation (`nextDashPage`, `setDashPage`), and modal overlay compositing |
| `engine_api.go` | Complete public API exported for `internal/tui/addons` (types, constants, styles, constructors, registration hooks, state accessors, and backend command triggers) |
| `page.go` | `btPage` definition, `SectionLayoutMode` constants, 4-directional Page-to-Section padding (`renderPage`), and 1/2/3/4+ section panel layout algorithms (`renderPageSections`) |
| `section.go` | `btSection` and `btItem` types, 4-directional Section-to-Option padding (`btMenuBody`), per-panel cursor management (`moveCursor`, `movePanel`), and multi-digit number jump (`typeDigit`, `findItemByPrefix`) |
| `sections.go` | Declarative dashboard page list (`dashPages()`), section builder dispatch (`buildRegisteredSection`), and live telemetry panels (`cvSystemSection`, `tsMeshSection`) |
| `keys.go` | Keyboard router (`onKey`, `dashKey`, `navKey`, `modalKey`, `pageKey`, `textPageKey`) and scroll key handling (`btScrollKey`) |
| `layout.go` | Frame dimension constants, 4-layer spacing min/max/default constants and runtime variables, `btFrame`, `btClipHeight`, `btVStack`, and `btHJoin` |
| `panel.go` | Bordered panel renderer (`btPanel`, `btPanelRule`, `btDivider`) |
| `widgets.go` | Progress meters (`btBar`), sparklines (`btSparkline`), byte formatters (`btBytes`), QR rendering (`renderQR`), and key-value rows (`btRow`) |
| `theme.go` | 24-bit color palette (`hexBorder`, `hexCyan`, `hexGreen`, etc.), Lipgloss styles (`stBorder`, `stTitle`, `stKey`, etc.), and gradient interpolation (`btGradient`) |
| `text.go` / `ansi.go` | ANSI-aware string width (`btWidth`), truncation (`btTrunc`), padding (`btPad`, `btFit`, `btCenter`), word wrapping (`btWrap`), and modal backdrop splicing (`btSpliceRow`) |
| `msgs.go` / `exec.go` | Bubble Tea message types (`btTickMsg`, `btSnapMsg`, `btResultMsg`, `btSudoMsg`) and interactive terminal command execution (`sudo`, `journalctl`) |
| `run.go` | Entrypoint (`runBubbleDashboard`), alternate-scroll mode (`DEC 1007`), standard logger capture, and post-exit uninstall handoff |
| `backend.go` | `btBackend` interface and `realBackend` implementation bridging `config`, `systemd`, `ufw`, `tailscale`, and diagnostics |
| `data.go`, `diag.go`, `restart.go`, `selfheal.go`, `service.go`, `service_client.go`, `system_metrics.go`, `tailscale.go`, `tailscale_info.go`, `types.go`, `uninstall.go`, `vault_usage.go` | Telemetry collectors, health checks, self-healing, restart tracking, and system integration helpers |

### Add-ons (`internal/tui/addons/`)

| File | Purpose |
| :--- | :--- |
| `install.go` | `Install(m *tui.Model)` — wires all section builders, sub-views, shortcuts, and hooks into the engine |
| `setup.go` | `First-Time Setup` section builder (`"setup"`) and options `[1]`–`[6]` |
| `actions.go` | `Quick Actions` section builder (`"actions"`), options `[7]`, `[8]`, `[9]`, `[12]`, `[16]`, and `s`/`o`/`r`/`x` shortcut handlers |
| `settings.go` | `Settings` section builder (`"settings"`) and options `[10]`, `[11]`, `[13]`, `[14]`, `[18]`, `[17]`, `[99]` |
| `theme.go` | `Theme` section builder (`"theme"`), option `[19] Section Gap`, and `SectionGapModal` (4-option spacing menu + interactive slider) |
| `prompts.go` | Reusable `EditModal` (single-line text/password input), `ConfirmModal` (Y/N confirmation), `TypedModal` (type-phrase confirmation), `StopModal` (`Ctrl+Q`), and `InvalidHint` |
| `network.go` | Option `[5] Local Network Access` sub-view (`NetSubView`) |
| `tailscale.go` | Option `[6] Remote Access (Tailscale)` sub-view (`TSSubView`) and `LoginModal` |
| `storage.go` | Option `[10] Storage Limits` modal (`StorageModal`) |
| `trash.go` | Option `[12] Trash` modal (`TrashModal`) |
| `transcode.go` | Option `[13] Video Transcoding` modal (`HwAccelModal`) |
| `junk.go` | Option `[14] Junk File Filter` modal (`JunkModal`) |
| `workers.go` | Option `[18] Upload Workers` modal (`UploadWorkersModal`) |
| `diagnostics.go` | Option `[16] Diagnostics & Logs` sub-view (`DiagSubView`), live logs/streams sub-view (`TextPageSubView`), `DoctorModal`, `ErrorsModal`, and `ExportModal` |
| `danger.go` | Options `[17] Reset All Settings` and `[99] Uninstall CloudVault` + post-reset hook (`HandleDangerResult`) |

---

## 4. Current Dashboard Pages, Sections & Options

The dashboard currently defines **3 pages** in `m.dashPages()` (`internal/tui/sections.go`):

### Page 1: `Monitor` (`btDashMonitor`)
- **Layout**: `LayoutColumns` (2 side-by-side live telemetry panels; falls back to stacked/summary on narrow terminals)
- **Sections**:
  1. `CloudVault System` (`m.cvSystemSection()`): CPU, RAM, Disk, Storage, Network sparkline, Daemon status, Uptime
  2. `Tailscale Mesh & Proxy` (`m.tsMeshSection()`): IP, Endpoint, Proxy, Peers, SSL Cert, Traffic, Peer list

### Page 2: `First-Time Setup` (`btDashSetup`, aliased by `btDashActions`)
- **Layout**: `LayoutAuto` (`Layout1Top2Bottom` for 3 sections: Section 1 spans full width on top; Sections 2 and 3 sit side-by-side on the bottom)
- **Sections**:
  1. **`First-Time Setup`** (`id: "setup"`, built by `addons.BuildSetupSection`):
     - `[1]` Set Master Password
     - `[2]` Choose Storage Folder
     - `[3]` Start the Server
     - `[4]` Start Automatically at Boot
     - `[5]` Local Network Access *(opens `ViewNet` sub-view)*
     - `[6]` Remote Access (Tailscale) *(opens `ViewTS` sub-view)*
  2. **`Quick Actions`** (`id: "actions"`, built by `addons.BuildActionsSection`):
     - `[7]` Open Web App
     - `[8]` Restart Server
     - `[9]` Stop Server
     - `[12]` Trash *(opens `TrashModal`)*
     - `[16]` Diagnostics & Logs *(opens `ViewDiag` sub-view)*
  3. **`Settings`** (`id: "settings"`, built by `addons.BuildSettingsSection`):
     - `[10]` Storage Limits *(opens `StorageModal`)*
     - `[11]` Keep Deleted Files *(opens `EditModal` for `SetTrashTTL`)*
     - `[13]` Video Transcoding *(opens `HwAccelModal`)*
     - `[14]` Junk File Filter *(opens `JunkModal`)*
     - `[18]` Upload Workers *(opens `UploadWorkersModal`)*
     - `[17]` Reset All Settings *(opens `TypedModal`)*
     - `[99]` Uninstall CloudVault *(opens `ConfirmModal` -> `TypedModal`)*

### Page 3: `Theme` (`btDashTheme`)
- **Layout**: `LayoutAuto`
- **Sections**:
  1. **`Theme`** (`id: "theme"`, built by `addons.BuildThemeSection`):
     - `[19]` Section Gap *(opens `SectionGapModal` with 4 spacing sliders)*

---

## 5. The 4-Layer Spacing & Layout System

### 5.1 Four Configurable Spacing Layers (`[19] Section Gap`)

All 4 spacing settings are persisted in `~/.config/couldvault-config.json` and take effect immediately on save:

| # | Setting Name | Config JSON Key | `Set(...)` Key | Range | Default | Direction / Effect |
| :-: | :--- | :--- | :--- | :-: | :-: | :--- |
| `[1]` | **Space Between Terminal and Page** | `terminal_page_gap` | `SetTerminalPageGap` (`"terminal_page_gap"`) | `0..6` | `0` | **4 directions** (top, bottom, left, right) around the entire page inside the terminal (`dashboard.go:View()`) |
| `[2]` | **Space Between Page and Section** | `page_section_gap` | `SetPageSectionGap` (`"page_section_gap"`) | `0..6` | `0` | **4 directions** (top, bottom, left, right) between the page header/footer/edges and the section panels (`page.go:renderPage()`) |
| `[3]` | **Space Between Sections** | `section_gap` | `SetSectionGap` (`"section_gap"`) | `0..10` | `2` | Horizontal space between adjacent side-by-side section panels (`page.go:renderPageSections()`) |
| `[4]` | **Space Between Section and Option** | `section_option_gap` | `SetSectionOptionGap` (`"section_option_gap"`) | `0..6` | `0` | **4 directions** (top, bottom, left, right) inside each interactive section's border around its option rows (`section.go:btMenuBody()`) |

> **Small-Terminal Safety**: Whenever the terminal is too small to accommodate the configured padding while keeping the minimum readable content area (`btMinCols = 36`, minimum body height, or minimum menu width), the engine automatically clamps the effective padding down so frames never overflow or panic, even at `1×1`.

### 5.2 Section Layout Modes (`SectionLayoutMode` in `page.go`)

Each page in `dashPages()` specifies a `layout` field that controls how `renderPageSections` arranges 1, 2, 3, or 4+ sections:

- `LayoutAuto` (default):
  - **1 section**: Full width $\times$ full body height.
  - **2 sections**: Side-by-side columns when `cols >= 80 && body >= 8`, otherwise stacked vertically.
  - **3 sections**: `Layout1Top2Bottom` (Section 0 spans full width on top; Sections 1 and 2 sit side-by-side below).
  - **4 sections**: `LayoutGrid2x2` (2×2 grid: Sections 0 & 1 on top, Sections 2 & 3 on bottom).
- `LayoutColumns`: Places all sections side-by-side horizontally.
- `LayoutRows`: Stacks all sections vertically from top to bottom.
- `Layout1Top2Bottom`: 3-section layout with 1 wide panel on top and 2 side-by-side panels on the bottom.
- `Layout2Top1Bottom`: 3-section layout with 2 side-by-side panels on top and 1 wide panel on the bottom.
- `LayoutGrid2x2`: 4-section 2×2 grid layout.

---

## 6. How to Modify & Extend the TUI

### Guide 1: Add a New Option to an Existing Section

Every option is created with `tui.NewItem(num, label, badgeFn, runFn)`.

#### Approach A — Add to the built-in section list in `internal/tui/addons/`
Open the target section file (`addons/setup.go`, `addons/actions.go`, `addons/settings.go`, or `addons/theme.go`) and append a `tui.NewItem(...)`:

```go
tui.NewItem(
    20,
    "Compact Header",
    func(m *tui.Model) string {
        return tui.OnOff(true) // right-aligned badge, e.g. [ON ✓] or [OFF ✗]
    },
    func(m *tui.Model) tea.Cmd {
        m.SetFlash("✓ Toggled Compact Header", false, tui.FlashResult)
        return nil
    },
)
```

#### Approach B — Register dynamically from `Install()` (`addons/install.go`)
You can attach extra options to any section by its ID (`"setup"`, `"actions"`, `"settings"`, `"theme"`) without editing the section file:

```go
m.RegisterAddon("theme", tui.NewItem(
    20,
    "Compact Header",
    func(m *tui.Model) string { return tui.StateBadge("default") },
    func(m *tui.Model) tea.Cmd { return nil },
))
```

**What the engine handles automatically when you add an option:**
- Cursor navigation (`↑`/`↓`, `j`/`k`, `PgUp`/`PgDn`, `Home`/`End`)
- Multi-digit number jump (typing `20` from **any** page on the dashboard jumps directly to the page, section, and row of `[20]`)
- Section header item count badge (e.g., `[1 option]` $\rightarrow$ `[2 options]`)
- Badge column alignment next to labels

---

### Guide 2: Move Sections Between Pages or Reorder Pages

All page-to-section assignments live in **one place**: `dashPages()` in `internal/tui/sections.go`:

```go
func (m *btModel) dashPages() []btPage {
	return []btPage{
		{
			id:     btDashMonitor,
			title:  "Monitor",
			layout: LayoutColumns,
			sections: func(m *btModel) []btSection {
				return []btSection{m.cvSystemSection(), m.tsMeshSection()}
			},
			// ...
		},
		{
			id:         btDashSetup,
			title:      "First-Time Setup",
			shortTitle: "Setup",
			layout:     LayoutAuto,
			sections: func(m *btModel) []btSection {
				return []btSection{m.setupSection(), m.actionsSection(), m.settingsSection()}
			},
		},
		{
			id:     btDashTheme,
			title:  "Theme",
			layout: LayoutAuto,
			sections: func(m *btModel) []btSection {
				return []btSection{m.themeSection()}
			},
		},
	}
}
```

- **Moving a section**: Move `m.actionsSection()`, `m.settingsSection()`, `m.setupSection()`, or `m.themeSection()` from one page's `sections` slice to another.
- **Changing how sections are arranged on a page**: Change `layout` on that `btPage` (e.g. `LayoutAuto`, `LayoutColumns`, `LayoutRows`, `Layout1Top2Bottom`, `Layout2Top1Bottom`, `LayoutGrid2x2`).
- **Automatic updates**:
  - `Tab` / `Shift+Tab` page cycling, `Tab Page X/Y` numbering, `↑↓ Move`, `←→ Panel` (shown only when a page has $\ge 2$ interactive sections), `↵ Open`, and number-key jumping across pages all update automatically from `dashPages()`.

---

### Guide 3: Create a Brand-New Section

1. **In `internal/tui/addons/`**, write a builder function and register it in `Install(m *tui.Model)` (`addons/install.go`):
   ```go
   func BuildBackupSection(m *tui.Model) tui.Section {
       items := []tui.Item{
           tui.NewItem(20, "Run Backup Now",
               func(m *tui.Model) string { return tui.StateBadge("idle") },
               func(m *tui.Model) tea.Cmd {
                   m.SetFlash("Starting backup…", false, tui.FlashHint)
                   return nil
               },
           ),
       }
       return tui.NewSection(
           "backup",
           "Backups",
           tui.CountBadge(len(items), "tools"),
           "snapshots & schedules",
           false,
           items...,
       )
   }
   ```
   And in `addons/install.go`:
   ```go
   m.RegisterSectionBuilder("backup", BuildBackupSection)
   ```
2. **In `internal/tui/sections.go`**, include `m.withSectionAddons(m.buildRegisteredSection("backup", "Backups"))` in the desired page's `sections` slice inside `dashPages()`.

---

### Guide 4: Create a New Dashboard Page

1. Add a `btDashPage` constant in `internal/tui/dashboard.go` (and export it in `internal/tui/engine_api.go` if add-ons need to reference it).
2. Add a `btPage` entry to `dashPages()` in `internal/tui/sections.go`:
   ```go
   {
       id:     btDashBackups,
       title:  "Backups",
       layout: LayoutAuto,
       sections: func(m *btModel) []btSection {
           return []btSection{m.withSectionAddons(m.buildRegisteredSection("backup", "Backups"))}
       },
   },
   ```
   Because `pageSect` and `pageCur` use `map[btDashPage]` and `nextDashPage` / `autoPageHints` derive page count from `len(m.dashPages())`, no hardcoded page counts or footer hints need to be edited.

---

### Guide 5: Create a Custom Pop-up Modal

A pop-up modal implements `tui.Modal` (and optionally `tui.ScrollableModal` or `tui.ResultModal`):

```go
type Modal interface {
    Kind() ModalKind
    HandleKey(m *Model, msg tea.KeyPressMsg) tea.Cmd
    Render(m *Model, cols, rows int) []string
}

type ScrollableModal interface {
    Modal
    ScrollMax(m *Model, cols, rows int) int
}

type ResultModal interface {
    Modal
    OnResult(m *Model, msg ResultMsg) (handled bool, cmd tea.Cmd)
}
```

- **For simple text/password input, Y/N confirmation, or typed phrase confirmation**, reuse the built-in modals in `addons/prompts.go`:
  - `OpenEdit(m, &EditModal{Key: tui.SetListen, Title: "...", Current: "...", Help: "...", Secret: false})`
  - `OpenConfirm(m, &ConfirmModal{Title: "...", Lines: []string{"..."}, Accept: "Confirm", Action: func(m *tui.Model) tea.Cmd { ... }})`
  - `OpenTyped(m, &TypedModal{Title: "...", Lines: []string{"..."}, Word: "RESET", Prompt: "...", Action: func(m *tui.Model) tea.Cmd { ... }})`
- **For a custom interactive modal** (like `SectionGapModal` in `addons/theme.go` or `UploadWorkersModal` in `addons/workers.go`):
  1. Add a `btModalKind` constant in `dashboard.go` and export it in `engine_api.go`.
  2. Implement `Kind()`, `HandleKey(m, msg)`, and `Render(m, cols, rows)` in `internal/tui/addons/`.
  3. Open it from any option's `run` callback via `m.OpenModal(&MyModal{...})` and close it via `m.CloseModal()`.

---

### Guide 6: Create a Full-Screen Sub-View

A full-screen drill-down page (like `[5] Local Network Access`, `[6] Remote Access (Tailscale)`, or `[16] Diagnostics & Logs`) implements `tui.SubView`:

```go
type SubView interface {
    Sections(m *Model) []Section
    HandleKey(m *Model, key string) tea.Cmd
    Render(m *Model, cols, rows int) []string
}
```

1. Add a `btView` constant in `dashboard.go` and export it in `engine_api.go`.
2. Implement `SubView` in `internal/tui/addons/` (use `m.RenderSubScreen(cols, rows, tui.NewPageChrome(...))` and `m.PageKey(key)` to get standard header, status panel, menu panel, footer hints, and `Esc`/`b` back-stack navigation automatically).
3. Register it in `addons/install.go` with `m.RegisterSubView(tui.ViewMyPage, MySubView{})`.
4. Navigate to it from any option with `m.SetView(tui.ViewMyPage)`.

---

### Guide 7: Add a New Persisted Setting or Backend Action

When a new option needs to save a setting to `~/.config/couldvault-config.json` or run a system action:

1. **Config field**: Add the field to `Config` in `internal/config/config.go` (and mirror it in `internal/tui/types.go` if needed).
2. **Backend key**:
   - In `internal/tui/backend.go`: Add a `set...` or `act...` constant and handle it inside `realBackend.Set(key, value)` or `realBackend.Do(action, arg)`.
   - In `internal/tui/bt_fake_test.go`: Handle the same key in `fakeBackend.Set` or `fakeBackend.Do` so unit tests can assert on `f.has("set:...")` without touching the host system.
3. **Export constant**: Export `Set...` or `Act...` in `internal/tui/engine_api.go` and call `m.Set(tui.SetMyKey, val)` or `m.Do(tui.ActMyAction, arg, pendingMsg)` from your add-on in `internal/tui/addons/`.

---

## 7. Engine API Quick Reference (`internal/tui/engine_api.go`)

| Category | Key Functions / Methods |
| :--- | :--- |
| **Plugin Registration** | `RegisterPluginInstaller(fn)`, `m.RegisterSectionBuilder(id, fn)`, `m.RegisterAddon(sectionID, items...)`, `m.RegisterTabBadge(id, fn)`, `m.RegisterSubView(view, sv)`, `m.RegisterShortcut(key, fn)`, `m.RegisterCtrlQ(fn)`, `m.RegisterInvalidKeyHint(fn)`, `m.RegisterTickHook(fn)`, `m.RegisterResultHook(fn)` |
| **Constructors** | `NewItem(num, label, badgeFn, runFn)`, `NewSection(id, title, badge, subtitle, oneCol, items...)`, `NewPageChrome(title, badge, subtitle, mode, status)`, `NewHint(key, label, style, prio)`, `NewSegment(text, prio)` |
| **Navigation & Overlays** | `m.OpenModal(modal)`, `m.CloseModal()`, `m.SetView(view)`, `m.Back()`, `m.Quit()`, `m.LeaveForUninstall(deleteStorage)` |
| **Backend Commands** | `m.Set(key, value)`, `m.Do(action, arg, pending)`, `m.DoDirect(action, arg)`, `m.Refresh()`, `m.OpenURL(url)`, `m.ExportReport()`, `m.FollowJournal()` |
| **Feedback & Badges** | `m.SetFlash(text, bad, duration)`, `m.FlashResult(text, err)`, `OnOff(bool)`, `StateBadge(text)`, `CountBadge(n, what)`, `m.WithNotApplied(badge, keys...)`, `m.RestartBadge()` |
| **Layout & Framing** | `Panel(title, badge, sub, w, h, body)`, `Popup(title, badge, w, body)`, `ModalWidth(cols, want)`, `VStack(blocks...)`, `HJoin(gap, left, right...)`, `Frame(lines, cols, rows)`, `Wrap(text, width)`, `Row(label, value, w)` |
| **Styles (`theme.go`)** | `StBorder`, `StTitle`, `StCyan`, `StKey`, `StGreen`, `StMint`, `StAmber`, `StOrange`, `StRed`, `StMuted`, `StWhite`, `StTrack`, `StCursor` |

---

## 8. Testing & Verification

### Safety & Isolation Guarantees
- All TUI tests run against `fakeBackend` (`bt_fake_test.go`) and **never** touch `~/.config/couldvault-config.json`, `systemd`, `ufw`, `tailscale`, or `sudo`.
- `TestMain` (`main_test.go`) redirects `HOME` and `XDG_CONFIG_HOME` to a temporary directory and blocks real privileged commands during `go test`.

### Key Test Suites
- `bt_guard_test.go`:
  - `TestBTEngineIsIndependentOfAddons`: Fails if any non-test file in `internal/tui` imports `internal/tui/addons`.
  - `TestBTNoForbiddenCalls`: Verifies no raw ANSI escapes or unsafe calls exist in dashboard files.
- `bt_render_test.go`:
  - `TestBTEveryModalFitsEverySize`: Verifies every page, sub-view, and modal renders cleanly down to `1×1` without panicking or overflowing frame bounds.
  - `TestBTDashboardKeepsItsElements`: Verifies all pages, sections, and options render expected telemetry and labels.
  - `TestBTPageSectionLayouts1To4`: Verifies 1-, 2-, 3-, and 4-section layout modes.
- `bt_flow_test.go`:
  - End-to-end keyboard navigation, `Tab` / `Shift+Tab` page cycling, `←` / `→` section switching, number jumping (`[1]`–`[19]`, `[99]`), modal flows, and 4-directional spacing slider tests (`TestBTThemePageAndSectionGapSlider`).

### Verification Commands

Run these commands from the repository root (`/path/to/cloudvault`) before committing any TUI changes:

```bash
gofmt -l .
go vet ./...
go test -race -short ./internal/tui/...
./scripts/build.sh --backend
```
