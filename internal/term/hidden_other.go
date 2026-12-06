//go:build !linux

package term

import "errors"

var errNoTerminal = errors.New("terminal echo control is not available on this platform")

func disableEcho(fd int) (func(), error) {
	return nil, errNoTerminal
}
