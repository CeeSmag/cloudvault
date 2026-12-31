package system

import (
	"os/exec"
	"syscall"
	"testing"

	"cloudvault/internal/config"
	"cloudvault/internal/media"
)

// A closed terminal ends every command in the dashboard's process group.
func TestDetachedRunsInAGroupOfItsOwn(t *testing.T) {
	cmd := detached(exec.Command("sleep", "60"))
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }) // it was only started to be looked at
	group, err := syscall.Getpgid(cmd.Process.Pid)
	if err != nil || group != cmd.Process.Pid || group == syscall.Getpgrp() {
		t.Errorf("group %d (%v) of process %d, and ours is %d", group, err, cmd.Process.Pid, syscall.Getpgrp())
	}
}

// An encoder saved under an older name is the one of its device, which the list has.
func TestAnOlderEncoderNameIsThatOfItsDevice(t *testing.T) {
	orig := detectDevices
	t.Cleanup(func() { detectDevices = orig })
	detectDevices = func() []media.Device {
		return []media.Device{{ID: "amd-igpu", Name: "AMD iGPU", Vendor: "AMD", Kind: "iGPU", Encoder: "vaapi"}}
	}
	cfg := config.DefaultConfig()
	for mode, want := range map[string]string{"vaapi": "amd-igpu", "amd": "amd-igpu", "auto": "auto", "cpu": "cpu"} {
		cfg.HardwareAccel = mode
		if got := (Settings{}).ReadSettings(*cfg).TranscodeID; got != want {
			t.Errorf("%s: TranscodeID = %q, want %q", mode, got, want)
		}
	}
}
