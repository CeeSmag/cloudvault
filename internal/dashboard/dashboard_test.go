package dashboard

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/dashtest"

	"cloudvault/internal/system"
)

type stubService struct {
	Service
	sudoReady bool
	sudoCmd   *exec.Cmd
}

func (s stubService) SudoReady() bool        { return s.sudoReady }
func (s stubService) SudoCommand() *exec.Cmd { return s.sudoCmd }

func TestDashboard_ConfigPollHeaderAndPrivileged(t *testing.T) {
	ran := 0
	actionOpt := Option{
		Label: "DoThing",
		Run: func(c *Ctx) tea.Cmd {
			return c.State().Privileged(c, "tag.x", "Working...", func(context.Context) (string, error) {
				ran++
				return "done", nil
			})
		},
	}

	makeMap := func() Map {
		return Map{
			Pages: []Page{{
				Title: "Main",
				Panels: []Panel{{
					Title:  "Actions",
					Number: 1,
					Items:  []Addon{Hotkey{Key: "x", Item: actionOpt}},
				}},
			}},
		}
	}

	// 1. Explicit version + cached sudo -> Privileged runs task directly without Exec
	depsCached := Deps{
		Version: "2026.11.26.1",
		Service: stubService{sudoReady: true, sudoCmd: exec.Command("true")},
		Read: func(context.Context) (Snapshot, error) {
			return Snapshot{
				Host:    system.Host{Hostname: "cloudvault-host", OSName: "Linux", Cores: 4, Load1: 0.42},
				Service: system.ServiceState{NeedsSudo: map[string]bool{"tag.x": true}},
			}, nil
		},
	}
	d := dashtest.New(t, Config(nil, depsCached, makeMap()), 120, 40)
	d.Tick()
	d.RequireContains("CloudVault v2026.11.26.1")
	d.Press("x")
	if ran != 1 || len(d.Execs()) != 0 {
		t.Fatalf("cached sudo ran=%d execs=%v", ran, d.Execs())
	}
	// Unbound key message
	d.Press("z")
	d.RequireContains("Nothing on [z]")

	// 2. Uncached sudo + default "dev" version -> Privileged triggers Exec, then hook runs action on success
	depsUncached := depsCached
	depsUncached.Version = ""
	depsUncached.Service = stubService{sudoReady: false, sudoCmd: exec.Command("sudo", "-v")}
	d2 := dashtest.New(t, Config(nil, depsUncached, makeMap()), 120, 40)
	d2.Tick()
	d2.RequireContains("CloudVault vdev")
	d2.Press("x")
	if len(d2.Execs()) != 1 {
		t.Fatalf("uncached sudo execs=%v, want 1", d2.Execs())
	}
	d2.FinishExec(nil)
	if ran != 2 {
		t.Fatalf("after sudo ok ran=%d, want 2", ran)
	}

	// 3. Uncached sudo denied -> privilegedHook flashes error without running action
	d3 := dashtest.New(t, Config(nil, depsUncached, makeMap()), 120, 40)
	d3.Tick()
	d3.Press("x")
	d3.FinishExec(errors.New("denied"))
	if ran != 2 {
		t.Fatalf("denied sudo should not run action, ran=%d", ran)
	}
	d3.RequireContains("sudo")

	// 4. Direct unit check on privilegedHook unrelated tag
	if handled, _ := privilegedHook.Result(nil, dashygotui.TaskResult{Tag: "other"}); handled {
		t.Fatal("privilegedHook should ignore unrelated tags")
	}
	_ = strings.Contains
}
