package addons

import (
	"testing"
)

func TestSetupStepsAndProgress(t *testing.T) {
	steps := []Step{
		{Label: "Set Master Password", Detail: "Set", State: StepDone},
		{Label: "Choose Storage Folder", Detail: "~/VaultStorage", State: StepDone},
		{Label: "Start the Server", Detail: "Stopped", State: StepTodo},
		{Label: "Start Automatically at Boot", Detail: "On", State: StepDone},
		{Label: "Local Network Access", Detail: "This machine only", State: StepOptional},
		{Label: "Remote Access (Tailscale)", Detail: "Off", State: StepOptional},
	}
	ok, total := SetupProgress(steps)
	if total != 6 || ok != 5 {
		t.Fatalf("SetupProgress = %d/%d, want 5/6", ok, total)
	}
	for i, s := range steps {
		if b := s.Badge(); b == "" {
			t.Errorf("step %d returned empty badge", i+1)
		}
	}
}

func TestNoticeModal(t *testing.T) {
	notice := &NoticeModal{
		Title: "Storage File Inspection",
		Badge: "[Ready]",
		Lines: []string{
			"File 1: report.pdf",
			"File 2: presentation.mp4",
			"File 3: backup.tar.gz",
		},
	}

	if notice.Kind() != 20 { // ModalNotice = 20
		t.Errorf("notice.Kind() = %v, want 20", notice.Kind())
	}
}
