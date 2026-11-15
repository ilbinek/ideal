//go:build !windows

package depot

import (
	"os/exec"
	"syscall"
)

// prepareToolProcess puts the tool into a process group of its own and makes
// cancelling kill the whole group. SteamCMD on Linux is a shell script that
// starts the real program; killing only the script would leave that running.
func prepareToolProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}
