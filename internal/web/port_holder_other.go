//go:build !windows && !linux

package web

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// portHolder names the process listening on a TCP port with lsof, when lsof is
// installed. An empty string means the holder could not be found.
func portHolder(port int) string {
	out, err := exec.Command("lsof", "-nP", "-iTCP:"+strconv.Itoa(port), "-sTCP:LISTEN", "-Fpc").Output()
	if err != nil {
		return ""
	}
	pid, name := "", ""
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "p") {
			if pid == "" {
				pid = strings.TrimPrefix(line, "p")
			}
		} else if strings.HasPrefix(line, "c") && name == "" {
			name = strings.TrimPrefix(line, "c")
		}
	}
	if pid == "" {
		return ""
	}
	if name == "" {
		name = "process"
	}
	return fmt.Sprintf("%s (PID %s)", name, pid)
}
