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
	"os"
	"path/filepath"
	"strings"

	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/web"
)

// commandAudit runs `mongoscoop audit verify`. It checks the hash chain,
// checkpoints and head of the local activity log and exits non-zero with the
// first bad entry when anything was changed.
func commandAudit(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("unknown audit command; try: mongoscoop audit verify")
	}
	switch args[0] {
	case "verify":
		return commandAuditVerify(args[1:])
	default:
		return fmt.Errorf("unknown audit command %q; try: mongoscoop audit verify", args[0])
	}
}

func commandAuditVerify(args []string) error {
	flags := flag.NewFlagSet("audit verify", flag.ContinueOnError)
	configPath := flags.String("config", "", "config file; its folder holds audit.json")
	filePath := flags.String("file", "", "path to audit.json (default: beside the config)")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	path := strings.TrimSpace(*filePath)
	if path == "" {
		home := strings.TrimSpace(os.Getenv("MONGOSCOOP_HOME"))
		switch {
		case home != "":
			path = filepath.Join(home, "audit.json")
		case strings.TrimSpace(*configPath) != "":
			path = filepath.Join(filepath.Dir(*configPath), "audit.json")
		default:
			dir, err := config.Dir()
			if err != nil {
				return err
			}
			path = filepath.Join(dir, "audit.json")
		}
	}
	result := web.VerifyAuditFile(path)
	if result.OK {
		if result.Entries == 0 {
			fmt.Printf("audit chain OK: the activity log is empty (%s)\n", path)
			return nil
		}
		fmt.Printf("audit chain OK: %d entries, seq %d to %d (%s)\n", result.Entries, result.FirstSeq, result.LastSeq, path)
		return nil
	}
	if result.BadSeq > 0 {
		fmt.Fprintf(os.Stderr, "audit chain FAILED at seq %d (entry %d): %s\n", result.BadSeq, result.BadIndex, result.Problem)
	} else {
		fmt.Fprintf(os.Stderr, "audit chain FAILED: %s\n", result.Problem)
	}
	return fmt.Errorf("audit verification failed")
}
