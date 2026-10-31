# CloudVault TUI — Engine & Add-on Architecture Guide

This document explains how the CloudVault Terminal User Interface (`internal/tui`) works, how the **Dashboard Engine** is decoupled from **Add-ons / Plugins** (`internal/tui/addons`), and how to modify or extend every layer of the TUI.

---

## 1. Architecture Overview (3-Tier Portable Design)

The TUI is organized into three strictly separated tiers so the **Engine** and **Universal Add-ons** can be copied into any Go project without CloudVault dependencies:

```text
cmd/cloudvault/main.go
  ├── imports cloudvault/internal/tui                    (Tier 1: Dashboard Engine)
  └── imports _ "cloudvault/internal/tui/addons"          (Tier 3: CloudVault Add-ons)
        └── imports cloudvault/internal/tui/addons/universal (Tier 2: Universal Add-ons)
```

1. **Tier 1 — Dashboard Engine (`internal/tui`)**:
   - Owns the Bubble Tea v2 model (`btModel` / `tui.Model`), terminal frame sizing, page tab bar, multi-section layout engine (`page.go`), menu/telemetry section renderer (`section.go`), keyboard router (`keys.go`), modal overlay host, sub-view navigation stack, reusable UI widgets (`ChoiceRows`, `SliderBar`, `Panel`, `Popup`, `btMeter`, `btBraille`), and backend bridge (`backend.go`).
   - **Zero dependency on `internal/tui/addons` or `internal/tui/addons/universal`**: Enforced automatically by `TestBTEngineIsIndependentOfAddons` in `guard_test.go`.
2. **Tier 2 — Universal Add-ons (`internal/tui/addons/universal`)**:
   - Project-independent add-ons that work in **any** project using the Engine:
     - `universal/theme.go`: Option `[19] Section Gap` and `SectionGapModal` (the 4-directional spacing sliders for Terminal-to-Page, Page-to-Section, Section-to-Section, and Section-to-Option).
     - `universal/prompts.go`: Reusable `EditModal` (text/password input), `ConfirmModal` (Y/N confirmation), `TypedModal` (type-phrase confirmation), and `NoticeModal` (scrollable read-only report/card pop-up).
   - **Zero project-specific imports**: Enforced automatically by `TestBTUniversalAddonsAreProjectIndependent` in `guard_test.go`.
3. **Tier 3 — Project Add-ons (`internal/tui/addons`)**:
   - Owns CloudVault's window title, top header (`page1_monitor.go`), dashboard pages (`page1_monitor.go`, `page2_setup.go`, `page3_theme.go`), interactive options (`[1]`–`[20]` and `[99]`), pop-up modals (`Modal`), full-screen sub-views (`SubView`), keyboard shortcuts, and lifecycle hooks.
   - **100% Self-Contained Add-on Architecture**: Every file in `internal/tui/addons/` (`opt_storage.go`, `opt_trash.go`, `opt_transcode.go`, `opt_junk.go`, `opt_workers.go`, `opt_danger.go`, `opt_diagnostics.go`, `opt_network.go`, `opt_tailscale.go`, etc.) is fully self-contained. It registers its own option items, shortcuts, sub-views, restart settings, and lifecycle hooks via `RegisterAddonInstaller` in its `init()` function:
     ```go
     func init() {
         RegisterAddonInstaller(func(m *tui.Model) {
             m.RegisterRestartSettings(tui.SetStorageLimit, tui.SetDiskReserve)
             m.RegisterAddon("settings", tui.NewItem(10, "Storage Limits", ...))
         })
     }
     ```
   - Adding a new add-on or modifying an existing one never requires editing central registries or engine files.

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

### Dashboard Engine (`de_*.go`)

| File | Purpose |
| :--- | :--- |
| `de_dashboard.go` | Core `btModel` struct, `Init`/`Update`/`View` loop, header/footer rendering, automatic footer hint generation (`autoPageHints`), dynamic page navigation (`nextDashPage`, `setDashPage`), and modal overlay compositing |
| `de_api.go` | Complete public API exported for `internal/tui/addons` (types, constants, styles, constructors, registration hooks, state accessors, and backend command triggers) |
| `de_page.go` | `btPage` definition, `SectionLayoutMode` constants, 4-directional Page-to-Section padding (`renderPage`), and 1/2/3/4+ section panel layout algorithms (`renderPageSections`) |
| `de_section.go` | `btSection` and `btItem` types, 4-directional Section-to-Option padding (`btMenuBody`), per-panel cursor management (`moveCursor`, `movePanel`), and multi-digit number jump (`typeDigit`, `findItemByPrefix`) |
| `de_sections.go` | Declarative dashboard page lookup (`dashPages()`, `section(id)`, `sectionsByID(ids...)`), and section builder dispatch (`buildMenuSection`) |
| `de_keys.go` | Keyboard router (`onKey`, `dashKey`, `navKey`, `modalKey`, `pageKey`, `textPageKey`) and scroll key handling (`btScrollKey`) |
| `de_layout.go` | Frame dimension constants, 4-layer spacing min/max/default constants and runtime variables, `btFrame`, `btOverlay`, `btClipHeight`, `btFitSegments`, `btFitHints`, and `btTooSmallNotice` |
| `de_panel.go` | Bordered panel renderer (`btPanel`, `btPanelRule`, `btDivider`) and block layout helpers (`btVStack`, `btHJoin`, `btBlank`) |
| `de_widgets.go` | Progress meters (`btMeter`), braille sparklines (`btBraille`), modal choice rows (`btChoiceRows`), discrete sliders (`btSliderBar`), and rate formatters (`btRate`) |
| `de_theme.go` | 24-bit color palette (`hexBorder`, `hexCyan`, `hexGreen`, etc.), Lipgloss styles (`stBorder`, `stTitle`, `stKey`, etc.), and gradient interpolation (`btGradient`) |
| `de_text.go` / `de_ansi.go` | ANSI-aware string width (`btWidth`), truncation (`btTrunc`), padding (`btPad`, `btFit`, `btCenter`), word wrapping (`btWrap`), byte formatting (`btBytes`), and modal backdrop splicing (`btSlice`) |
| `de_msgs.go` / `de_exec.go` | Bubble Tea message types (`btTickMsg`, `btDataMsg`, `btResultMsg`, `btSudoMsg`) and interactive terminal command execution (`sudo`, `journalctl`) |
| `de_run.go` | Generic entrypoints (`runBubbleDashboard`, `RunWithBackend`), alternate-scroll mode (`DEC 1007`), standard logger capture, and decoupled post-exit lifecycle hook dispatch |
| `de_series.go` | Circular ring buffer for time-series charts (`timeSeries`) |

### CloudVault Application Domain (`cv_*.go`)

| File | Purpose |
| :--- | :--- |
| `cv_backend.go` | `realBackend` implementation bridging `dashBackend` to CloudVault config, systemd, ufw, tailscale, and diagnostics |
| `cv_types.go` | Domain data types (`Config`, `SpaceFacts`, `dashSnapshot`, `diagSnapshot`) and public `RunBubbleDashboard` entrypoint |
| `cv_data.go` | Background telemetry polling loop and live dashboard snapshot aggregator |
| `cv_vault.go` | Storage folder, vault file count, and trash retention size calculations |
| `cv_restart.go` | Setting restart tracking and pending apply diff checks |
| `cv_selfheal.go` | Pre-flight configuration and systemd service self-repair launch checks |
| `cv_uninstall.go` | Step-by-step uninstaller wizard executed after dashboard termination |
| `cv_diag.go` | Health diagnostics self-tests, doctor runners, and structured log collector |

### Operating System & Host Integration (`os_*.go`)

| File | Purpose |
| :--- | :--- |
| `os_metrics.go` | Linux `/proc` filesystem telemetry reader (CPU, RAM, load averages, uptime) |
| `os_service.go` | Systemd unit generation, service status queries, and CloudVault daemon HTTP API client (`callService`) |
| `os_tailscale.go` | Tailscale daemon status query, peer list parsing, CLI integration, and QR login |
| `os_browser.go` | Desktop browser environment detector and URL launcher (`xdg-open`, `gio`, etc.) |

### Universal Add-ons (`internal/tui/addons/universal/`)

| File | Purpose |
| :--- | :--- |
| `universal/theme.go` | Project-independent `Theme` section builder (`"theme"`), option `[19] Section Gap`, and `SectionGapModal` (4-option spacing menu + interactive slider) |
| `universal/prompts.go` | Project-independent `EditModal` (single-line text/password input), `ConfirmModal` (Y/N confirmation), `TypedModal` (type-phrase confirmation), and `NoticeModal` (scrollable read-only report/card pop-up) |

### Project Add-ons (`internal/tui/addons/`)

Files in `internal/tui/addons/` follow a clear semantic naming taxonomy:
- `page_*.go`: Full dashboard pages (tabs)
- `sec_*.go`: Telemetry & menu section panels
- `opt_*.go`: Individual menu option add-ons
- `comp_*.go`: Reusable visualization & UI components
- `template_*.go.example`: Copy-paste starter templates for new options and widgets

| File | Purpose |
| :--- | :--- |
| `install.go` | `Install(m *tui.Model)` — wires CloudVault's title, header, pages, and global handlers, and executes all self-contained add-on installers registered via `RegisterAddonInstaller` |
| `prompts.go` | Re-exports universal modals (`EditModal`, `ConfirmModal`, `TypedModal`, `NoticeModal`), and defines CloudVault's `StopModal` (`Ctrl+Q`) and `InvalidHint` |
| `sec_theme.go` | Self-contained add-on: registers `universal.BuildThemeSection` and re-exports `ThemeOptions`, `SectionGapBadge`, `OpenSectionGap`, and `SectionGapModal` |
| `opt_color_theme.go` | Self-contained add-on: registers terminal color palettes (Catppuccin Mocha, Dracula, Nord, CloudVault Teal) into the engine's theme registry and attaches option `[20] Color Theme` to section `"theme"` with an interactive popup selector modal |
| `comp_dual_waveform.go` | Reusable visualizer component: `DualWaveform` mirrored bi-directional Braille waveform with center divider axis, implementing `DualStreamVisualizer` |
| `page1_monitor.go` | Self-contained tab page: `BuildCloudVaultHeader` and registers Tab 1 `Monitor` (`order: 10`) |
| `page2_setup.go` | Self-contained tab page: registers Tab 2 `First-Time Setup` (`order: 20`) with dynamic badge lookup |
| `page3_theme.go` | Self-contained tab page: registers Tab 3 `Theme` (`order: 30`) |
| `sec_setup.go` | `First-Time Setup` section builder (`"setup"`), steps `[1]`–`[4]`, `StartServer` (`s` shortcut handler), and `RegisterSetupStep` registry |
| `opt_network.go` | Self-contained add-on: registers setup step `[5] Local Network Access` and `NetSubView` (`ViewNet`) |
| `opt_tailscale.go` | Self-contained add-on: registers setup step `[6] Remote Access (Tailscale)`, `TSSubView` (`ViewTS`), `"t"` shortcut, `TrackLogin` tick hook, and `LoginModal` |
| `opt_diagnostics.go` | Self-contained add-on: registers option `[16] Diagnostics & Logs` in Quick Actions, shortcuts `"d"` and `"l"`, sub-views (`ViewDiag`, `ViewLogs`, `ViewStreams`), and diagnostic modals |
| `widget_cv_system.go` | Self-contained widget add-on: registers `cv_system` (`CloudVault System`) live telemetry section into Page 1 (`Monitor`), CPU/RAM/Disk meters, disk storage breakdown, daemon status, and uptime |
| `widget_ts_status.go` | Self-contained widget add-on: registers `ts_status` (`Tailscale status`) live telemetry section into Page 1 (`Monitor`), Endpoint, Peers, and SSL Cert |
| `widget_net_monitor.go` | Self-contained widget add-on: registers `net_monitor` (`Network Monitor`) live telemetry section into Page 1 (`Monitor`), network traffic throughput and live Braille waveform |
| `widget_disk_io.go` | Self-contained widget add-on: registers `disk_io` (Disk I/O Activity) telemetry section into Page 1 (`Monitor`), 1s tick sampler for `/proc/diskstats`, and `DualStreamVisualizer` mirrored waveform |
| `sec_actions.go` | `Quick Actions` section builder (`"actions"`), core options `[7]` Open Web App, `[8]` Restart Server, `[9]` Stop Server, and `o`/`r`/`x` shortcut handlers |
| `sec_settings.go` | `Settings` section builder (`"settings"`) and option `[11] Keep Deleted Files` |
| `opt_storage.go` | Self-contained add-on: registers option `[10] Storage Limits` in Settings, restart settings (`SetStorageLimit`, `SetDiskReserve`), and `StorageModal` |
| `opt_trash.go` | Self-contained add-on: registers option `[12] Trash` in Quick Actions and `TrashModal` |
| `opt_transcode.go` | Self-contained add-on: registers option `[13] Video Transcoding` in Settings, restart setting (`SetHardwareAccel`), and `HwAccelModal` |
| `opt_junk.go` | Self-contained add-on: registers option `[14] Junk File Filter` in Settings, restart setting (`SetIgnoreJunk`), and `JunkFilterModal` |
| `opt_workers.go` | Self-contained add-on: registers option `[18] Upload Workers` in Settings, restart setting (`SetUploadWorkers`), and `UploadWorkersModal` |
| `opt_danger.go` | Self-contained add-on: registers options `[17] Reset All Settings` and `[99] Uninstall CloudVault` in Settings, plus post-reset hook (`HandleDangerResult`) |

### Test Suite Files (`internal/tui/*_test.go` & `addons/*_test.go`)

| File | Purpose |
| :--- | :--- |
| `main_test.go` | `TestMain` sandbox setup (isolates `HOME`/`XDG_CONFIG_HOME` to a temp dir and blocks real `sudo`/`systemctl`/`ufw` calls) |
| `de_*_test.go` | Dashboard engine test suites (`de_guard_test.go`, `de_flow_test.go`, `de_render_test.go`, `de_widgets_test.go`, `de_fake_test.go`, `de_run_test.go`, `de_helpers_test.go`, `de_addons_init_test.go`) |
| `cv_*_test.go` | Domain-specific CloudVault unit tests (`cv_backend_test.go`, `cv_restart_test.go`, `cv_selfheal_test.go`, `cv_storage_test.go`, `cv_trash_test.go`, `cv_junk_test.go`) |
| `os_*_test.go` | Operating system host integration tests (`os_browser_test.go`, `os_service_test.go`) |
| `addons/addons_test.go` | Direct unit tests for the `internal/tui/addons` package |

---

## 4. Current Dashboard Pages, Sections & Options

The dashboard currently defines **3 pages** self-registered from `internal/tui/addons/page1_monitor.go`, `page2_setup.go`, and `page3_theme.go`:

### Page 1: `Monitor` (`btDashMonitor`)
- **Layout**: `Layout2Top1Bottom` / `LayoutGrid2x2` (Side-by-side on top for CloudVault System and Tailscale status; side-by-side on bottom for Network Monitor and Disk I/O; falls back to stacked/summary on narrow terminals)
- **Sections**:
  1. `CloudVault System` (`cv_system`, built by `addons.BuildCVSystemSection`): CPU, RAM, Disk, Storage, Network sparkline, Daemon status, Uptime
  2. `Tailscale status` (`ts_status`, built by `addons.BuildTSStatusSection`): Endpoint, Peers, SSL Cert
  3. `Network Monitor` (`net_monitor`, built by `addons.BuildNetMonitorSection`): Live streaming network traffic Braille waveform
  4. `Disk I/O Activity` (`disk_io`, built by `addons.BuildDiskIOSection`): Read/Write rate, IOPS, physical disk names, and live Braille throughput sparkline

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
     - `[14]` Junk File Filter *(opens `JunkFilterModal`)*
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
| `[1]` | **Space Between Terminal and Page** | `terminal_page_gap` | `SetTerminalPageGap` (`"terminal_page_gap"`) | `0..6` | `0` | **4 directions** (top, bottom, left, right) around the entire page inside the terminal (`dashboard.go:dashScreen()`) |
| `[2]` | **Space Between Page and Section** | `page_section_gap` | `SetPageSectionGap` (`"page_section_gap"`) | `0..6` | `0` | **4 directions** (top, bottom, left, right) between the page header/footer/edges and the section panels (`page.go:renderPage()`) |
| `[3]` | **Space Between Sections** | `section_gap` | `SetSectionGap` (`"section_gap"`) | `0..10` | `2` | Horizontal space between adjacent side-by-side section panels (`page.go:renderPageSections()`) |
| `[4]` | **Space Between Section and Option** | `section_option_gap` | `SetSectionOptionGap` (`"section_option_gap"`) | `0..6` | `0` | **4 directions** (top, bottom, left, right) inside each interactive section's border around its option rows (`section.go:btMenuBody()`) |

> **Small-Terminal Safety**: Whenever the terminal is too small to accommodate the configured padding while keeping the minimum readable content area (`btMinCols = 40`, minimum body height, or minimum menu width), the engine automatically clamps the effective padding down so frames never overflow or panic, even at `1×1`.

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

#### Approach A — Create a 1-file Self-Contained Add-on (Recommended)
Create a new file in `internal/tui/addons/` (e.g., `addons/my_feature.go`) and register it in `init()`. You never need to touch any other file:

```go
package addons

import (
    tea "charm.land/bubbletea/v2"
    "cloudvault/internal/tui"
)

func init() {
    RegisterAddonInstaller(func(m *tui.Model) {
        m.RegisterAddon("actions", tui.NewItem(
            20,
            "Storage File Count",
            func(m *tui.Model) string {
                v := m.Snap().Vault
                if !v.Ready {
                    return tui.StateBadge("measuring…")
                }
                return tui.CountBadge(v.FileCount, "files")
            },
            func(m *tui.Model) tea.Cmd {
                v := m.Snap().Vault
                return OpenNotice(m, &NoticeModal{
                    Title: "Storage File Count",
                    Badge: tui.CountBadge(v.FileCount, "files"),
                    Lines: []string{
                        tui.Row("Files", fmt.Sprintf("%d", v.FileCount)),
                        tui.Row("Folders", fmt.Sprintf("%d", v.DirCount)),
                        tui.Row("Size", tui.Bytes(v.VaultBytes)),
                    },
                })
            },
        ))
    })
}
```

#### Approach B — Add directly to an existing section builder
Open the target section file (`addons/actions.go`, `addons/settings.go`, or `addons/theme.go`) and add a `tui.NewItem(...)`.

#### Approach C — Run an ad-hoc background task without engine modification
Use `m.RunTask` to run an async job with live footer feedback:

```go
func(m *tui.Model) tea.Cmd {
    return m.RunTask("my_check", "Analyzing files…", func(cfg tui.Config) (string, error) {
        // Run background work here
        return "Analysis complete: all good", nil
    })
}
```

**What the engine handles automatically when you add an option:**
- Cursor navigation (`↑`/`↓`, `j`/`k`, `PgUp`/`PgDn`, `Home`/`End`)
- Multi-digit number jump (typing `20` from **any** page on the dashboard jumps directly to the page, section, and row of `[20]`)
- Section header item count badge (e.g., `[1 option]` $\rightarrow$ `[2 options]`)
- Badge column alignment next to labels

---

### Guide 2: Move Sections Between Pages or Reorder Pages

Each page self-registers its sections in its dedicated file (`page1_monitor.go`, `page2_setup.go`, `page3_theme.go`):

```go
// internal/tui/addons/page1_monitor.go
m.RegisterPage(tui.NewPage(
	tui.DashMonitor,
	"Monitor",
	"",
	"",
	tui.Layout2Top1Bottom,
	m.SectionsByID("cv_system", "ts_status", "net_monitor"),
	nil,
	CVMonitorFallback,
).WithOrder(10))
```
			"",
			tui.LayoutAuto,
			m.SectionsByID("setup", "actions", "settings"),
			func(m *tui.Model) string {
				if steps := SetupSteps(m); steps != nil {
					return SetupBadge(steps)
				}
				return ""
			},
			nil,
		),
		tui.NewPage(
			tui.DashTheme,
			"Theme",
			"",
			"",
			tui.LayoutAuto,
			m.SectionsByID("theme"),
			nil,
			nil,
		),
	}
}
```

- **Moving a section**: Move `"setup"`, `"actions"`, `"settings"`, or `"theme"` in `m.SectionsByID(...)` from one page to another.
- **Changing how sections are arranged on a page**: Change the `SectionLayoutMode` argument on `tui.NewPage` (e.g. `tui.LayoutAuto`, `tui.LayoutColumns`, `tui.LayoutRows`, `tui.Layout1Top2Bottom`, `tui.Layout2Top1Bottom`, `tui.LayoutGrid2x2`).
- **Automatic updates**:
  - `Tab` / `Shift+Tab` page cycling, `Tab Page X/Y` numbering, `↑↓ Move`, `←→ Panel` (shown only when a page has $\ge 2$ interactive sections), `↵ Open`, and number-key jumping across pages all update automatically.

---

### Guide 3: Create a Brand-New Menu Section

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
2. **Add `"backup"` to any page's `m.SectionsByID(...)` list** in `addons/page_monitor.go`!

---

### Guide 4: Create a Self-Contained Widget / Telemetry Section

To create a live telemetry panel (like `widget_disk_io.go` or `widget_cv_system.go`) in a single self-contained file with **zero edits to existing files**:

```go
package addons

import (
    "fmt"
    tea "charm.land/bubbletea/v2"
    "cloudvault/internal/tui"
)

func init() {
    RegisterAddonInstaller(func(m *tui.Model) {
        // 1. Register the custom section builder
        m.RegisterSectionBuilder("disk_io", BuildDiskIOSection)
        // 2. Attach it to Page 1 (Monitor) dynamically
        m.RegisterPageSection(tui.DashMonitor, "disk_io")
        // 3. Register a 1-second tick hook to update data
        m.RegisterTickHook(sampleDiskIOTick)
    })
}

func BuildDiskIOSection(m *tui.Model) tui.Section {
    return tui.NewCustomSection(
        "disk_io",
        "Disk I/O Activity",
        diskIOBadge(),
        "storage read & write throughput",
        11,
        renderDiskIO,
    )
}

func renderDiskIO(m *tui.Model, innerW, innerH int) []string {
    return []string{
        tui.Row("Read", fmt.Sprintf("%s 12.4 MB/s", tui.StGreen.Render("▲"))),
        tui.Row("Write", fmt.Sprintf("%s 3.1 MB/s", tui.StCyan.Render("▼"))),
    }
}
```

---

### Guide 5: Create a New Dashboard Page

Define a page ID with `tui.NewDashPageID(10)` and register the page in `addons/page_monitor.go` / `addons/install.go` without touching engine files:
```go
var DashBackups = tui.NewDashPageID(10)

m.RegisterPage(tui.NewPage(
    DashBackups,
    "Backups",
    "",
    "",
    tui.LayoutAuto,
    m.SectionsByID("backup"),
    nil,
    nil,
))
```
Because `pageSect` and `pageCur` use `map[btDashPage]` and `nextDashPage` / `autoPageHints` derive page count from `len(m.dashPages())`, no hardcoded page counts or footer hints need to be edited.

---

### Guide 6: Create a Custom Pop-up Modal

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

- **For simple text/password input, Y/N confirmation, typed phrase confirmation, or scrollable info cards**, reuse the universal modals in `addons/universal/prompts.go` (re-exported in `addons/prompts.go`):
  - `OpenEdit(m, &EditModal{Key: tui.SetListen, Title: "...", Current: "...", Help: "...", Secret: false})`
  - `OpenConfirm(m, &ConfirmModal{Title: "...", Lines: []string{"..."}, Accept: "Confirm", Action: func(m *tui.Model) tea.Cmd { ... }})`
  - `OpenTyped(m, &TypedModal{Title: "...", Lines: []string{"..."}, Word: "RESET", Prompt: "...", Action: func(m *tui.Model) tea.Cmd { ... }})`
  - `OpenNotice(m, &NoticeModal{Title: "...", Badge: "...", Lines: []string{"..."}})` (scrollable read-only report pop-up)
- **For a custom interactive modal** (like `SectionGapModal` in `addons/universal/theme.go` or `UploadWorkersModal` in `addons/opt_workers.go`):
  1. Define a modal kind ID with `var ModalMyPopup = tui.NewModalKind(100)` (no need to edit `dashboard.go`).
  2. Implement `Kind()`, `HandleKey(m, msg)`, and `Render(m, cols, rows)` in `internal/tui/addons/`, using `tui.ChoiceRows(...)` for numbered option lists or `tui.SliderBar(...)` for discrete sliders.
  3. Open it from any option's `run` callback via `m.OpenModal(&MyModal{...})` and close it via `m.CloseModal()`.

---

### Guide 7: Create a Full-Screen Sub-View

A full-screen drill-down page (like `[5] Local Network Access`, `[6] Remote Access (Tailscale)`, or `[16] Diagnostics & Logs`) implements `tui.SubView`:

```go
type SubView interface {
    Render(m *Model, cols, rows int) []string
    Sections(m *Model) []Section
    HandleKey(m *Model, key string) tea.Cmd
    ScrollSurface(m *Model) (Scroll, bool)
    OnDataUpdated(m *Model)
}
```

Embed `tui.MenuSubView` to inherit default `HandleKey`, `ScrollSurface`, and `OnDataUpdated` implementations automatically:

1. Define a view ID with `var ViewMyPage = tui.NewViewID(100)`.
2. Embed `tui.MenuSubView` and implement `Render` (using `m.RenderSubScreen(cols, rows, tui.NewPageChrome(...))`) and `Sections(m)`.
3. Register it in `addons/install.go` with `m.RegisterSubView(ViewMyPage, MySubView{})`.
4. Navigate to it from any option with `m.SetView(ViewMyPage)`.

---

### Guide 8: How to Copy & Reuse This Engine in Another Project

Because Tier 1 (Engine) and Tier 2 (`addons/universal`) are decoupled from CloudVault's domain logic, you can reuse them in another Go project in 3 steps:

1. **Copy the core engine & universal add-on files**:
   - Engine UI files: `dashboard.go`, `page.go`, `section.go`, `sections.go`, `keys.go`, `layout.go`, `panel.go`, `widgets.go`, `theme.go`, `text.go`, `ansi.go`, `msgs.go`, `exec.go`, `engine_api.go`.
   - Universal add-ons: `addons/universal/theme.go` (`[19] Section Gap` 4-layer spacing sliders) and `addons/universal/prompts.go` (`EditModal`, `ConfirmModal`, `TypedModal`).
2. **Create your new project's `addons/install.go`**:
   ```go
   func Install(m *tui.Model) {
       m.SetWindowTitle("MyApp")
       m.RegisterHeaderBuilder(func(m *tui.Model) []tui.Segment {
           return []tui.Segment{
               tui.NewSegment(tui.StWhite.Render("MyApp v1.0"), 100),
               tui.NewSegment(tui.StGreen.Render(m.Clock()), 80),
           }
       })
       m.RegisterSectionBuilder("main", BuildMainSection)
       m.RegisterSectionBuilder("theme", universal.BuildThemeSection)
       m.RegisterPage(
           tui.NewPage(tui.NewDashPageID(1), "Main", "", "", tui.LayoutAuto, m.SectionsByID("main"), nil, nil),
           tui.NewPage(tui.NewDashPageID(2), "Theme", "", "", tui.LayoutAuto, m.SectionsByID("theme"), nil, nil),
       )
   }
   ```
3. **Implement the `Backend` interface** for your new application's config and actions, and run via:
   ```go
   err := tui.RunWithBackend(ctx, myBackend, tui.ViewDash)
   ```

---

### Guide 9: Add a New Persisted Setting or Backend Action

When a new option needs to save a setting to `~/.config/couldvault-config.json` or run a system action:

1. **Config field**: Add the field to `Config` in `internal/config/config.go` (and mirror it in `internal/tui/types.go` if needed).
2. **Backend key**:
   - In `internal/tui/backend.go`: Add a `set...` or `act...` constant and handle it inside `realBackend.Set(key, value)` or `realBackend.Do(action, arg)`.
   - In `internal/tui/fake_test.go`: Handle the same key in `fakeBackend.Set` or `fakeBackend.Do` so unit tests can assert on `f.has("set:...")` without touching the host system.
3. **Export constant**: Export `Set...` or `Act...` in `internal/tui/engine_api.go` (and call `m.RegisterRestartSettings(tui.SetMyKey)` in `addons/install.go` if saving it should auto-restart a running server).

---

## 7. Engine API Quick Reference (`internal/tui/engine_api.go`)

| Category | Key Functions / Methods |
| :--- | :--- |
| **Plugin Registration** | `RegisterPluginInstaller(fn)`, `m.SetWindowTitle(title)`, `m.RegisterHeaderBuilder(fn)`, `m.RegisterServiceOnlineChecker(fn)`, `m.RegisterDataHook(fn)`, `RegisterExitHandler(kind, fn)`, `m.RegisterExitHandler(kind, fn)`, `m.RegisterPage(pages...)`, `m.RegisterPageSection(page, sectionIDs...)`, `m.RegisterSectionBuilder(id, fn)`, `m.RegisterAddon(sectionID, items...)`, `m.RegisterTabBadge(id, fn)`, `m.RegisterSubView(view, sv)`, `m.RegisterShortcut(key, fn)`, `m.RegisterRestartSettings(keys...)`, `m.RegisterCtrlQ(fn)`, `m.RegisterInvalidKeyHint(fn)`, `m.RegisterTickHook(fn)`, `m.RegisterResultHook(fn)` |
| **Constructors & IDs** | `NewDashboardModel(b)`, `RunWithBackend(ctx, b, view)`, `NewPage(...)`, `NewSection(...)`, `NewCustomSection(...)`, `NewItem(...)`, `NewPageChrome(...)`, `NewHint(...)`, `NewSegment(...)`, `NewDashPageID(int)`, `NewViewID(int)`, `NewModalKind(int)`, `m.SectionsByID(ids...)` |
| **Navigation & Overlays** | `m.OpenModal(modal)`, `m.CloseModal()`, `m.SetView(view)`, `m.Back()`, `m.Quit()`, `m.ExitWith(kind, msg)`, `m.LeaveForUninstall(deleteStorage)`, `m.ExitKind()`, `m.DeleteStorage()` |
| **Backend Commands** | `m.Set(key, value)`, `m.Do(action, arg, pending)`, `m.DoDirect(action, arg)`, `RegisterBackendAction(action, fn)`, `m.RunTask(tag, pending, fn)`, `m.Refresh()`, `m.OpenURL(url)`, `m.ExportReport()`, `m.FollowJournal()` |
| **Feedback & Badges** | `m.SetFlash(text, bad, duration)`, `m.FlashResult(text, err)`, `OnOff(bool)`, `StateBadge(text)`, `CountBadge(n, what)`, `m.WithNotApplied(badge, keys...)`, `m.RestartBadge()` |
| **Layout & Widgets** | `Panel(title, badge, sub, w, h, body)`, `Popup(title, badge, w, body)`, `ChoiceRows(num, label, badge, detail, inner, selected)`, `SliderBar(val, min, max, maxW)`, `ModalWidth(cols, want)`, `VStack(blocks...)`, `HJoin(gap, left, right...)`, `Frame(lines, cols, rows)`, `Wrap(text, width)`, `Row(label, value)`, `Meter(pct, w)`, `MeterWidth(inner)`, `Braille(vals, scale, w, h)`, `Rate(bps)`, `RateShort(bps)`, `GraphScale(vals)`, `GraphRows(w, spare)`, `Resample(samples, end, window, n)`, `m.NetSamples()` |
| **Styles (`theme.go`)** | `StBorder`, `StTitle`, `StCyan`, `StKey`, `StGreen`, `StMint`, `StAmber`, `StOrange`, `StRed`, `StMuted`, `StWhite`, `StTrack`, `StCursor` |

---

## 8. Testing & Verification

### Safety & Isolation Guarantees
- All TUI tests run against `fakeBackend` (`fake_test.go`) and **never** touch `~/.config/couldvault-config.json`, `systemd`, `ufw`, `tailscale`, or `sudo`.
- `TestMain` (`main_test.go`) redirects `HOME` and `XDG_CONFIG_HOME` to a temporary directory and blocks real privileged commands during `go test`.

### Key Test Suites
- `guard_test.go`:
  - `TestBTEngineIsIndependentOfAddons`: Fails if any non-test file in `internal/tui` imports `internal/tui/addons`.
  - `TestBTUniversalAddonsAreProjectIndependent`: Fails if any file in `internal/tui/addons/universal` imports project-specific packages.
  - `TestBTEngineCoreDoesNotImportDomainPackages`: Fails if any of the 16 core UI engine files import CloudVault domain packages (`config`, `storage`, `system`, `firewall`, `activity`, `logging`, `tailscale`, `diag`, `tray`).
  - `TestBTEngineDoesNotCallUninstallerDirectly`: Fails if `run.go` directly calls the domain uninstaller instead of using `RegisterExitHandler`.
  - `TestBTExitHandlerRegistrationAndDispatch`: Verifies that post-exit handlers are executed with the active Backend and flags upon termination.
  - `TestBTDoesNotUseTheOldEngine` & `TestBTRunsNoPrivilegedCommandsItself`: Enforces clean rendering and test isolation.
- `render_test.go`:
  - `TestBTEveryModalFitsEverySize`: Verifies every page, sub-view, and modal renders cleanly down to `1×1` without panicking or overflowing frame bounds.
  - `TestBTDashboardKeepsItsElements`: Verifies all pages, sections, and options render expected telemetry and labels.
  - `TestBTPageSectionLayouts1To4`: Verifies 1-, 2-, 3-, and 4-section layout modes.
- `flow_test.go`:
  - End-to-end keyboard navigation, `Tab` / `Shift+Tab` page cycling, `←` / `→` section switching, number jumping (`[1]`–`[19]`, `[99]`), modal flows, and 4-directional spacing slider tests (`TestBTThemePageAndSectionGapSlider`).

### Verification Commands

Run these commands from the repository root (`/path/to/cloudvault`) before committing any TUI changes:

```bash
gofmt -l .
go vet ./...
go test -race -short ./internal/tui/...
./scripts/build.sh --backend
```
