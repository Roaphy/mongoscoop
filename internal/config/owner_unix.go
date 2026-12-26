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

//go:build !windows

package config

import (
	"os"
	"path/filepath"
	"syscall"
)

// owner is the account a file belongs to, as the system numbers it.
type owner struct {
	uid, gid int
	ok       bool
}

// These two are variables so a test can pretend to be root and watch the call
// instead of changing a real owner.
var (
	euid  = os.Geteuid
	chown = os.Chown
)

// ownerOf reports who owns path, or the directory that holds it when path is not
// there yet. A path that cannot be read has no owner to copy.
func ownerOf(path string) owner {
	info, err := os.Stat(path)
	if err != nil {
		info, err = os.Stat(filepath.Dir(path))
		if err != nil {
			return owner{}
		}
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return owner{}
	}
	return owner{uid: int(stat.Uid), gid: int(stat.Gid), ok: true}
}

// handOver gives path the owner in o. Only root can do that, and only root needs
// to: a file root writes in the service's folder would otherwise belong to root,
// and the service could not read it. A folder that belongs to root has no other
// owner to copy, so a root-owned install is left as it is.
func handOver(path string, o owner) error {
	if !o.ok || euid() != 0 {
		return nil
	}
	if o.uid == 0 && o.gid == 0 {
		return nil
	}
	return chown(path, o.uid, o.gid)
}
