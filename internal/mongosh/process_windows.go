//go:build windows

package mongosh

import (
	"os/exec"
	"strconv"
	"time"
)

// configureProcess stops the whole process tree on Windows. taskkill /T /F
// ends the child processes of mongosh as well, so a cancelled export cannot
// keep reading the database.
func configureProcess(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		kill := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
		if err := kill.Run(); err == nil {
			return nil
		}
		return cmd.Process.Kill()
	}
	cmd.WaitDelay = 2 * time.Second
}
