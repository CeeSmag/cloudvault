package tui

import "strings"

// btop-grade TrueColor and ANSI terminal palette
const (
	ansiReset        = "\033[0m"
	ansiBold         = "\033[1m"
	ansiDim          = "\033[2m"
	ansiItalic       = "\033[3m"
	colUnderline     = "\033[4m"
	colBorder        = "\033[38;2;0;180;216m" // Electric Cyan / Teal
	colTitleTag      = "\033[1;38;2;255;255;255;48;2;14;116;144m"
	colCyan          = "\033[38;2;56;189;248m"
	colBrightCyan    = "\033[1;38;2;56;189;248m"
	colNeonGreen     = "\033[1;38;2;34;197;94m"
	colGreen         = "\033[38;2;74;222;128m"
	colYellow        = "\033[38;2;251;191;36m"
	colBrightYellow  = "\033[1;38;2;251;191;36m"
	colOrange        = "\033[38;2;249;115;22m"
	colRed           = "\033[1;38;2;239;68;68m"
	colPurple        = "\033[38;2;168;85;247m"
	colMuted         = "\033[38;2;148;163;184m"
	colWhite         = "\033[1;38;2;248;250;252m"
	ansiBorderCol    = colBorder
	ansiGreen        = colGreen
	ansiBrightGreen  = colNeonGreen
	ansiCyan         = colCyan
	ansiBrightCyan   = colBrightCyan
	ansiYellow       = colYellow
	ansiBrightYellow = colBrightYellow
	ansiRed          = colRed
	ansiBrightRed    = colRed
)

// colorizeLogLine applies TrueColor highlights to log lines based on level and status codes.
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
