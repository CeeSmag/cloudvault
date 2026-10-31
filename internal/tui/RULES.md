# TUI Architectural & Isolation Rules (`internal/tui`)

This document defines the **mandatory architectural rules, decoupling constraints, and component isolation standards** that all contributors and AI coding agents **must strictly follow** when writing code for the CloudVault Terminal User Interface (`internal/tui` and `internal/tui/addons`).

---

## 1. Core Principle: Complete Decoupling & Single-File Self-Containment

> [!IMPORTANT]
> **Every Page, Section panel, Widget component, and Menu Option MUST be 100% self-contained, completely decoupled, and isolated.**
>
> Adding, modifying, or removing any page, section, widget, or option must **NEVER** require edits to engine core files (`de_*.go`, `cv_backend.go`, etc.) or central registry tables. Deleting any single add-on file must never break compilation or cause runtime panics.

### The Golden Rule of Zero-Edit Extension

> [!WARNING]
> **Zero-Edit Single-File Rule**:
> When adding a new **Page**, **Section**, **Widget**, or **Option**, you must **only need to add one single file** without editing any other existing files.
>
> **Avoid editing existing files at all costs.** Touching or modifying existing files when introducing a new add-on is strictly prohibited unless fundamentally unavoidable and of the utmost critical importance.
>
> If an add-on requires configuration persistence, custom backend actions, modal dialogs, keyboard bindings, or live telemetry hooks, **all of them must be contained and registered within that single new file** using the engine's dynamic hooks (`RegisterAddonInstaller`, `tui.RegisterBackendAction`, `m.RegisterSectionBuilder`, etc.).

### Objectives of Strict Isolation
1. **Maximum Maintainability**: Changes to a component remain localized entirely within its single file or dedicated directory.
2. **Maximum Reusability**: Components and widgets can be moved, reused across pages, or ported to other projects without entangled dependencies.
3. **Zero-Edit Extensibility**: New features, menu options, and telemetry panels are added simply by dropping a new file into `internal/tui/addons/`.

---

## 2. Component Taxonomy & Isolation Standards

All UI elements must follow the prefix and structural taxonomy defined below:

| Type | Prefix / Pattern | Responsibility | Isolation Rule |
| :--- | :--- | :--- | :--- |
| **Page** | `page<N>_*.go` | Full dashboard tab / screen | Tab number `<N>` in filename reflects its tab order (`page1_`, `page2_`, `page3_`). Encapsulates page definition, section layout attachment, and tab badge. Registered via `RegisterAddonInstaller` with `.WithOrder(<N>0)`. |
| **Section** | `sec_*.go` | Interactive menu section | Bordered panel containing selectable menu options (`items`). Registered via `m.RegisterSectionBuilder`. |
| **Widget** | `widget_*.go` | Telemetry / display panel | Dedicated visualizer or telemetry panel (read-only charts, vitals, status gauges; no menu items). Registered via `m.RegisterSectionBuilder`. |
| **Component** | `comp_*.go` | Reusable UI primitive | Pure, project-independent visualizer/control logic (e.g. waveform, braille, meter, slider). Must not depend on domain models or external global state. |
| **Menu Option** | `opt_*.go` | Interactive menu item & modal | Encapsulates option registration (`tui.NewItem`), live badge callback, interactive modal, key handlers, sub-views, and backend action logic. |

---

## 3. Mandatory Rules for Menu Options (`opt_*.go`)

Every menu option add-on (e.g. options `[10]` to `[99]`) must be completely self-contained in its own file (`opt_<feature>.go`).

### A. Self-Registration via `init()`
Options must register themselves inside `init()` using `RegisterAddonInstaller`:
```go
func init() {
    RegisterAddonInstaller(func(m *tui.Model) {
        m.RegisterAddon("settings", tui.NewItem(
            25,                     // Unique option number
            "Option Label",         // Menu title
            OptionBadgeFunc,        // Badge rendering func(*tui.Model) string
            OpenOptionModal,        // Modal opener func(*tui.Model) tea.Cmd
        ).WithOrder(50))
    })
}
```

### B. Encapsulated Backend Actions & Logic
Options requiring custom backend logic or configuration persistence must **NOT** pollute `cv_backend.go`. Instead:
1. Register custom actions dynamically using `tui.RegisterBackendAction("action_name", fn)` within `init()`.
2. Dispatch actions from the modal via `m.Do("action_name", arg, pendingText)`.
3. Or execute tasks asynchronously using `m.RunTask("task_tag", pendingText, taskFunc)`.

### C. Self-Contained Modal & Input Handling
Any modal opened by an option must define its own modal struct, render logic, and `HandleKey` method within the same file:
- Do not add modal definitions to generic engine files.
- Modal state must be encapsulated within the modal struct (e.g. `Cursor int`, `ActiveStep int`), never in package-level globals.

---

## 4. Mandatory Rules for Section Panels (`sec_*.go`)

1. **Independent Builders**: Each section must be constructed via a dedicated builder function `Build<Name>Section(m *tui.Model) tui.Section`.
2. **No Hard-Coded Page Layouts**: Sections must not hard-code assumptions about which other sections exist on the page. Section layout sizing (`section_gap`, `page_section_gap`) is managed by the engine layout system.
3. **Isolated Data Hooking**: If a section requires custom polling, live telemetry samples, or event hooks, it must register them using `m.RegisterDataHook` or `m.RegisterTickHook`.

---

## 5. Three-Tier Architecture & Dependency Boundaries

To preserve architectural integrity, the three tiers of the TUI must adhere to strict import boundaries:

```text
Tier 1: Dashboard Engine (internal/tui)
   ▲  Zero dependency on Tier 2 or Tier 3 (enforced by guard tests)
   │
Tier 2: Universal Add-ons (internal/tui/addons/universal)
   ▲  Pure project-independent utilities; zero CloudVault imports
   │
Tier 3: Project Add-ons (internal/tui/addons)
      Consumes Tier 1 and Tier 2 APIs; strictly self-contained
```

1. **Tier 1 (Engine)**: Must never import `internal/tui/addons` or project-specific domain packages (`internal/storage`, `internal/api`).
2. **Tier 2 (Universal Add-ons)**: Must never import CloudVault domain packages or project configs.
3. **Cross-Add-on Independence**: Files inside `internal/tui/addons/` must never create tight cross-file couplings with each other. If shared types are needed, they must belong to Tier 1 (`internal/tui`) or Tier 2.

---

## 6. Verification & Test Safety

Whenever add-ons or TUI components are modified or added:
1. **Pass All Unit Tests**:
   ```bash
   go test -race ./internal/tui/...
   ```
2. **Pass Guard Tests**:
   Ensure `guard_test.go` passes, verifying that the engine remains strictly independent of add-ons.
3. **Clean Deletion Test**:
   Temporarily deleting any `opt_*.go` file must not prevent the remaining codebase from compiling.
