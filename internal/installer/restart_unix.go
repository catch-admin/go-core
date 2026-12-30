//go:build unix

package installer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// Only replace a bare local invocation. Air and service managers already
// own the process lifecycle and may be running their own Vite and queue.
func canStartDev() bool {
	exe, err := os.Executable()
	return err == nil && len(os.Args) == 1 && os.Getenv("CI") == "" && os.Getenv("CATCHADMIN_NO_DEV") != "1" &&
		strings.Contains(filepath.ToSlash(exe), "/go-build")
}

func restart(dev bool) error {
	if dev {
		npm, err := exec.LookPath("npm")
		if err != nil {
			return err
		}
		return syscall.Exec(npm, []string{"npm", "run", "dev"}, os.Environ())
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	return syscall.Exec(path, os.Args, os.Environ())
}
