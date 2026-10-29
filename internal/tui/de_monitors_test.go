package tui

import (
	"strings"
	"testing"
	"time"
)

func TestWaveScaler_HeadroomAndUpscale(t *testing.T) {
	scaler := btNewWaveScaler(btWaveScalerOpts{
		MinScale: 1000.0,
		Headroom: 1.25,
	})

	if got := scaler.Scale(); got != 1000.0 {
		t.Fatalf("expected initial scale 1000, got %v", got)
	}

	// Peak of 1,800 B/s. With 1.25x headroom: 1800 * 1.25 = 2250 -> RoundScale = 2300
	scale := scaler.Update(1800, time.Time{})
	if scale != 2300.0 {
		t.Errorf("expected upscale to 2300 B/s with headroom, got %v", scale)
	}

	// Peak of 40,000 B/s. With 1.25x headroom: 40000 * 1.25 = 50000 -> RoundScale = 50000
	scale = scaler.Update(40000, time.Time{})
	if scale != 50000.0 {
		t.Errorf("expected upscale to 50000 B/s, got %v", scale)
	}
}

func TestWaveScaler_DeadbandHysteresis(t *testing.T) {
	scaler := btNewWaveScaler(btWaveScalerOpts{
		MinScale:  1000.0,
		Headroom:  1.30,
		DownRatio: 0.10, // 10% btop threshold
		DownLimit: 5,
	})

	now := time.Now()
	// Set initial scale to 91,000 B/s (70,000 * 1.30 headroom = 91,000 -> RoundScale = 91,000)
	scaler.Update(70000, now)

	// Traffic fluctuates within deadband (between 10% = 9,100 and 100% = 91,000)
	// E.g. drops to 25,000 B/s -> scale should remain firmly at 91,000
	for i := 0; i < 10; i++ {
		now = now.Add(time.Second)
		scale := scaler.Update(25000, now)
		if scale != 91000.0 {
			t.Fatalf("iteration %d: scale should remain stable at 91000 inside deadband, got %v", i, scale)
		}
	}
}

func TestWaveScaler_DebouncedDownscale(t *testing.T) {
	scaler := btNewWaveScaler(btWaveScalerOpts{
		MinScale:  1000.0,
		Headroom:  1.30,
		DownRatio: 0.10, // 10% btop threshold
		DownLimit: 5,
	})

	now := time.Now()
	// Set initial scale to 91,000 B/s (70,000 * 1.30 headroom = 91,000 -> RoundScale = 91,000)
	scaler.Update(70000, now)

	// Throughput collapses to 1,000 B/s (< 9,100 threshold)
	// For ticks 1 to 4, scale should still be held at 91,000
	for i := 1; i <= 4; i++ {
		now = now.Add(time.Second)
		scale := scaler.Update(1000, now)
		if scale != 91000.0 {
			t.Fatalf("tick %d: scale should hold at 91000 during debounce, got %v", i, scale)
		}
	}

	// Tick 5: downscale triggers!
	// btop downscale: avg5 * 3.0 = 1000 * 3.0 = 3000 -> RoundScale = 3000
	now = now.Add(time.Second)
	scale := scaler.Update(1000, now)
	if scale != 3000.0 {
		t.Fatalf("tick 5: scale should downscale to 3000, got %v", scale)
	}
}

func TestWaveScaler_MaxScaleCeiling(t *testing.T) {
	scaler := btNewWaveScaler(btWaveScalerOpts{
		MinScale: 1000.0,
		MaxScale: 20000.0, // 20 KB/s ceiling clamp
		Headroom: 1.25,
	})

	// Burst of 100,000 B/s -> should be clamped to 20,000
	scale := scaler.Update(100000, time.Time{})
	if scale != 20000.0 {
		t.Fatalf("expected scale clamped to MaxScale 20000, got %v", scale)
	}
}

func TestWaveScaler_Reset(t *testing.T) {
	scaler := btNewWaveScaler(btWaveScalerOpts{MinScale: 1000.0})
	scaler.Update(50000, time.Time{})
	if scaler.Scale() <= 1000.0 {
		t.Fatal("expected scale > 1000")
	}

	scaler.Reset()
	if got := scaler.Scale(); got != 1000.0 {
		t.Fatalf("expected reset to 1000, got %v", got)
	}
}

func TestWaveScaler_SixteenMegaByteUpscale(t *testing.T) {
	scaler := btNewWaveScaler(btWaveScalerOpts{
		MinScale: NetMinScaleFloor,
		Headroom: 1.30,
	})

	// 16 MB/s upload: 16 * 10^6 B/s
	burst := 16.0 * 1000 * 1000
	scale := scaler.Update(burst, time.Time{})

	// 16 MB * 1.30 = 20.8 MB -> RoundScale = 21 MB (not 50 MB)
	want := 21.0 * 1000 * 1000
	if scale != want {
		t.Fatalf("16MB upload scale = %v (%s), want %v (21M/s)", scale, btRateShort(scale), want)
	}
	if tag := btRateShort(scale); tag != "21M/s" {
		t.Fatalf("rate tag = %s, want 21M/s", tag)
	}
}

func TestWaveScaler_SyncMode(t *testing.T) {
	scaler := btNewWaveScaler(btWaveScalerOpts{
		MinScale: NetMinScaleFloor,
		Headroom: 1.30,
	})

	// Dominant stream is upload (16 MB/s), while download is idle (10 KB/s)
	rx := 10.0 * 1000        // 10 KB/s
	tx := 16.0 * 1000 * 1000 // 16 MB/s
	scale := scaler.UpdateSync(rx, tx, time.Time{})

	// Dominant 16 MB drives scale to 21 MB
	want := 21.0 * 1000 * 1000
	if scale != want {
		t.Fatalf("UpdateSync scale = %v, want %v", scale, want)
	}
}

func TestBrailleDownCell(t *testing.T) {
	cases := []struct {
		l, r int
		want rune
	}{
		{0, 0, ' '},
		{1, 0, '\u2801'}, // dot 1
		{2, 0, '\u2803'}, // dots 1, 2
		{3, 0, '\u2807'}, // dots 1, 2, 3
		{4, 0, '\u2847'}, // dots 1, 2, 3, 7
		{0, 1, '\u2808'}, // dot 4
		{0, 2, '\u2818'}, // dots 4, 5
		{0, 3, '\u2838'}, // dots 4, 5, 6
		{0, 4, '\u28b8'}, // dots 4, 5, 6, 8
		{4, 4, '\u28ff'}, // full cell (all 8 dots)
	}
	for _, tc := range cases {
		got := btBrailleDownCell(tc.l, tc.r)
		if got != tc.want {
			t.Errorf("btBrailleDownCell(%d, %d) = %q, want %q", tc.l, tc.r, got, tc.want)
		}
	}
}

func TestSampleHistory(t *testing.T) {
	// Pad left with 0
	hist := []float64{10, 20}
	got := btSampleHistory(hist, 5)
	if len(got) != 5 || got[0] != 0 || got[1] != 0 || got[2] != 0 || got[3] != 10 || got[4] != 20 {
		t.Fatalf("expected left-zero padded [0 0 0 10 20], got %v", got)
	}

	// Trim oldest
	hist2 := []float64{1, 2, 3, 4, 5, 6}
	got2 := btSampleHistory(hist2, 3)
	if len(got2) != 3 || got2[0] != 4 || got2[1] != 5 || got2[2] != 6 {
		t.Fatalf("expected rightmost [4 5 6], got %v", got2)
	}
}

func TestTotalWaveDots(t *testing.T) {
	// Zero/negative gives 0
	if got := btTotalWaveDots(0, 1000, 8); got != 0 {
		t.Errorf("expected 0 dots for 0 value, got %d", got)
	}
	// Tiny positive gives at least 1 dot (trickle floor)
	if got := btTotalWaveDots(0.01, 1000, 8); got != 1 {
		t.Errorf("expected 1 dot minimum for tiny value, got %d", got)
	}
	// Full scale gives max dots
	if got := btTotalWaveDots(1000, 1000, 8); got != 8 {
		t.Errorf("expected 8 dots for full scale, got %d", got)
	}
	// Overscale clamps to max dots
	if got := btTotalWaveDots(2000, 1000, 8); got != 8 {
		t.Errorf("expected clamp to 8 dots for overscale, got %d", got)
	}
}

func TestTTYMode_GlyphsAndFallbacks(t *testing.T) {
	btSetTTYMode(true)
	defer btResetTTYMode()

	if !btIsTTY() {
		t.Fatal("expected btIsTTY() to be true after btSetTTYMode(true)")
	}

	// Verify (0, 3) down cell is CP437 '▒' and NEVER '⠸' (\u2838)
	down03 := btBrailleDownCell(0, 3)
	if down03 == '⠸' {
		t.Fatalf("btBrailleDownCell(0, 3) emitted braille rune '⠸' in TTY mode")
	}
	if down03 != '▒' {
		t.Fatalf("expected '▒' in TTY mode, got %q (%U)", down03, down03)
	}

	// Verify all combinations (0..4, 0..4) in TTY mode yield only CP437 shading glyphs
	validShades := map[rune]bool{' ': true, '░': true, '▒': true, '█': true}
	for l := 0; l <= 4; l++ {
		for r := 0; r <= 4; r++ {
			up := btBrailleCell(l, r)
			if !validShades[up] {
				t.Fatalf("btBrailleCell(%d, %d) in TTY mode returned non-CP437 rune: %q (%U)", l, r, up, up)
			}
			down := btBrailleDownCell(l, r)
			if !validShades[down] {
				t.Fatalf("btBrailleDownCell(%d, %d) in TTY mode returned non-CP437 rune: %q (%U)", l, r, down, down)
			}
			// Confirm no braille glyphs (0x2800..0x28FF) are emitted in TTY mode
			if (up >= 0x2800 && up <= 0x28FF) || (down >= 0x2800 && down <= 0x28FF) {
				t.Fatalf("braille unicode rune emitted in TTY mode: up=%U down=%U", up, down)
			}
		}
	}
}

func TestTTYMode_SpinnerAndSelection(t *testing.T) {
	btSetTTYMode(true)
	defer btResetTTYMode()

	// Spinner in TTY mode uses ASCII frames {"|", "/", "-", "\\"}
	// Frame 3 must be "\\" and never "⠸"
	f3 := btSpinner(3)
	if f3 == "⠸" {
		t.Fatal("spinner frame 3 returned '⠸' in TTY mode")
	}
	if f3 != "\\" {
		t.Fatalf("expected ASCII '\\' for frame 3, got %q", f3)
	}

	// Choice rows in TTY mode use ">" instead of "❯"
	rows := btChoiceRows(1, "Option 1", "OK", "", 40, true)
	if len(rows) == 0 {
		t.Fatal("expected non-empty choice rows")
	}
	clean := rows[0]
	if strings.Contains(clean, "❯") {
		t.Fatalf("choice row contained unicode pointer '❯' in TTY mode: %q", clean)
	}
	if !strings.Contains(clean, ">") {
		t.Fatalf("choice row did not contain ASCII pointer '>' in TTY mode: %q", clean)
	}
}

func TestTTYMode_ThemeLookup(t *testing.T) {
	btSetTTYMode(true)
	defer btResetTTYMode()

	p := btLookupPalette("")
	if p.ID != "tty" {
		t.Fatalf("expected lookup of empty palette in TTY mode to return 'tty', got %q", p.ID)
	}
}
