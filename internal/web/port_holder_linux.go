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

//go:build linux

package web

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// portHolder names the process listening on a TCP port by matching the
// listening socket inode in /proc/net/tcp* with /proc/<pid>/fd.
func portHolder(port int) string {
	want := fmt.Sprintf("%04X", port)
	inodes := []string{}
	for _, name := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(name)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n")[1:] {
			fields := strings.Fields(line)
			if len(fields) < 10 || fields[3] != "0A" {
				continue
			}
			local := strings.Split(fields[1], ":")
			if len(local) == 2 && strings.EqualFold(local[1], want) {
				inodes = append(inodes, fields[9])
			}
		}
	}
	if len(inodes) == 0 {
		return ""
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid := entry.Name()
		if _, err := strconv.Atoi(pid); err != nil {
			continue
		}
		fds, err := os.ReadDir(filepath.Join("/proc", pid, "fd"))
		if err != nil {
			continue
		}
		for _, fd := range fds {
			target, err := os.Readlink(filepath.Join("/proc", pid, "fd", fd.Name()))
			if err != nil {
				continue
			}
			for _, inode := range inodes {
				if target != "socket:["+inode+"]" {
					continue
				}
				name := pid
				if comm, err := os.ReadFile(filepath.Join("/proc", pid, "comm")); err == nil {
					if trimmed := strings.TrimSpace(string(comm)); trimmed != "" {
						name = trimmed
					}
				}
				return fmt.Sprintf("%s (PID %s)", name, pid)
			}
		}
	}
	return ""
}
