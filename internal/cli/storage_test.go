package cli_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/cli"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
)

func TestStatusAndDoctorSayThatTheDiskIsMissing(t *testing.T) {
	const gone = "the folder with your files is not there. Connect its disk"
	fc := &fakeLocalClient{doctorErr: localapi.ErrServiceDown}
	d, out, _ := testDeps(t, config.DefaultConfig(), fc)
	d.CheckStorage = func(config.Config) error { return errors.New(gone) }

	if code := cli.Run(t.Context(), []string{"status"}, d); code != cli.ExitOK || !strings.Contains(out.String(), gone) {
		t.Fatalf("status = %d %s", code, out)
	}
	out.Reset()
	var status struct {
		Problem string `json:"storage_problem"`
	}
	if code := cli.Run(t.Context(), []string{"status", "--json"}, d); code != cli.ExitOK || json.Unmarshal(out.Bytes(), &status) != nil || status.Problem != gone {
		t.Fatalf("status --json = %d %s", code, out)
	}
	out.Reset()
	var report diag.DoctorReport
	if code := cli.Run(t.Context(), []string{"doctor", "--json"}, d); code != cli.ExitError || json.Unmarshal(out.Bytes(), &report) != nil {
		t.Fatalf("doctor = %d %s", code, out)
	}
	if first := report.Checks[0]; report.OverallStatus != "CRITICAL" || first.Status != "FAIL" || !strings.Contains(first.Details, gone) {
		t.Fatalf("doctor says %s %+v", report.OverallStatus, first)
	}
}

// With the server stopped, the real offline doctor looks at the folder itself,
// and makes nothing there.
func TestDoctorWhileTheServerIsStopped(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.StorageDir = t.TempDir()
	cfg.TrashDir = ""
	for _, name := range []string{".trash/1", ".trash/1.meta.json", ".trash/2.meta.json"} {
		path := filepath.Join(cfg.StorageDir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte("{}"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	report := cli.DefaultDeps().RunDoctorOffline(cfg)
	details := map[string]string{}
	for _, c := range report.Checks {
		details[c.Name] = c.Status + " " + c.Details
	}
	if !strings.HasPrefix(details["Root Storage Directory"], "PASS") || !strings.Contains(details["Trash Directory"], "2 items") {
		t.Fatalf("report: %v", details)
	}

	cfg.StorageDir = filepath.Join(cfg.StorageDir, "missing")
	if report := cli.DefaultDeps().RunDoctorOffline(cfg); report.OverallStatus != "CRITICAL" {
		t.Fatalf("a missing folder is %s", report.OverallStatus)
	}
	if _, err := os.Stat(cfg.StorageDir); !os.IsNotExist(err) {
		t.Fatalf("doctor made the folder: %v", err)
	}
}

func TestConfigSetMakesTheStorageFolder(t *testing.T) {
	cfg := config.DefaultConfig()
	d, _, errOut := testDeps(t, cfg, &fakeLocalClient{})
	dir := filepath.Join(t.TempDir(), "new", "vault")
	if code := cli.Run(t.Context(), []string{"config", "set", "storage_dir", dir}, d); code != cli.ExitOK || cfg.StorageDir != dir {
		t.Fatalf("config set = %d %s, saved %q", code, errOut, cfg.StorageDir)
	}
	if cfg.TrashDir != filepath.Join(dir, ".trash") {
		t.Fatalf("the trash stays at %q", cfg.TrashDir)
	}
	if info, err := os.Stat(cfg.TrashDir); err != nil || !info.IsDir() {
		t.Fatalf("a chosen folder has to be there: %v", err)
	}

	// The server runs in another folder, so a relative path is saved in full.
	t.Chdir(dir)
	if code := cli.Run(t.Context(), []string{"config", "set", "storage_dir", "sub"}, d); code != cli.ExitOK || cfg.StorageDir != filepath.Join(dir, "sub") {
		t.Fatalf("config set sub = %d, saved %q", code, cfg.StorageDir)
	}
	cfg.StorageDir = dir

	blocked := filepath.Join(dir, "file")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if code := cli.Run(t.Context(), []string{"config", "set", "storage_dir", filepath.Join(blocked, "vault")}, d); code != cli.ExitError || cfg.StorageDir != dir {
		t.Fatalf("a folder that cannot be made: %d, saved %q", code, cfg.StorageDir)
	}
}

// The running server goes on storing into the old folder until it is restarted. Who
// is not told takes the old disk away, with what came in since.
func TestConfigSetStorageDirSaysThatItNeedsARestart(t *testing.T) {
	d, out, errOut := testDeps(t, config.DefaultConfig(), &fakeLocalClient{})
	if code := cli.Run(t.Context(), []string{"config", "set", "storage_dir", filepath.Join(t.TempDir(), "new-disk")}, d); code != cli.ExitOK {
		t.Fatalf("config set = %d %s", code, errOut)
	}
	if !strings.Contains(out.String(), "Updated storage_dir and trash_dir. The running server uses it after a restart: cloudvault restart") {
		t.Errorf("the server runs and uses the old folder; all that is said: %q", out)
	}
}

// What was deleted stays in the old trash folder, where nobody shows it or removes it.
func TestConfigSetTrashDirSaysWhatStaysInTheOldOne(t *testing.T) {
	cfg := config.DefaultConfig()
	old := t.TempDir()
	cfg.TrashDir = old
	if err := errors.Join(os.WriteFile(filepath.Join(old, "1"), nil, 0o600), os.WriteFile(filepath.Join(old, "1.meta.json"), []byte("{}"), 0o600)); err != nil {
		t.Fatal(err)
	}
	d, out, _ := testDeps(t, cfg, &fakeLocalClient{})
	for _, key := range []string{"storage_dir", "trash_dir"} { // where CloudVault has its settings
		if code := cli.Run(t.Context(), []string{"config", "set", key, filepath.Join(config.StateDir(), "x")}, d); code == cli.ExitOK {
			t.Errorf("%s is saved: %s", key, out)
		}
	}
	if code := cli.Run(t.Context(), []string{"config", "set", "trash_dir", filepath.Join(t.TempDir(), "trash")}, d); code != cli.ExitOK {
		t.Fatalf("config set = %d", code)
	}
	if !strings.Contains(out.String(), "1 deleted file(s) stay") || !strings.Contains(out.String(), old) {
		t.Errorf("one deleted file is left in %s; all that is said: %q", old, out)
	}
}
