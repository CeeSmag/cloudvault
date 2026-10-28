package tui

import "strings"

// Terminal ANSI escape sequences used by plain-terminal CLI output
// (uninstall, self-heal, service installation, and journalctl line colouring).
const (
	ansiReset       = "\033[0m"
	ansiBold        = "\033[1m"
	ansiDim         = "\033[2m"
	colBorder       = "\033[38;2;0;180;216m"
	colCyan         = "\033[38;2;56;189;248m"
	colBrightCyan   = "\033[1;38;2;56;189;248m"
	colNeonGreen    = "\033[1;38;2;34;197;94m"
	colYellow       = "\033[38;2;251;191;36m"
	colRed          = "\033[1;38;2;239;68;68m"
	colMuted        = "\033[38;2;148;163;184m"
	colWhite        = "\033[1;38;2;248;250;252m"
	ansiBrightGreen = colNeonGreen
	ansiBrightCyan  = colBrightCyan
)

// colorizeLogLine applies TrueColor highlights to journalctl log lines based on level and status codes.
func colorizeLogLine(line string) string {
	if strings.Contains(line, "[ERROR]") {
		line = strings.Replace(line, "[ERROR]", colRed+"[ERROR]"+ansiReset, 1)
	} else if strings.Contains(line, "[WARN]") {
		line = strings.Replace(line, "[WARN]", colYellow+"[WARN]"+ansiReset, 1)
	} else if strings.Contains(line, "[INFO]") {
		line = strings.Replace(line, "[INFO]", colBrightCyan+"[INFO]"+ansiReset, 1)
	} else if strings.Contains(line, "[DEBUG]") {
		line = strings.Replace(line, "[DEBUG]", colMuted+"[DEBUG]"+ansiReset, 1)
	}

	if strings.Contains(line, "-> 200") {
		line = strings.Replace(line, "-> 200", colNeonGreen+"-> 200"+ansiReset, 1)
	} else if strings.Contains(line, "-> 206") {
		line = strings.Replace(line, "-> 206", colNeonGreen+"-> 206"+ansiReset, 1)
	} else if strings.Contains(line, "-> 401") || strings.Contains(line, "-> 404") || strings.Contains(line, "-> 403") {
		line = strings.Replace(line, "-> 401", colYellow+"-> 401"+ansiReset, 1)
		line = strings.Replace(line, "-> 404", colYellow+"-> 404"+ansiReset, 1)
		line = strings.Replace(line, "-> 403", colYellow+"-> 403"+ansiReset, 1)
	} else if strings.Contains(line, "-> 500") || strings.Contains(line, "-> 502") {
		line = strings.Replace(line, "-> 500", colRed+"-> 500"+ansiReset, 1)
		line = strings.Replace(line, "-> 502", colRed+"-> 502"+ansiReset, 1)
	}

	for _, m := range []string{"GET", "POST", "DELETE", "PUT"} {
		if strings.Contains(line, " "+m+" ") {
			line = strings.Replace(line, " "+m+" ", " "+ansiBold+colWhite+m+ansiReset+" ", 1)
		}
	}
	return line
}
