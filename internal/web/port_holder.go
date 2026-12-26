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

package web

// PortHolder returns a short name for the process listening on a TCP port,
// such as "python (PID 1234)", or an empty string when it cannot be found.
func PortHolder(port int) string {
	if port < 1 || port > 65535 {
		return ""
	}
	return portHolder(port)
}
