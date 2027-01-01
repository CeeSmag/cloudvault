package cli_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cloudvault/internal/cli"
	"cloudvault/internal/config"
	"cloudvault/internal/rows"
	"cloudvault/internal/system"
)

// updates notes what it is asked to do.
type updates struct {
	did  []string
	fail error
}

func (u *updates) do(what string) (string, error) {
	u.did = append(u.did, what)
	if u.fail != nil {
		return "", u.fail
	}
	return "It did " + what + ": " + rows.Update, nil
}
func (u *updates) LookForUpdate(context.Context) (string, error) { return u.do("look") }
func (u *updates) InstallUpdate(_ context.Context, version string) (string, error) {
	return u.do("update " + version)
}
func (u *updates) Prepare(context.Context) error { _, err := u.do("prepare"); return err }

func TestUpdateCommand(t *testing.T) {
	isNew := system.Update{Now: "2027.1.1.1", New: "2027.1.5.2", News: []string{"It is faster."}, Size: "38.1 MB"}
	byHand := isNew
	byHand.ByHand = "It came with a package."
	const question, no = "Install it now? [y/N]", "No changes made."
	for name, tt := range map[string]struct {
		command, answer string
		is              system.Update
		does            []string
		says, not       string
	}{
		"yes":             {"update", "y\n", isNew, []string{"look", "update 2027.1.5.2"}, "It did update 2027.1.5.2: cloudvault update", no},
		"yes, in full":    {"update", " YES\n", isNew, []string{"look", "update 2027.1.5.2"}, question, no},
		"no":              {"update", "n\n", isNew, []string{"look"}, no, "It did"},
		"only Enter":      {"update", "\n", isNew, []string{"look"}, no, "It did"},
		"nobody there":    {"update", "", isNew, []string{"look"}, no, "It did"},
		"a script":        {"update --yes", "", isNew, []string{"look", "update 2027.1.5.2"}, "It did update", question},
		"there is none":   {"update --yes", "", system.Update{Now: "2027.1.1.1"}, []string{"look"}, "It did look", question},
		"only looking":    {"update --check", "y\n", isNew, []string{"look"}, "It did look: cloudvault update", question},
		"a package":       {"update --yes", "", byHand, []string{"look"}, "It did look", question},
		"getting ready":   {"update --prepare", "", isNew, []string{"prepare"}, "Preparation complete.", question},
		"what is no flag": {"update --now", "", isNew, nil, "flag provided but not defined", "It did"},
	} {
		t.Run(name, func(t *testing.T) {
			d, out, errOut := testDeps(t, config.DefaultConfig(), &fakeLocalClient{})
			u := &updates{}
			d.Updates, d.Stdin, d.ReadUpdate = u, strings.NewReader(tt.answer), func() system.Update { return tt.is }
			code := cli.Run(t.Context(), strings.Fields(tt.command), d)
			said := out.String() + errOut.String()
			if !slices.Equal(u.did, tt.does) || !strings.Contains(said, tt.says) || strings.Contains(said, tt.not) || (code == cli.ExitOK) != (tt.does != nil) {
				t.Errorf("%d, did %q, says\n%s", code, u.did, said)
			}
			if strings.Contains(said, question) && !strings.Contains(said, "CloudVault 2027.1.5.2\n\nRelease notes:\n- It is faster.\n\nDownload: 38.1 MB from github.com, ") {
				t.Errorf("the question does not say what it is about:\n%s", said)
			}
		})
	}
	for _, command := range []string{"update", "update --check", "update --prepare"} {
		d, _, errOut := testDeps(t, config.DefaultConfig(), &fakeLocalClient{})
		d.Updates = &updates{fail: errors.New("no luck; see " + rows.Diagnostics)}
		if code := cli.Run(t.Context(), strings.Fields(command), d); code != cli.ExitError || errOut.String() != "Error: no luck; see cloudvault logs\n" {
			t.Errorf("%s: %d, %s", command, code, errOut)
		}
	}
}

// "ssh computer cloudvault update --yes", and the connection breaks: what it writes from then on
// reaches nobody, and must not end it in the middle.
func TestAnUpdateSurvivesABrokenConnection(t *testing.T) {
	if done := os.Getenv("BROKEN"); done != "" {
		d, _, _ := testDeps(t, config.DefaultConfig(), &fakeLocalClient{})
		d.Stdout, d.Updates = os.Stdout, brokenConnection(done)
		d.ReadUpdate = func() system.Update { return system.Update{New: "2027.1.5.2"} }
		cli.Run(context.Background(), []string{"update", "--yes"}, d)
		return
	}
	done := filepath.Join(t.TempDir(), "done")
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), "BROKEN="+done)
	pipe, err := cmd.StdoutPipe()
	if err == nil {
		err = cmd.Start()
	}
	if err != nil {
		t.Fatal(err)
	}
	_, _ = bufio.NewReader(pipe).ReadString('\n')
	_ = pipe.Close()
	err = cmd.Wait()
	if got, _ := os.ReadFile(done); string(got) != "it was stopped, and came to its end" {
		t.Errorf("it says %q, and ends with %v", got, err)
	}
}

// brokenConnection is an update that writes until nobody reads it, and then notes in a file that
// it goes on.
type brokenConnection string

func (brokenConnection) LookForUpdate(context.Context) (string, error) { return "", nil }
func (brokenConnection) Prepare(context.Context) error                 { return nil }
func (done brokenConnection) InstallUpdate(ctx context.Context, _ string) (string, error) {
	for err := error(nil); err == nil; {
		_, err = fmt.Fprintln(system.TaskOutput(ctx), "Restart the service...")
	}
	<-ctx.Done()
	return "", os.WriteFile(string(done), []byte("it was stopped, and came to its end"), 0o600)
}
