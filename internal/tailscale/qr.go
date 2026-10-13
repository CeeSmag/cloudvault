package tailscale

import (
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

const (
	qrQuietZone = 2
	qrDark      = "\x1b[38;2;0;0;0m"
	qrLight     = "\x1b[38;2;255;255;255m"
	qrDarkB     = "\x1b[48;2;0;0;0m"
	qrLitB      = "\x1b[48;2;255;255;255m"
	ansiReset   = "\x1b[0m"
)

func qrModules(content string) ([][]bool, error) {
	q, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		return nil, err
	}
	q.DisableBorder = true
	code := q.Bitmap()
	n := len(code) + 2*qrQuietZone
	out := make([][]bool, n)
	for y := range out {
		out[y] = make([]bool, n)
		if y >= qrQuietZone && y < n-qrQuietZone {
			copy(out[y][qrQuietZone:], code[y-qrQuietZone])
		}
	}
	return out, nil
}

// RenderQR draws content as an ANSI half-block QR code, one string per terminal row.
func RenderQR(content string) ([]string, error) {
	mods, err := qrModules(content)
	if err != nil {
		return nil, err
	}
	var lines []string
	for y := 0; y < len(mods); y += 2 {
		var b strings.Builder
		for x := range mods[y] {
			top := mods[y][x]
			bottom := false
			if y+1 < len(mods) {
				bottom = mods[y+1][x]
			}
			fg, bg := qrLight, qrLitB
			if top {
				fg = qrDark
			}
			if bottom {
				bg = qrDarkB
			}
			b.WriteString(fg + bg + "▀")
		}
		b.WriteString(ansiReset)
		lines = append(lines, b.String())
	}
	return lines, nil
}
