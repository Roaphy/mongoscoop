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
