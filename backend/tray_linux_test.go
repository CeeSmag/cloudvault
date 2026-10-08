//go:build linux

package main

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

// systrayPixmap is fyne.io/systray v1.12.2's convertToPixels/argbForImage,
// copied as is: the conversion the tray icon has to survive.
func systrayPixmap(t *testing.T, data []byte) (int, int, []byte) {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("systray cannot decode the icon: %v", err)
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	out := make([]byte, w*h*4)
	i := 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			out[i] = byte(a)
			out[i+1] = byte(r)
			out[i+2] = byte(g)
			out[i+3] = byte(b)
			i += 4
		}
	}
	return w, h, out
}

// straightARGB is the pixmap the panel should get: straight (not
// premultiplied) 8-bit ARGB of the original icon.
func straightARGB(t *testing.T, data []byte) (int, int, []byte) {
	t.Helper()
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	out := make([]byte, 0, b.Dx()*b.Dy()*4)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			out = append(out, c.A, c.R, c.G, c.B)
		}
	}
	return b.Dx(), b.Dy(), out
}

// pixmapMismatches counts pixels that differ from want (only alpha is
// compared where want is transparent).
func pixmapMismatches(got, want []byte) int {
	n := 0
	for i := 0; i+3 < len(want); i += 4 {
		if want[i] == 0 {
			if got[i] != 0 {
				n++
			}
			continue
		}
		if !bytes.Equal(got[i:i+4], want[i:i+4]) {
			n++
		}
	}
	return n
}

func TestTrayIconPixmap(t *testing.T) {
	for name, icon := range map[string][]byte{"on": trayIconOn, "off": trayIconOff} {
		w, h, want := straightARGB(t, icon)

		// The library bug: the original icon does not convert cleanly. If this
		// fails, systray was fixed and systrayIcon can be removed.
		_, _, orig := systrayPixmap(t, icon)
		if bad := pixmapMismatches(orig, want); bad == 0 {
			t.Errorf("%s: the original icon converts cleanly; systray seems fixed, remove the systrayIcon workaround", name)
		} else {
			t.Logf("%s: original icon: %d of %d pixels garbled by systray", name, bad, w*h)
		}

		// The workaround: exact straight ARGB for every visible pixel.
		fw, fh, fixed := systrayPixmap(t, systrayIcon(icon))
		if fw != w || fh != h {
			t.Fatalf("%s: size changed %dx%d -> %dx%d", name, w, h, fw, fh)
		}
		if bad := pixmapMismatches(fixed, want); bad != 0 {
			t.Errorf("%s: %d pixels differ after the workaround", name, bad)
		}
	}
}

func TestTrayIconFallsBackOnBadData(t *testing.T) {
	junk := []byte("not a png")
	if got := systrayIcon(junk); !bytes.Equal(got, junk) {
		t.Fatal("undecodable data must be returned unchanged")
	}
}
