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

package config

// owner is the account a file belongs to. Windows keeps its own access rules,
// and a file an administrator writes there is not locked away from the service,
// so there is nothing to copy.
type owner struct{ ok bool }

func ownerOf(path string) owner { return owner{} }

func handOver(path string, o owner) error { return nil }
