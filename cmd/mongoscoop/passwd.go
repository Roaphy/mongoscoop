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
		if err == flag.ErrHelp {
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
		if err := auth.Check(first); err != nil {
			return err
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
