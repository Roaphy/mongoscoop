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

//go:build windows

package web

import (
	"encoding/csv"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// portHolder names the process listening on a TCP port, using netstat and
// tasklist. An empty string means the holder could not be found.
func portHolder(port int) string {
	out, err := exec.Command("netstat", "-ano", "-p", "tcp").Output()
	if err != nil {
		return ""
	}
	suffix := ":" + strconv.Itoa(port)
	pid := ""
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 5 || !strings.HasSuffix(fields[1], suffix) {
			continue
		}
		state := strings.ToUpper(fields[3])
		if state != "LISTENING" && state != "ABHÖREN" {
			continue
		}
		pid = fields[4]
		break
	}
	if pid == "" {
		return ""
	}
	name := pid
	if list, err := exec.Command("tasklist", "/FI", "PID eq "+pid, "/FO", "CSV", "/NH").Output(); err == nil {
		reader := csv.NewReader(strings.NewReader(strings.TrimSpace(string(list))))
		if row, err := reader.Read(); err == nil && len(row) > 0 && strings.TrimSpace(row[0]) != "" {
			name = strings.TrimSpace(row[0])
		}
	}
	return fmt.Sprintf("%s (PID %s)", name, pid)
}
