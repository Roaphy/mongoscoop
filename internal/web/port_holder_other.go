// Copyright 2026 Ahmed Habeeb
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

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
