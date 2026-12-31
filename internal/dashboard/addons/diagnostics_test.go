package addons

import (
	"strings"
	"testing"
	"time"

	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
	"cloudvault/internal/diag"
)

// openDiagnostics opens a row of the window Health and Logs with these things in it.
func openDiagnostics(t *testing.T, row string, change func(*diag.Snapshot)) (screen func(keys ...string) string) {
	t.Helper()
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { change(&s.Diag) })
	d := start(t, b)
	d.Resize(100, 30)
	d.Press("d")
	return func(keys ...string) string {
		d.Press(row, "enter")
		row = ""
		d.Press(keys...)
		return d.Screen()
	}
}

func requireAll(t *testing.T, screen string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(screen, w) {
			t.Errorf("no %q in:\n%s", w, screen)
		}
	}
}

func TestRecentErrors(t *testing.T) {
	now := time.Date(2026, 1, 2, 11, 58, 3, 0, time.UTC)
	open := func() func(...string) string {
		return openDiagnostics(t, "3", func(d *diag.Snapshot) {
			d.Errors, d.Warns = 1, 1
			d.Recent = []diag.LogEntry{
				{ID: 2, Timestamp: now, Level: diag.LevelError, Category: "MEDIA", Message: "The video could not be converted", Details: "ffmpeg: exit status 1", ClientIP: "192.0.2.7", StatusCode: 500},
				{ID: 1, Timestamp: now.Add(-time.Minute), Level: diag.LevelWarn, Category: "AUTH", Message: "Wrong password"},
			}
		})
	}
	screen := open()()
	requireAll(t, screen, "11:58:03", "✗ error", "The video could not be converted", "! warning", "Wrong password")
	if strings.Contains(screen, "192.0.2.7") {
		t.Errorf("where it was takes room from what it was:\n%s", screen)
	}
	requireAll(t, open()("enter"), "ffmpeg: exit status 1", "MEDIA 192.0.2.7, status 500")
	if screen = open()("down", "enter"); !strings.Contains(screen, "AUTH") || strings.Contains(screen, "status 0") {
		t.Errorf("an entry without a request:\n%s", screen)
	}
}

// Before the first probe has ended nobody knows whether something went wrong.
func TestNoErrorsAreClaimedBeforeTheProbe(t *testing.T) {
	b := fakebackend.New()
	b.Update(func(s *dashboard.Snapshot) { s.Diag = diag.Snapshot{} })
	d := start(t, b)
	d.Press("d")
	d.RequireContains("Testing...")
	d.RequireAbsent("Nothing", "Healthy", "0 errors")
	d.Press("3", "enter")
	d.RequireContains("No errors or warnings are known.")
}

func TestHealthCheckAndStreams(t *testing.T) {
	requireAll(t, openDiagnostics(t, "1", func(d *diag.Snapshot) {
		d.Report.Checks = []diag.DoctorCheckItem{{Name: "Storage", Status: "PASS", Details: "writable"}, {Name: "Trash", Status: "WARN"}, {Name: "Video", Status: "FAIL", Error: "no ffmpeg"}}
	})(), "Storage", "✓ Good", "writable", "! Small problem", "✗ Does not work", "no ffmpeg")

	requireAll(t, openDiagnostics(t, "4", func(d *diag.Snapshot) {
		d.Report.ActiveStreams = []diag.ActiveStreamInfo{{ID: "a", Path: "/films/holiday.mkv", ClientIP: "192.0.2.7", Quality: "720p", Duration: "3m"}}
	})("enter"), "holiday.mkv", "192.0.2.7", "720p", "/films/holiday.mkv")
}

// A journal that cannot be read is said, and not an empty window.
func TestLiveLogsWithoutAJournal(t *testing.T) {
	requireAll(t, openDiagnostics(t, "2", func(d *diag.Snapshot) { d.Journal = nil })(), "may not read the log")
}
