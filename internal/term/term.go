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

// Package term reads a password from the terminal without echoing it where the
// platform supports it, and reads plainly from a pipe so `--stdin` works.
package term

import (
	"fmt"
	"io"
	"os"
)

// ReadPassword writes prompt and reads one line from stdin with echo off.
// When stdin is not a terminal (a pipe, a test), the line is read normally.
func ReadPassword(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	restore, err := disableEcho(int(os.Stdin.Fd()))
	if err != nil {
		line, readErr := ReadLine()
		fmt.Fprintln(os.Stderr)
		return line, readErr
	}
	defer restore()
	line, readErr := ReadLine()
	fmt.Fprintln(os.Stderr)
	return line, readErr
}

// ReadLine reads one line from stdin and strips the line ending. It reads one
// byte at a time so it never consumes the line after the password.
func ReadLine() (string, error) {
	var out []byte
	buf := make([]byte, 1)
	for {
		n, err := os.Stdin.Read(buf)
		if n > 0 {
			switch buf[0] {
			case '\n':
				return string(out), nil
			case '\r':
				// ignore, so a CRLF pipe works too
			default:
				out = append(out, buf[0])
			}
		}
		if err != nil {
			if err == io.EOF {
				return string(out), nil
			}
			return string(out), err
		}
	}
}
