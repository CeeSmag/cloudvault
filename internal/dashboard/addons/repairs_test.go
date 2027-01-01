package addons

import (
	"errors"
	"strings"
	"testing"

	"cloudvault/internal/dashboard"
	"cloudvault/internal/dashboard/fakebackend"
	"cloudvault/internal/system"
)

var errFake = errors.New("open user.rules: permission denied")

const goneText = "The storage directory was not found. Mount its disk and start again, or select another one ({row:folder}). The files are not lost, they are on that disk: /mnt/photos/vault"

func diskMissing(s *dashboard.Snapshot) {
	stopped(s)
	s.Service.StorageGone, s.Service.StorageProblem = goneText, "not found"
	s.Service.NeedsSudo[system.ActStart] = false
	s.Setup.Storage = system.Step{State: system.StepWrong, Detail: "Not found"}
	s.Setup.Server = s.Setup.Storage
}

func TestMissingDiskIsExplained(t *testing.T) {
	explained := []string{"its disk and start again", "not lost", "/mnt/photos/vault"}
	b := fakebackend.New()
	b.Update(diskMissing)
	b.Fail["start"] = errors.New(goneText) // which is what the service does, before it touches anything
	d := start(t, b)
	d.Resize(80, 24)

	d.Press("s")
	d.RequireContains(append(explained, "select another one ([2]", "Storage Path). The files")...) // in two lines
	d.Press("esc")

	d.Type("2")
	d.Press("enter")
	d.RequireContains(append(explained, "select another one below")...)
	d.Press("esc")
	d.RequireContains("Storage Path")
	d.RequireAbsent("not lost")
}

// oneLine is a screen without its borders and line breaks.
func oneLine(screen string) string {
	return strings.Join(strings.FieldsFunc(screen, func(r rune) bool { return strings.ContainsRune(" \n│╭╮╰╯─┐┌└┘", r) }), " ")
}

func TestFirewallRowsSayWhatIsKnown(t *testing.T) {
	foreign := system.FirewallRule{Proto: "tcp", Source: "0.0.0.0/0", Comment: "made by hand"}
	tests := map[string]struct {
		firewall system.FirewallState
		step     system.Step
		row      string // the badge of row [5]
		window   []string
		opens    bool // [2] in the window opens the port, or asks whether to block it
	}{
		"not readable": {
			firewall: system.FirewallState{Installed: true, Enabled: true, ReadErr: errFake}, step: system.Step{State: system.StepUnknown, Detail: "Not checked"},
			row: "[? Not checked]", window: []string{"[? Not checked]", "[Not checked]", "root privileges required"}, opens: true,
		},
		"other network": {
			firewall: system.FirewallState{Installed: true, Enabled: true, OtherNetwork: true, Allowed: []system.FirewallRule{{Proto: "tcp", Source: "198.51.100.0/24", Comment: "cloudvault"}}},
			step:     system.Step{State: system.StepWrong, Detail: "Rule for other subnet"},
			row:      "[! Rule for other subnet]", window: []string{"│ [! Rule for other subnet] │", "Firewall       [! Rule for other subnet]", "198.51.100.0/24, not the current subnet"}, opens: true,
		},
		"firewalld": {
			firewall: system.FirewallState{Other: "firewalld"}, step: system.Step{State: system.StepUnknown, Detail: "Not checked"},
			row: "[? Not checked]", window: []string{"[? Not checked]", "firewalld"}, opens: true,
		},
		"nftables": {
			firewall: system.FirewallState{Other: "nftables"}, step: system.Step{State: system.StepUnknown, Detail: "Not checked"},
			row: "[? Not checked]", window: []string{"[? Not checked]", "nftables"},
		},
		"firewalld, opened by CloudVault": {
			firewall: system.FirewallState{Other: "firewalld", Noted: true, Allowed: []system.FirewallRule{{Proto: "tcp", Source: "192.0.2.0/24", Comment: "cloudvault"}}}, step: system.Step{State: system.StepUnknown, Detail: "Rule not verified"},
			row: "[? Rule not verified]", window: []string{"[? Rule not verified]", "[Rule not verified]", "port 8080 allowed in firewalld from 192.0.2.0/24, not verified"},
		},
		"somebody else's rule": {
			firewall: system.FirewallState{Installed: true, Enabled: true, Allowed: []system.FirewallRule{{Proto: "tcp", Source: "192.0.2.0/24", Comment: "cloudvault"}, foreign}},
			step:     system.Step{State: system.StepDone, Detail: "Open"},
			row:      "[✓ Open]", window: []string{"[✓ Open (LAN)]"},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			b := fakebackend.New()
			b.Update(func(s *dashboard.Snapshot) { s.Service.Firewall, s.Setup.Network = tc.firewall, tc.step })
			b.SudoOK = true
			d := start(t, b)
			d.Press("tab")
			d.RequireContains(tc.row)
			d.Type("5")
			d.Press("enter")
			d.RequireContains(tc.window...)
			d.Press("2", "enter")
			if tc.firewall.Noted {
				d.RequireContains("Allow LAN [current]")
			}
			if tc.opens {
				d.Press("1", "enter")
				requireCalls(t, b, "allow_port")
				return
			}
			d.Press("2", "enter")
			switch {
			case tc.firewall.Noted:
				requireSaid(t, d, "Whether other rules allow this port is unknown", "allow 8080/tcp from 192.0.2.0/24")
				d.Press("enter")
				requireCalls(t, b, "block_port")
			case tc.firewall.Installed:
				screen := oneLine(d.Screen())
				goes, stays, _ := strings.Cut(screen, "These rules were not created by CloudVault")
				if !strings.Contains(goes, "allow 8080/tcp from 192.0.2.0/24") || strings.Contains(goes, "made by hand") || !strings.Contains(stays, "made by hand") {
					t.Fatalf("the question does not tell our rules from others:\n%s", d.Screen())
				}
			default:
				requireCalls(t, b)
				d.RequireContains("nftables is active")
			}
		})
	}
}
