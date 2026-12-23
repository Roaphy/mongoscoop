package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
)

// readSecretFile reads a runtime secret (a login token or metrics token) from
// a file. On Unix the file must be private to its owner: mode 0600 or 0400,
// with no group or other access. The file is part of the host and Kubernetes
// deployment contract for runtime secrets.
func readSecretFile(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("the secret file path is empty")
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("cannot read the secret file %s: %w", path, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("the secret file %s is a folder", path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("the secret file %s has mode %04o; make it private with chmod 600", path, info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("cannot read the secret file %s: %w", path, err)
	}
	value := strings.TrimSpace(string(data))
	if value == "" {
		return "", fmt.Errorf("the secret file %s is empty", path)
	}
	return value, nil
}
