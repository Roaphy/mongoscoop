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

package main

import (
	"strings"
	"testing"

	"github.com/Roaphy/mongoscoop/internal/config"
)

// The page may not open a public address while the first sign-in is still
// admin / admin: that is a door left open until someone walks past it.
func TestPublicAddressNeedsAStoredPassword(t *testing.T) {
	if err := publicBindProblem("127.0.0.1", "", config.Default()); err != nil {
		t.Errorf("loopback with the default login: %v", err)
	}
	if err := publicBindProblem("localhost", "", config.Default()); err != nil {
		t.Errorf("localhost with the default login: %v", err)
	}
	err := publicBindProblem("0.0.0.0", "", config.Default())
	if err == nil {
		t.Fatal("a public address with the default login was allowed")
	}
	if !strings.Contains(err.Error(), "refusing to listen") || !strings.Contains(err.Error(), "mongoscoop passwd") {
		t.Errorf("the error does not say what to do: %v", err)
	}
	if err := publicBindProblem("0.0.0.0", "a-token", config.Default()); err != nil {
		t.Errorf("a token should be enough for a public address: %v", err)
	}

	stored := config.Default()
	stored.PasswordHash = "pbkdf2-sha256$210000$AAAA$AAAA"
	if err := publicBindProblem("0.0.0.0", "", stored); err != nil {
		t.Errorf("a stored password should be enough for a public address: %v", err)
	}
}
