//go:build windows

package config

// owner is the account a file belongs to. Windows keeps its own access rules,
// and a file an administrator writes there is not locked away from the service,
// so there is nothing to copy.
type owner struct{ ok bool }

func ownerOf(path string) owner { return owner{} }

func handOver(path string, o owner) error { return nil }
