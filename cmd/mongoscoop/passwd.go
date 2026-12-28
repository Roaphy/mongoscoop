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
	"errors"
	"flag"
	"fmt"

	"github.com/Roaphy/mongoscoop/internal/auth"
	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/term"
)

// commandPasswd sets the login password once, as a salted hash in the config,
// so a non-loopback bind never needs a plaintext token in the service unit.
func commandPasswd(args []string) error {
	flags := flag.NewFlagSet("passwd", flag.ContinueOnError)
	configPath := flags.String("config", "", "config file")
	fromStdin := flags.Bool("stdin", false, "read the new password from stdin")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	var password string
	if *fromStdin {
		line, err := term.ReadLine()
		if err != nil {
			return fmt.Errorf("cannot read the password: %w", err)
		}
		password = line
	} else {
		first, err := term.ReadPassword("New login password: ")
		if err != nil {
			return fmt.Errorf("cannot read the password: %w", err)
		}
		if err2 := auth.Check(first); err2 != nil {
			return err2
		}
		second, err := term.ReadPassword("Repeat the password: ")
		if err != nil {
			return fmt.Errorf("cannot read the password: %w", err)
		}
		if first != second {
			return errors.New("the two passwords do not match")
		}
		password = first
	}
	if err := auth.Check(password); err != nil {
		return err
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	hash, err := auth.Hash(password)
	if err != nil {
		return err
	}
	cfg.PasswordHash = hash
	// Keep the administrator account in step: since 1.2 the page signs in
	// against accounts, and this command sets the administrator's password.
	if admin, ok := cfg.FindUser(config.DefaultUsername); ok {
		admin.PasswordHash = hash
		admin.MustChange = false
		cfg.PutUser(admin)
	}
	if err := cfg.Save(); err != nil {
		return err
	}

	fmt.Printf("login password saved (hashed) in %s\n", cfg.Path())
	fmt.Println("restart the service for it to take effect: sudo systemctl restart mongoscoop")
	return nil
}
