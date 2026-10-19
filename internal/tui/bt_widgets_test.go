package tui

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// btLines checks that every line of a block is exactly w cells wide and that
// there are exactly h of them.
func btLines(t *testing.T, block []string, w, h int, what string) {
	t.Helper()
	if len(block) != h {
		t.Fatalf("%s: got %d rows, want %d", what, len(block), h)
	}
	for i, line := range block {
		if got := btWidth(line); got != w {
			t.Fatalf("%s: row %d is %d cells, want %d: %q", what, i, got, w, ansi.Strip(line))
		}
		if strings.ContainsAny(line, "\n\r") {
			t.Fatalf("%s: row %d contains a newline", what, i)
		}
	}
}

func TestBTTextWidth(t *testing.T) {
	cases := map[string]int{
		"":        0,
		"abc":     3,
		"─│╭╮":    4,
		"✓●■":     3,
		"⣿⣀":      2,
		"漢字":      4,
		"📦":       2,
		"名前-test": 9,
	}
	for in, want := range cases {
		if got := btWidth(in); got != want {
			t.Errorf("btWidth(%q) = %d, want %d", in, got, want)
		}
	}
	// Styling must not add width.
	if got := btWidth(stGreen.Render("● ONLINE")); got != 8 {
		t.Errorf("styled width = %d, want 8", got)
	}
}

func TestBTFitTruncatesAndPads(t *testing.T) {
	for _, w := range []int{0, 1, 2, 5, 12, 40} {
		for _, in := range []string{"", "short", "a much longer line than fits", "漢字の名前 with emoji 📦📦", stCyan.Render("styled text here")} {
			got := btFit(in, w)
			if btWidth(got) != w {
				t.Fatalf("btFit(%q, %d) is %d cells: %q", ansi.Strip(in), w, btWidth(got), ansi.Strip(got))
			}
		}
	}
	if got := ansi.Strip(btFit("abcdefgh", 4)); got != "abc…" {
		t.Errorf("truncation = %q, want %q", got, "abc…")
	}
	if got := ansi.Strip(btCenter("ab", 6)); got != "  ab  " {
		t.Errorf("btCenter = %q", got)
	}
}

func TestBTPanelExactSize(t *testing.T) {
	body := []string{"first row", btDivider("NETWORK"), "second row that is quite long indeed"}
	for w := 0; w <= 60; w++ {
		for h := 0; h <= 5; h++ {
			block := btPanel("CloudVault System", stGreen.Render("● ONLINE"), "cloudvault.service", w, h, body)
			if w == 0 || h == 0 {
				if block != nil {
					t.Fatalf("w=%d h=%d: want no block", w, h)
				}
				continue
			}
			btLines(t, block, w, h, "panel")
		}
	}
}

func TestBTPanelTabDegrades(t *testing.T) {
	badge := stGreen.Render("● ONLINE")
	wide := ansi.Strip(btPanelTop("CloudVault System", badge, 120))
	if !strings.HasPrefix(wide, "╭─┐ CloudVault System ┌───┐ ● ONLINE ┌") || !strings.HasSuffix(wide, "╮") {
		t.Fatalf("wide top = %q", wide)
	}
	// Too narrow for both: the badge is the one that carries meaning.
	mid := ansi.Strip(btPanelTop("CloudVault System", badge, 24))
	if !strings.Contains(mid, "● ONLINE") {
		t.Fatalf("narrow top dropped the badge: %q", mid)
	}
	// Narrower still: a plain rule.
	tiny := ansi.Strip(btPanelTop("CloudVault System", badge, 12))
	if strings.Contains(tiny, "ONLINE") || !strings.HasPrefix(tiny, "╭") {
		t.Fatalf("tiny top = %q", tiny)
	}
	bottom := ansi.Strip(btPanelBottom("cloudvault.service", 60))
	if !strings.HasPrefix(bottom, "╰─┘ cloudvault.service └──") || !strings.HasSuffix(bottom, "╯") {
		t.Fatalf("bottom = %q", bottom)
	}
	rule := ansi.Strip(btPanelRule("NETWORK", 40))
	if !strings.HasPrefix(rule, "├── NETWORK ") || !strings.HasSuffix(rule, "┤") {
		t.Fatalf("rule = %q", rule)
	}
}

func TestBTMeterExactWidth(t *testing.T) {
	for _, pct := range []float64{-5, 0, 0.4, 12.5, 50, 99.9, 100, 120, math.NaN()} {
		for _, w := range []int{1, 4, 25, 60} {
			got := btMeter(pct, w)
			if btWidth(got) != w+2 {
				t.Fatalf("btMeter(%v,%d) is %d cells", pct, w, btWidth(got))
			}
			plain := ansi.Strip(got)
			if !strings.HasPrefix(plain, "[") || !strings.HasSuffix(plain, "]") {
				t.Fatalf("btMeter(%v,%d) = %q", pct, w, plain)
			}
			if !strings.Contains(plain, "■") {
				t.Fatalf("btMeter(%v,%d) has no cells: %q", pct, w, plain)
			}
		}
	}
}

func TestBTBrailleCell(t *testing.T) {
	cases := []struct {
		l, r int
		want rune
	}{
		{0, 0, ' '},
		{1, 0, '⡀'},
		{0, 1, '⢀'},
		{2, 0, '⡄'},
		{4, 4, '⣿'},
		{4, 0, '⡇'},
		{0, 4, '⢸'},
		{2, 2, '⣤'},
		{9, -3, '⡇'}, // out of range clamps
	}
	for _, c := range cases {
		if got := btBrailleCell(c.l, c.r); got != c.want {
			t.Errorf("btBrailleCell(%d,%d) = %q, want %q", c.l, c.r, got, c.want)
		}
	}
}

func TestBTBrailleGraphShape(t *testing.T) {
	vals := make([]float64, 240)
	for i := range vals {
		vals[i] = 500 * (1 + math.Sin(float64(i)/8))
	}
	for _, h := range []int{1, 2, 5, 10} {
		for _, w := range []int{1, 14, 60} {
			rows := btBraille(vals, 1000, w, h)
			btLines(t, rows, w, h, "braille")
		}
	}
	// An idle link draws a blank; a trickle still lights a dot.
	if rows := btBraille([]float64{0, 0}, 1000, 1, 1); ansi.Strip(rows[0]) != " " {
		t.Errorf("idle cell = %q, want a blank", ansi.Strip(rows[0]))
	}
	if rows := btBraille([]float64{1, 1}, 1e9, 1, 1); strings.TrimSpace(ansi.Strip(rows[0])) == "" {
		t.Error("a trickle drew nothing")
	}
}

func TestBTResampleKeepsBursts(t *testing.T) {
	end := time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)
	samples := []tsSample{}
	for i := 0; i < 120; i++ {
		v := 100.0
		if i == 60 {
			v = 9000 // one-second burst
		}
		samples = append(samples, tsSample{T: end.Add(-time.Duration(120-i) * time.Second), V: v})
	}
	out := btResample(samples, end, btGraphWindow, 20)
	if len(out) != 20 {
		t.Fatalf("got %d buckets", len(out))
	}
	peak := 0.0
	for _, v := range out {
		if v > peak {
			peak = v
		}
	}
	if peak != 9000 {
		t.Errorf("burst lost: peak = %v", peak)
	}
	// No history at all draws as NaN, not as zero traffic.
	empty := btResample(nil, end, btGraphWindow, 5)
	for i, v := range empty {
		if !math.IsNaN(v) {
			t.Errorf("bucket %d = %v, want NaN", i, v)
		}
	}
}

func TestBTNiceCeilAndScale(t *testing.T) {
	cases := map[float64]float64{0.5: 0.5, 1: 1, 1.1: 2, 2: 2, 2.1: 5, 5: 5, 5.1: 10, 900: 1000, 1200: 2000, 0: 0}
	for in, want := range cases {
		if got := btNiceCeil(in); got != want {
			t.Errorf("btNiceCeil(%v) = %v, want %v", in, got, want)
		}
	}
	if got := btGraphScale([]float64{10, 20, math.NaN()}); got != btMinGraphScale {
		t.Errorf("idle scale = %v, want the floor %v", got, btMinGraphScale)
	}
	if got := btGraphScale([]float64{3.2e6}); got != 5e6 {
		t.Errorf("busy scale = %v, want 5e6", got)
	}
}

func TestBTRateFormatting(t *testing.T) {
	cases := map[float64]string{0: "0 B/s", 999: "999 B/s", 1000: "1.0 KB/s", 340000: "340.0 KB/s", 1.2e6: "1.2 MB/s"}
	for in, want := range cases {
		if got := btRate(in); got != want {
			t.Errorf("btRate(%v) = %q, want %q", in, got, want)
		}
	}
	if got := btRateShort(5e6); got != "5M/s" {
		t.Errorf("btRateShort(5e6) = %q", got)
	}
}

func TestBTGraphRows(t *testing.T) {
	cases := []struct{ w, spare, want int }{
		{120, 10, 10}, {120, 4, 4}, {60, 10, 5}, {20, 10, 2}, {120, 1, 0}, {120, 0, 0},
	}
	for _, c := range cases {
		if got := btGraphRows(c.w, c.spare); got != c.want {
			t.Errorf("btGraphRows(%d,%d) = %d, want %d", c.w, c.spare, got, c.want)
		}
	}
}

func TestBTChooseLayout(t *testing.T) {
	cases := []struct {
		cols, h int
		want    btLayout
	}{
		{120, 40, btLayoutWide},
		{120, 21, btLayoutWide},
		{120, 20, btLayoutCompact},
		{90, 25, btLayoutWide},
		{90, 35, btLayoutStacked},
		{90, 34, btLayoutWide},
		{90, 20, btLayoutCompact},
		{70, 45, btLayoutStacked},
		{70, 44, btLayoutStacked},
		{70, 43, btLayoutCompact},
		{40, 12, btLayoutCompact},
	}
	for _, c := range cases {
		if got := btChooseLayout(c.cols, c.h); got != c.want {
			t.Errorf("btChooseLayout(%d,%d) = %d, want %d", c.cols, c.h, got, c.want)
		}
	}
}

func TestBTFitSegmentsDropsLeastImportant(t *testing.T) {
	segs := []btSegment{
		{text: "CloudVault v1.2.0", prio: 100},
		{text: "15:04:05", prio: 80},
		{text: "test-host-名前", prio: 60},
		{text: "Load: 1.23", prio: 40},
		{text: "Example Linux 1.0 (8 Cores)", prio: 20},
	}
	full := btFitSegments(segs, 200)
	for _, s := range segs {
		if !strings.Contains(ansi.Strip(full), s.text) {
			t.Fatalf("wide strip dropped %q", s.text)
		}
	}
	for _, budget := range []int{80, 40, 20, 10, 1} {
		strip := btFitSegments(segs, budget)
		if budget >= 17 && !strings.Contains(ansi.Strip(strip), "CloudVault v1.2.0") {
			t.Fatalf("budget %d dropped the name: %q", budget, ansi.Strip(strip))
		}
		if budget >= 40 && btWidth(strip) > budget {
			t.Fatalf("budget %d: strip is %d cells", budget, btWidth(strip))
		}
	}
	narrow := ansi.Strip(btFitSegments(segs, 30))
	if strings.Contains(narrow, "Example Linux") {
		t.Fatalf("narrow strip kept the OS: %q", narrow)
	}
}

func TestBTFitHintsKeepsQuit(t *testing.T) {
	hints := []btHint{
		{key: "o", label: "Web", style: stCyan, prio: 30},
		{key: "r", label: "Restart", style: stOrange, prio: 20},
		{key: "d", label: "Diagnostics", style: stKey, prio: 40},
		{key: "Ctrl+Q", label: "Stop & Exit", style: stRed, prio: 25},
		{key: "q", label: "Quit", style: stRed, prio: 1000},
	}
	for budget := 1; budget <= 120; budget++ {
		strip := btFitHints(hints, budget)
		if budget >= 9 && !strings.Contains(ansi.Strip(strip), "[q] Quit") {
			t.Fatalf("budget %d lost the quit hint: %q", budget, ansi.Strip(strip))
		}
		if budget >= 9 && btWidth(strip) > budget {
			t.Fatalf("budget %d: strip is %d cells: %q", budget, btWidth(strip), ansi.Strip(strip))
		}
	}
}

func TestBTFrameAndOverlay(t *testing.T) {
	base := btFrame([]string{"one", "two", "three"}, 40, 10)
	btLines(t, base, 40, 10, "frame")
	box := btPanel("Set Master Password", "", "", 30, 6, []string{"body", "more"})
	over := btOverlay(base, box, 40, 10)
	btLines(t, over, 40, 10, "overlay")
	if !strings.Contains(ansi.Strip(strings.Join(over, "\n")), "Set Master Password") {
		t.Error("overlay did not land on the frame")
	}
	// A box taller than the screen keeps its top and its last two rows.
	tall := make([]string, 0, 30)
	for i := 0; i < 28; i++ {
		tall = append(tall, btFit("row", 20))
	}
	tall = append(tall, btFit("KEYS", 20), btFit("bottom", 20))
	clipped := btClipHeight(tall, 10)
	if len(clipped) != 10 || ansi.Strip(clipped[9]) != btFit("bottom", 20) || ansi.Strip(clipped[8]) != btFit("KEYS", 20) {
		t.Errorf("clip kept %d rows, last two %q/%q", len(clipped), ansi.Strip(clipped[8]), ansi.Strip(clipped[9]))
	}
}

func TestBTTooSmallNoticeExactSize(t *testing.T) {
	for _, size := range [][2]int{{39, 9}, {20, 5}, {1, 1}, {39, 2}} {
		notice := btTooSmallNotice(size[0], size[1])
		btLines(t, notice, size[0], size[1], "notice")
	}
	full := ansi.Strip(strings.Join(btTooSmallNotice(39, 9), "\n"))
	for _, want := range []string{"Terminal too small", "39x9, need 40x10", "q quits"} {
		if !strings.Contains(full, want) {
			t.Errorf("notice missing %q: %q", want, full)
		}
	}
}

func TestBTSpinnerCycles(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 10; i++ {
		f := btSpinner(i)
		if btWidth(f) != 1 {
			t.Fatalf("frame %d is %d cells", i, btWidth(f))
		}
		seen[f] = true
	}
	if len(seen) != 10 {
		t.Errorf("got %d distinct frames, want 10", len(seen))
	}
	if btSpinner(-3) == "" {
		t.Error("negative tick produced no frame")
	}
}

func TestBTStackJoinAndBlank(t *testing.T) {
	left := btPanel("Left", stWhite.Render("PID 4242"), "sub", 20, 4, []string{"a", "b"})
	right := btPanel("Right", stMint.Render("● up"), "", 24, 3, []string{"c"})
	joined := btHJoin(2, left, right)
	btLines(t, joined, 46, 4, "hjoin")
	stacked := btVStack(left, btBlank(20, 2), right)
	if len(stacked) != 9 {
		t.Fatalf("stacked %d rows, want 9", len(stacked))
	}
	if got := btWidth(btBlank(13, 1)[0]); got != 13 {
		t.Errorf("blank row is %d cells", got)
	}
}

func TestBTWrapRespectsWidth(t *testing.T) {
	text := "Deleted files stay in the trash this many days, then they are removed for good."
	for _, w := range []int{12, 30, 62} {
		for i, line := range btWrap(text, w) {
			if btWidth(line) > w {
				t.Fatalf("w=%d line %d is %d cells: %q", w, i, btWidth(line), line)
			}
		}
	}
	if got := btWrap("", 0); got != nil {
		t.Errorf("zero width wrapped to %v", got)
	}
	// A cursor row keeps its marker when it is padded out.
	row := btFit(stCursor.Render("❯")+" item", 20)
	if btWidth(row) != 20 || !strings.Contains(ansi.Strip(row), "❯ item") {
		t.Errorf("cursor row = %q", ansi.Strip(row))
	}
}

// A log line is worth reading whole, so a long one wraps onto as many rows as
// it needs instead of being cut off.
func TestBTLogRowsWrapInsteadOfTruncating(t *testing.T) {
	long := "15:04:05 ERROR [FS] upload of /home/user/VaultStorage/movies/a-very-long-file-name-that-keeps-going.mkv failed: write: no space left on device"
	rows := btLogRows(long, 48)
	if len(rows) < 3 {
		t.Fatalf("a %d-cell line became %d rows at width 48", btWidth(long), len(rows))
	}
	for i, row := range rows {
		if w := btWidth(row); w > 48 {
			t.Errorf("row %d is %d cells wide, want at most 48: %q", i, w, row)
		}
		if i > 0 && !strings.HasPrefix(row, strings.Repeat(" ", btLogIndent)) {
			t.Errorf("row %d is not set in under the first: %q", i, row)
		}
	}
	// Nothing is lost: a line may break after a space or a dash, so compare
	// without the spacing.
	strip := func(s string) string { return strings.ReplaceAll(s, " ", "") }
	if got := strip(strings.Join(rows, "")); got != strip(long) {
		t.Errorf("wrapping lost text:\n got %q\nwant %q", got, strip(long))
	}
	if strings.Contains(strings.Join(rows, ""), "…") {
		t.Error("a wrapped line still shows the truncation mark")
	}

	// One row that fits is left exactly as it was.
	if rows := btLogRows("short line", 40); len(rows) != 1 || rows[0] != "short line" {
		t.Errorf("a short line became %q", rows)
	}
	// A window too narrow to set anything in still wraps rather than cutting.
	if rows := btLogRows("abcdef ghijkl mnopqr", 6); len(rows) < 3 {
		t.Errorf("a narrow window produced %q", rows)
	}
}

func TestBTBrailleRightAligned(t *testing.T) {
	// A 5-cell sparkline has 10 sample slots (2 per cell).
	// When given only 2 samples, the first 4 cells should be blank,
	// and the 5th cell should contain the samples.
	w := 5
	vals := []float64{1000, 1000}
	rows := btBraille(vals, 1000, w, 1)
	if len(rows) != 1 {
		t.Fatalf("got %d rows, want 1", len(rows))
	}
	plain := ansi.Strip(rows[0])
	runes := []rune(plain)
	if len(runes) != w {
		t.Fatalf("row has %d runes, want %d: %q", len(runes), w, plain)
	}
	for i := 0; i < w-1; i++ {
		if runes[i] != ' ' {
			t.Errorf("cell %d = %q, want space ' ' (left padding)", i, string(runes[i]))
		}
	}
	if runes[w-1] == ' ' {
		t.Errorf("rightmost cell is empty; expected populated braille rune")
	}
}

func TestBTBrailleTakesNewestSamples(t *testing.T) {
	// If 20 samples are passed to a 5-cell (10-slot) sparkline,
	// it should take the 10 newest samples, not the oldest.
	vals := make([]float64, 20)
	// First 10 samples: idle (0)
	// Last 10 samples: busy (1000)
	for i := 10; i < 20; i++ {
		vals[i] = 1000
	}
	rows := btBraille(vals, 1000, 5, 1)
	plain := ansi.Strip(rows[0])
	// If it took the oldest 10, the output would be all spaces.
	// Since it takes the newest 10, all cells should be non-space.
	for i, r := range []rune(plain) {
		if r == ' ' {
			t.Errorf("cell %d is blank; newest samples were not prioritized", i)
		}
	}
}
