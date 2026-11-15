//go:build windows

package depot

import (
	"os/exec"
	"strconv"
)

// prepareToolProcess makes cancelling kill the tool together with the
// processes it started.
func prepareToolProcess(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(cmd.Process.Pid)).Run(); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}
