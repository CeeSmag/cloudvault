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

const goneText = "The folder with your files is not there. Connect its disk and start again, or choose a folder ({row:folder}). The files are not lost, they are on that disk: /mnt/photos/vault"

func diskMissing(s *dashboard.Snapshot) {
	stopped(s)
	s.Service.StorageGone, s.Service.StorageProblem = goneText, "no folder"
	s.Service.NeedsSudo[system.ActStart] = false
	s.Setup.Storage = system.Step{State: system.StepWrong, Detail: "No folder"}
	s.Setup.Server = s.Setup.Storage
}

func TestMissingDiskIsExplained(t *testing.T) {
	explained := []string{"Connect its disk", "not lost", "/mnt/photos/vault"}
	b := fakebackend.New()
	b.Update(diskMissing)
	b.Fail["start"] = errors.New(goneText) // which is what the service does, before it touches anything
	d := start(t, b)
	d.Resize(80, 24)

	d.Press("s")
	d.RequireContains(append(explained, "choose a folder ([2]", "Files Folder). The files")...) // in two lines
	d.Press("esc")

	d.Type("2")
	d.Press("enter")
	d.RequireContains(append(explained, "choose a folder below")...)
	d.Press("esc")
	d.RequireContains("Files Folder")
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
			row: "[? Not checked]", window: []string{"[? Not checked]", "[Not checked]", "only the administrator can read"}, opens: true,
		},
		"other network": {
			firewall: system.FirewallState{Installed: true, Enabled: true, OtherNetwork: true, Allowed: []system.FirewallRule{{Proto: "tcp", Source: "198.51.100.0/24", Comment: "cloudvault"}}},
			step:     system.Step{State: system.StepWrong, Detail: "Other network"},
			row:      "[! Other network]", window: []string{"[! Other network]", "[! Open for another network]", "198.51.100.0/24, not for the network of today"}, opens: true,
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
			firewall: system.FirewallState{Other: "firewalld", Noted: true, Allowed: []system.FirewallRule{{Proto: "tcp", Source: "192.0.2.0/24", Comment: "cloudvault"}}}, step: system.Step{State: system.StepUnknown, Detail: "Opened, not checked"},
			row: "[? Opened, not checked]", window: []string{"[? Opened, not checked]", "[Opened, not checked]", "port 8080 opened in firewalld for 192.0.2.0/24, not checked"},
		},
		"somebody else's rule": {
			firewall: system.FirewallState{Installed: true, Enabled: true, Allowed: []system.FirewallRule{{Proto: "tcp", Source: "192.0.2.0/24", Comment: "cloudvault"}, foreign}},
			step:     system.Step{State: system.StepDone, Detail: "Open"},
			row:      "[✓ Open]", window: []string{"[✓ Open for your home]"},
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
				d.RequireContains("Open for your home [current]")
			}
			if tc.opens {
				d.Press("1", "enter")
				requireCalls(t, b, "allow_port")
				return
			}
			d.Press("2", "enter")
			switch {
			case tc.firewall.Noted:
				requireSaid(t, d, "Whether others open it is not known", "allow 8080/tcp from 192.0.2.0/24")
				d.Press("enter")
				requireCalls(t, b, "block_port")
			case tc.firewall.Installed:
				screen := oneLine(d.Screen())
				goes, stays, _ := strings.Cut(screen, "These rules stay")
				if !strings.Contains(goes, "allow 8080/tcp from 192.0.2.0/24") || strings.Contains(goes, "made by hand") || !strings.Contains(stays, "made by hand") {
					t.Fatalf("the question does not tell our rules from others:\n%s", d.Screen())
				}
			default:
				requireCalls(t, b)
				d.RequireContains("nftables is on")
			}
		})
	}
}
