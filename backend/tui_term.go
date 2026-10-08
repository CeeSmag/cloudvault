package main

// Terminal session for the full-screen TUI: raw mode + alternate screen +
// hidden cursor, a pausable stdin reader, an escape-sequence aware key parser
// and single-write synchronized frame output.

import (
	"bytes"
	"io"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const (
	seqSyncBegin  = "\033[?2026h"
	seqSyncEnd    = "\033[?2026l"
	seqHideCursor = "\033[?25l"
	seqShowCursor = "\033[?25h"
	seqWrapOff    = "\033[?7l"
	seqWrapOn     = "\033[?7h"
	seqClear      = "\033[2J"
)

// ---------------------------------------------------------------------------
// Frame output
// ---------------------------------------------------------------------------

// composeFrame turns exactly-sized lines into one synchronized update that
// positions every row absolutely (no "\n", so the terminal never scrolls).
func composeFrame(lines []string, clear bool) string {
	var b strings.Builder
	b.WriteString(seqSyncBegin)
	if clear {
		b.WriteString(ansiReset + seqClear)
	}
	for i, l := range lines {
		b.WriteString("\033[")
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString(";1H")
		b.WriteString(l)
		b.WriteString(ansiReset)
	}
	b.WriteString(seqSyncEnd)
	return b.String()
}

// ---------------------------------------------------------------------------
// Terminal mode
// ---------------------------------------------------------------------------

// tuiEnter switches to raw mode, the alternate screen, hides the cursor and
// disables auto-wrap so writing the last column never scrolls.
func tuiEnter() {
	_ = setTerminalRaw(true)
	enterAltScreen()
	os.Stdout.WriteString(seqHideCursor + seqWrapOff + seqClear)
}

// tuiSuspend hands the (still alternate) screen to a line-oriented flow:
// cooked mode, visible cursor, auto-wrap on, cleared screen.
func tuiSuspend() {
	os.Stdout.WriteString(seqSyncEnd + ansiReset + seqWrapOn + seqShowCursor + "\033[H" + seqClear)
	_ = setTerminalRaw(false)
}

// ---------------------------------------------------------------------------
// Logging capture: library logging must never print over the frame.
// ---------------------------------------------------------------------------

var structuredLogLine = regexp.MustCompile(`\[(DEBUG|INFO|WARN|ERROR)\]\[`)

// logCapture routes the standard logger into GlobalLogBuffer (visible in
// Diagnostic Center → Live Logs). Lines produced by LogInfo/LogWarn/... are
// already in the buffer and are dropped to avoid duplicates.
type logCapture struct{}

func (logCapture) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		if line == "" || structuredLogLine.MatchString(line) {
			continue
		}
		GlobalLogBuffer.Add(LogEntry{Level: LevelInfo, Category: "LOG", Message: line})
	}
	return len(p), nil
}

// redirectLogging installs logCapture and returns a function restoring the
// previous writer.
func redirectLogging() func() {
	prev := log.Writer()
	log.SetOutput(logCapture{})
	return func() { log.SetOutput(prev) }
}

// ---------------------------------------------------------------------------
// Input
// ---------------------------------------------------------------------------

type keyKind int

const (
	keyRune keyKind = iota
	keyEnter
	keyBackspace
	keyEsc
	keyUp
	keyDown
	keyPgUp
	keyPgDn
	keyEOF
	keyCtrlQ // stop the service and exit
)

type keyEvent struct {
	kind keyKind
	r    rune
}

// inputReader reads stdin in a goroutine. It can be stopped (before a
// line-oriented flow takes over stdin) and restarted afterwards.
type inputReader struct {
	ch   chan []byte
	stop chan struct{}
	done chan struct{}
}

func startInputReader(f *os.File) *inputReader {
	ir := &inputReader{ch: make(chan []byte, 16), stop: make(chan struct{}), done: make(chan struct{})}
	fd := int(f.Fd())
	go func() {
		defer close(ir.done)
		defer tuiPanicGuard()
		buf := make([]byte, 512)
		for {
			select {
			case <-ir.stop:
				return
			default:
			}
			fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
			n, err := unix.Poll(fds, 50)
			if err != nil || n == 0 {
				continue
			}
			if fds[0].Revents&(unix.POLLIN|unix.POLLHUP|unix.POLLERR) == 0 {
				continue
			}
			nr, err := unix.Read(fd, buf)
			if err == unix.EINTR || err == unix.EAGAIN {
				continue
			}
			var chunk []byte
			if nr > 0 {
				chunk = append([]byte(nil), buf[:nr]...)
			} // nr <= 0 after a readable poll means EOF / hangup: nil chunk
			select {
			case ir.ch <- chunk:
			case <-ir.stop:
				return
			}
			if chunk == nil {
				return
			}
		}
	}()
	return ir
}

// Stop halts the reader and waits until it no longer touches stdin.
func (ir *inputReader) Stop() {
	if ir == nil {
		return
	}
	select {
	case <-ir.stop:
	default:
		close(ir.stop)
	}
	<-ir.done
}

// keyParser converts raw bytes into key events. Escape sequences (arrows,
// mouse reports, focus events, OSC replies...) are consumed whole so their
// bytes can never trigger letter shortcuts. An incomplete sequence is kept
// until more bytes arrive or flush() is called after a short timeout.
type keyParser struct {
	pending []byte
}

const maxEscapeLen = 64

func (p *keyParser) hasPending() bool { return len(p.pending) > 0 }

func (p *keyParser) feed(data []byte) []keyEvent {
	p.pending = append(p.pending, data...)
	var evs []keyEvent
	b := p.pending
	i := 0
	for i < len(b) {
		c := b[i]
		switch {
		case c == 0x1b:
			n, ev, complete := parseEscape(b[i:])
			if !complete {
				if len(b)-i > maxEscapeLen { // garbage: drop it
					i = len(b)
					continue
				}
				p.pending = append([]byte(nil), b[i:]...)
				return evs
			}
			if ev != nil {
				evs = append(evs, *ev)
			}
			i += n
		case c == '\r' || c == '\n':
			evs = append(evs, keyEvent{kind: keyEnter})
			i++
		case c == 0x7f || c == 0x08:
			evs = append(evs, keyEvent{kind: keyBackspace})
			i++
		case c == 0x11: // Ctrl+Q
			evs = append(evs, keyEvent{kind: keyCtrlQ})
			i++
		case c < 0x20:
			i++
		case c < 0x80:
			evs = append(evs, keyEvent{kind: keyRune, r: rune(c)})
			i++
		default:
			if !utf8.FullRune(b[i:]) {
				p.pending = append([]byte(nil), b[i:]...)
				return evs
			}
			r, size := utf8.DecodeRune(b[i:])
			evs = append(evs, keyEvent{kind: keyRune, r: r})
			i += size
		}
	}
	p.pending = p.pending[:0]
	return evs
}

// flush resolves a pending prefix after the escape timeout: a lone ESC is the
// Esc key, anything else is an abandoned partial sequence and is discarded.
func (p *keyParser) flush() []keyEvent {
	defer func() { p.pending = p.pending[:0] }()
	if len(p.pending) == 1 && p.pending[0] == 0x1b {
		return []keyEvent{{kind: keyEsc}}
	}
	return nil
}

// parseEscape parses a sequence starting with ESC. It returns the number of
// bytes consumed, an optional key event and whether the sequence is complete.
func parseEscape(b []byte) (int, *keyEvent, bool) {
	if len(b) < 2 {
		return 0, nil, false
	}
	ev := func(k keyKind) *keyEvent { return &keyEvent{kind: k} }
	switch b[1] {
	case '[': // CSI
		if len(b) < 3 {
			return 0, nil, false
		}
		if b[2] == 'M' { // X10 mouse: ESC [ M b x y
			if len(b) < 6 {
				return 0, nil, false
			}
			return 6, nil, true
		}
		for j := 2; j < len(b); j++ {
			if b[j] >= 0x40 && b[j] <= 0x7e {
				params := string(b[2:j])
				switch b[j] {
				case 'A':
					return j + 1, ev(keyUp), true
				case 'B':
					return j + 1, ev(keyDown), true
				case '~':
					switch params {
					case "5":
						return j + 1, ev(keyPgUp), true
					case "6":
						return j + 1, ev(keyPgDn), true
					}
				}
				return j + 1, nil, true
			}
		}
		return 0, nil, false
	case 'O': // SS3 (application cursor keys, F1-F4)
		if len(b) < 3 {
			return 0, nil, false
		}
		switch b[2] {
		case 'A':
			return 3, ev(keyUp), true
		case 'B':
			return 3, ev(keyDown), true
		}
		return 3, nil, true
	case ']', 'P', '_', '^': // OSC / DCS / APC / PM: until BEL or ST
		if i := bytes.IndexByte(b[2:], 0x07); i >= 0 {
			return i + 3, nil, true
		}
		if i := bytes.Index(b[2:], []byte{0x1b, '\\'}); i >= 0 {
			return i + 4, nil, true
		}
		return 0, nil, false
	case 0x1b: // ESC ESC: first one is a real Esc press
		return 1, ev(keyEsc), true
	default: // Alt+key: swallow both bytes
		_, size := utf8.DecodeRune(b[1:])
		return 1 + size, nil, true
	}
}

// ---------------------------------------------------------------------------
// Panic safety
// ---------------------------------------------------------------------------

var tuiActive struct {
	sync.Mutex
	on      bool
	restore func()
}

// tuiPanicGuard must be deferred in every TUI goroutine: on panic it restores
// the terminal before letting the panic continue, so the message is readable.
func tuiPanicGuard() {
	if r := recover(); r != nil {
		tuiActive.Lock()
		restore := tuiActive.restore
		tuiActive.Unlock()
		if restore != nil {
			restore()
		}
		panic(r)
	}
}

func setTUIRestore(fn func()) {
	tuiActive.Lock()
	tuiActive.restore = fn
	tuiActive.on = fn != nil
	tuiActive.Unlock()
}

// writeAll writes s in one call to w.
func writeAll(w io.Writer, s string) { _, _ = io.WriteString(w, s) }

// escapeTimeout is how long a lone ESC waits for the rest of a sequence.
const escapeTimeout = 40 * time.Millisecond
