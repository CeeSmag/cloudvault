package main

// Handing the terminal back.
//
// Two things need the real terminal rather than a frame: the sudo password
// prompt and the live journal viewer. Bubble Tea's Exec releases the terminal,
// runs them and takes it back, so neither needs raw-mode juggling here.
//
// Both go through the backend, which is what the test harness stubs, and the
// hand-over itself is injected (m.exec) so tests can record it instead of
// running it.

import (
	"io"

	tea "charm.land/bubbletea/v2"
)

// btHandover is a blocking piece of work that owns the terminal while it runs.
type btHandover func(name string, run func() error, done func(error) tea.Msg) tea.Cmd

// btRealHandover runs the work through Bubble Tea's Exec.
func btRealHandover(_ string, run func() error, done func(error) tea.Msg) tea.Cmd {
	return tea.Exec(btExecFunc{run: run}, func(err error) tea.Msg { return done(err) })
}

// btExecFunc adapts a plain function to Bubble Tea's ExecCommand. The work
// already writes to the process's own standard streams, which are the ones
// Bubble Tea hands back, so the setters have nothing to do.
type btExecFunc struct{ run func() error }

func (e btExecFunc) Run() error          { return e.run() }
func (e btExecFunc) SetStdin(io.Reader)  {}
func (e btExecFunc) SetStdout(io.Writer) {}
func (e btExecFunc) SetStderr(io.Writer) {}
