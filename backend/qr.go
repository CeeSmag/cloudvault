package main

import (
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// QR codes for the Tailscale login link, drawn with "▀" half blocks: each
// text row holds two module rows (foreground = upper, background = lower).
// Colours are explicit black on white TrueColor so the code scans in dark
// and light terminals alike.

const qrQuietZone = 2 // light modules around the code (the spec minimum is 4; 2 scans fine on screens)

const (
	qrDark  = "\x1b[38;2;0;0;0m"
	qrLight = "\x1b[38;2;255;255;255m"
	qrDarkB = "\x1b[48;2;0;0;0m"
	qrLitB  = "\x1b[48;2;255;255;255m"
)

// qrModules returns the code's modules (true = dark) including the quiet zone.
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

// renderQR draws content as a QR code, one string per terminal row. Every
// row is the same width (the module count); the row count is half the
// module count rounded up.
func renderQR(content string) ([]string, error) {
	mods, err := qrModules(content)
	if err != nil {
		return nil, err
	}
	var lines []string
	for y := 0; y < len(mods); y += 2 {
		var b strings.Builder
		for x := range mods[y] {
			top := mods[y][x]
			bottom := false // an odd last row is padded with light modules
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

// qrFits reports whether a QR code with the given rows fits in a terminal of
// cols x rows, leaving reserve rows for the surrounding text.
func qrFits(lines []string, cols, rows, reserve int) bool {
	if len(lines) == 0 {
		return false
	}
	return TextWidth(lines[0])+2 <= cols && len(lines)+reserve <= rows
}
