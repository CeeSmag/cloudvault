package addons

// [18] Upload Workers add-on and 3-choice Hardware Evaluation modal.

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/config"
	"cloudvault/internal/system"
	"cloudvault/internal/tui"
)

// UploadWorkersModal is the pop-up for [18] Upload Workers.
type UploadWorkersModal struct {
	Step    int // 0: 3 choices, 1: evaluate details
	Cursor  int // 0: Evaluate, 1: Auto, 2: Manual
	Profile system.SystemProfile
}

func (u *UploadWorkersModal) Kind() tui.ModalKind { return tui.ModalUploadWorkers }

// UploadWorkersBadge shows the parallel upload worker count and system CPU threads.
func UploadWorkersBadge(m *tui.Model) string {
	threads := max(runtime.NumCPU(), 1)
	cfg := m.Cfg()
	val := tui.NormalizeUploadWorkers(cfg.UploadWorkers)
	mode := config.NormalizeUploadWorkersMode(cfg.UploadWorkersMode)
	if mode == config.UploadWorkersModeAuto {
		return tui.StWhite.Render("[Auto - ") + tui.StGreen.Render(fmt.Sprintf("%d", val)) + tui.StWhite.Render(fmt.Sprintf(" / %d threads]", threads))
	}
	return tui.StWhite.Render(fmt.Sprintf("[%d / %d threads]", val, threads))
}

// OpenUploadWorkers opens the 3-choice Upload Workers modal.
func OpenUploadWorkers(m *tui.Model) tea.Cmd {
	cfg := m.Cfg()
	prof := system.EvaluateSystem(cfg.StorageDir)
	cur := 1 // Default to [2] Auto
	if config.NormalizeUploadWorkersMode(cfg.UploadWorkersMode) == config.UploadWorkersModeManual {
		cur = 2 // [3] Manual
	}
	m.OpenModal(&UploadWorkersModal{
		Step:    0,
		Cursor:  cur,
		Profile: prof,
	})
	return nil
}

func (u *UploadWorkersModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	key := tui.KeyName(msg)

	if u.Step == 0 {
		switch key {
		case "up", "k", "shift+tab":
			u.Cursor = (u.Cursor - 1 + 3) % 3
		case "down", "j", "tab":
			u.Cursor = (u.Cursor + 1) % 3
		case "1":
			u.Cursor = 0
			u.Step = 1
		case "2":
			u.Cursor = 1
			return applyUploadWorkersChoice(m, "auto")
		case "3":
			u.Cursor = 2
			return openManualUploadWorkers(m, u.Profile.CeilingWorkers)
		case "esc", "q":
			m.CloseModal()
		case "enter", "space":
			switch u.Cursor {
			case 0:
				u.Step = 1
			case 1:
				return applyUploadWorkersChoice(m, "auto")
			case 2:
				return openManualUploadWorkers(m, u.Profile.CeilingWorkers)
			}
		}
		return nil
	}

	// Step 1: Hardware Evaluation report
	switch key {
	case "1":
		return applyUploadWorkersChoice(m, strconv.Itoa(u.Profile.OptimalWorkers))
	case "2":
		return applyUploadWorkersChoice(m, "auto")
	case "esc", "b", "q":
		u.Step = 0
	case "enter", "space":
		return applyUploadWorkersChoice(m, strconv.Itoa(u.Profile.OptimalWorkers))
	}
	return nil
}

func applyUploadWorkersChoice(m *tui.Model, val string) tea.Cmd {
	m.CloseModal()
	return m.Set(tui.SetUploadWorkers, val)
}

func openManualUploadWorkers(m *tui.Model, ceiling int) tea.Cmd {
	current := tui.NormalizeUploadWorkers(m.Cfg().UploadWorkers)
	var ed *EditModal
	ed = &EditModal{
		Key:     tui.SetUploadWorkers,
		Title:   "Manual Upload Workers",
		Current: fmt.Sprintf("%d (evaluator limit: %d on this system)", current, ceiling),
		Help:    fmt.Sprintf("Enter the number of simultaneous upload workers (1 to %d). More workers speed up multi-file transfers on fast networks; fewer workers reduce disk and Wi-Fi contention. Blank keeps current.", ceiling),
		Submit: func(m *tui.Model, value string) tea.Cmd {
			if value == "" {
				m.CloseModal()
				m.SetFlash("Nothing was changed.", false, tui.FlashHint)
				return nil
			}
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil {
				ed.Err = "Please enter a valid whole number"
				return nil
			}
			if n < 1 {
				ed.Err = "Must be at least 1 worker"
				return nil
			}
			if n > ceiling {
				ed.Err = fmt.Sprintf("Cannot exceed the evaluator limit of %d on this system", ceiling)
				return nil
			}
			ed.Token = m.Token() + 1
			return m.Set(tui.SetUploadWorkers, strconv.Itoa(n))
		},
	}
	return OpenEdit(m, ed)
}

func (u *UploadWorkersModal) Render(m *tui.Model, cols, rows int) []string {
	w := tui.ModalWidth(cols, 68)
	inner := max(w-4, 1)
	cfg := m.Cfg()
	curVal := tui.NormalizeUploadWorkers(cfg.UploadWorkers)
	isAuto := config.NormalizeUploadWorkersMode(cfg.UploadWorkersMode) == config.UploadWorkersModeAuto

	choice := func(num int, label, badge, detail string, selected bool) []string {
		mark := "  "
		if selected {
			mark = tui.StKey.Render("❯") + " "
			label = tui.StWhite.Render(label)
		}
		line := mark + tui.StKey.Render(fmt.Sprintf("[%d]", num)) + " " + label
		if badge != "" && tui.Width(line)+1+tui.Width(badge) <= inner {
			line += " " + badge
		}
		return []string{tui.Trunc(line, inner), tui.StMuted.Render(tui.Trunc("      "+detail, inner))}
	}

	if u.Step == 0 {
		topBadge := tui.StWhite.Render(fmt.Sprintf("%d threads", curVal))
		if isAuto {
			topBadge = tui.StGreen.Render("Auto") + tui.StWhite.Render(fmt.Sprintf(" (%d)", curVal))
		}

		body := tui.Wrap("Sets how many files can upload simultaneously. More workers speed up multi-file batch transfers on fast networks; fewer workers reduce disk and Wi-Fi contention.", inner)
		body = append(body, "")

		autoBadge, manualBadge := "", ""
		if isAuto {
			autoBadge = tui.StGreen.Render("[✓ active]")
		} else {
			manualBadge = tui.StWhite.Render("[✓ active]")
		}

		body = append(body, choice(1, "Evaluate System", "", "Inspect CPU, storage drive, and network to check optimal tuning", u.Cursor == 0)...)
		body = append(body, "")
		body = append(body, choice(2, "Automatic (Recommended)", autoBadge, "Auto-tune upload workers dynamically on every server startup", u.Cursor == 1)...)
		body = append(body, "")
		body = append(body, choice(3, "Manual Input", manualBadge, fmt.Sprintf("Set custom worker count (1 to %d ceiling on this system)", u.Profile.CeilingWorkers), u.Cursor == 2)...)
		body = append(body, "", tui.Trunc(tui.StMuted.Render("↑↓")+" Move    "+tui.StMuted.Render("Enter")+" Select    "+tui.StMuted.Render("Esc")+" Cancel", inner))
		return tui.ClipHeight(tui.Popup("Upload Workers", topBadge, w, body), rows)
	}

	// Step 1: System Evaluation Report
	topBadge := tui.StGreen.Render(fmt.Sprintf("Optimal: %d", u.Profile.OptimalWorkers))
	body := []string{
		tui.StKey.Render("Hardware Evaluation & Bottleneck Analysis:"),
		"",
		tui.Trunc("  • Storage:  "+u.Profile.DriveDescription, inner),
		tui.Trunc("  • Network:  "+u.Profile.NetworkDesc, inner),
	}
	cpuStr := fmt.Sprintf("  • CPU:      %d Hardware Threads", u.Profile.CPUThreads)
	if u.Profile.HasHardwareSHA {
		cpuStr += " (SHA-NI hardware accelerated)"
	}
	body = append(body, tui.Trunc(cpuStr, inner), "")
	body = append(body,
		tui.Trunc(fmt.Sprintf("  Recommended Optimal: %s", tui.StGreen.Render(fmt.Sprintf("%d workers", u.Profile.OptimalWorkers))), inner),
		tui.Trunc(fmt.Sprintf("  Safe System Ceiling: %s", tui.StWhite.Render(fmt.Sprintf("%d workers", u.Profile.CeilingWorkers))), inner),
		tui.StMuted.Render(tui.Trunc("  Tuning reason: "+u.Profile.Reason, inner)),
		"",
	)
	body = append(body, choice(1, fmt.Sprintf("Apply Optimal (%d workers)", u.Profile.OptimalWorkers), "", "Save and apply this evaluated optimal worker count", true)...)
	body = append(body, "")
	body = append(body, tui.Trunc(tui.StMuted.Render("1")+" Apply Optimal    "+tui.StMuted.Render("Esc/b")+" Back", inner))
	return tui.ClipHeight(tui.Popup("System Hardware Evaluation", topBadge, w, body), rows)
}
