//go:build !windows

package mongosh

import (
	"os/exec"
	"syscall"
	"time"
)

// configureProcess puts mongosh in its own process group and kills the whole
// group when the context is cancelled. mongosh can start helper processes;
// killing only the parent would leave them running after a cancel.
func configureProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
}
