package system

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var (
	ServiceUnitPath   = "/etc/systemd/system/cloudvault.service"
	SystemCommandLink = "/usr/local/bin/cloudvault"

	RunPrivileged = func(args ...string) error {
		cmd := exec.Command("sudo", args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}

	SystemctlQuery = func(verb string) bool {
		return exec.Command("systemctl", verb, "--quiet", "cloudvault").Run() == nil
	}
)

func InstalledBinaryPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "lib", "cloudvault", "cloudvault")
}

func CurrentExecutable() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		return real
	}
	return exe
}

func SameFileContent(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	if ai.Size() != bi.Size() {
		return false, nil
	}
	fa, err := os.Open(a)
	if err != nil {
		return false, err
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, err
	}
	defer fb.Close()
	const chunk = 64 << 10
	ba, bb := make([]byte, chunk), make([]byte, chunk)
	for {
		na, ea := io.ReadFull(fa, ba)
		nb, eb := io.ReadFull(fb, bb)
		if !bytes.Equal(ba[:na], bb[:nb]) {
			return false, nil
		}
		if ea == io.EOF || ea == io.ErrUnexpectedEOF {
			return true, nil
		}
		if ea != nil {
			return false, ea
		}
		if eb != nil {
			return false, eb
		}
	}
}

func CopyBinary(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func SyncInstalledBinary(src string) (bool, error) {
	dst := InstalledBinaryPath()
	if src == "" || src == dst {
		return false, nil
	}
	srcInfo, err := os.Stat(src)
	if err != nil {
		return false, err
	}
	if dstInfo, err := os.Stat(dst); err == nil {
		if same, _ := SameFileContent(src, dst); same {
			return false, nil
		}
		if !srcInfo.ModTime().After(dstInfo.ModTime()) {
			return false, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return false, err
	}
	if err := CopyBinary(src, dst); err != nil {
		return false, fmt.Errorf("could not install %s: %w", dst, err)
	}
	_ = os.Chtimes(dst, srcInfo.ModTime(), srcInfo.ModTime())
	return true, nil
}

func UnitExecStart(unit string) string {
	for _, line := range strings.Split(unit, "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "ExecStart="); ok {
			v = strings.TrimLeft(v, "-@:+!")
			if f := strings.Fields(v); len(f) > 0 {
				return strings.Trim(f[0], `"`)
			}
		}
	}
	return ""
}

func UnitBelongsToHome(unit, home string) bool {
	for _, line := range strings.Split(unit, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "Environment=HOME="); ok {
			return filepath.Clean(strings.Trim(v, `"`)) == filepath.Clean(home)
		}
	}
	return true
}

func Relink(link, target string) error {
	tmp := link + ".tmp"
	if err := os.Symlink(target, tmp); err == nil {
		if err := os.Rename(tmp, link); err == nil {
			return nil
		}
		_ = os.Remove(tmp)
	}
	return RunPrivileged("ln", "-sfn", target, link)
}
