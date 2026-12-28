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

package config

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// LoadData parses a config document that is already in memory, such as a
// decrypted backup. It does not fall back to another backup file.
func LoadData(data []byte, path string) (*Config, error) {
	return parseConfig(data, path)
}

// parseConfig reads one config document. A document that is not a JSON object,
// does not parse, or does not open its sealed values is corrupt.
func parseConfig(data []byte, path string) (*Config, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("the file is not a JSON object")
	}
	cfg := Default()
	cfg.path = path
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("the file is not valid JSON: %w", err)
	}
	cfg.path = path
	if err := cfg.unseal(); err != nil {
		return nil, err
	}
	cfg.normalize()
	return cfg, nil
}

// recoverConfig keeps a corrupt config as config.json.broken, restores the
// newest readable backup and writes an audit entry. If no backup can be read,
// it stops with a clear error instead of starting with an empty config.
func recoverConfig(path string, broken []byte, cause error) (*Config, error) {
	dir := filepath.Dir(path)
	backupDir := filepath.Join(dir, "backups")
	brokenPath := path + ".broken"
	if err := writeFile0600(brokenPath, broken); err != nil {
		return nil, fmt.Errorf("%s is corrupt (%w) and the broken file cannot be kept at %s: %w", path, cause, brokenPath, err)
	}
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s is corrupt (%w) and no backup exists in %s; restore a backup or fix the file (the broken file is kept at %s)", path, cause, backupDir, brokenPath)
		}
		return nil, fmt.Errorf("%s is corrupt (%w) and the backups folder cannot be read: %w", path, cause, err)
	}
	type candidate struct {
		name string
		mod  time.Time
	}
	candidates := []candidate{}
	for _, entry := range entries {
		if entry.IsDir() || !validBackupFile(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		candidates = append(candidates, candidate{name: entry.Name(), mod: info.ModTime()})
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].mod.Equal(candidates[j].mod) {
			return candidates[i].name > candidates[j].name
		}
		return candidates[i].mod.After(candidates[j].mod)
	})

	var lastErr error
	for _, item := range candidates {
		backupPath := filepath.Join(backupDir, item.name)
		backupData, err := os.ReadFile(backupPath)
		if err != nil {
			lastErr = err
			continue
		}
		cfg, err := parseConfig(backupData, backupPath)
		if err != nil {
			lastErr = err
			continue
		}
		cfg.SetPath(path)
		if err := cfg.Save(); err != nil {
			return nil, fmt.Errorf("%s is corrupt (%w) and the backup %s could not be restored: %w", path, cause, item.name, err)
		}
		appendAuditRecovery(dir, item.name)
		return cfg, nil
	}
	if lastErr != nil {
		return nil, fmt.Errorf("%s is corrupt (%w) and no backup in %s could be restored (last error: %w); the broken file is kept at %s", path, cause, backupDir, lastErr, brokenPath)
	}
	return nil, fmt.Errorf("%s is corrupt (%w) and no backup exists in %s; the broken file is kept at %s", path, cause, backupDir, brokenPath)
}

func validBackupFile(name string) bool {
	if filepath.Base(name) != name || !strings.HasPrefix(name, "config-") || !strings.HasSuffix(name, ".json") {
		return false
	}
	_, err := time.Parse("20060102-150405", strings.TrimSuffix(strings.TrimPrefix(name, "config-"), ".json"))
	return err == nil
}

// recoveryAuditEntry mirrors the audit entry shape in internal/web so a
// config recovery is part of the same tamper-evident chain. Keep the fields
// and tags in sync with auditEntry and auditHashDoc there.
type recoveryAuditEntry struct {
	At       time.Time      `json:"at"`
	Username string         `json:"username"`
	Action   string         `json:"action"`
	Target   string         `json:"target,omitempty"`
	Detail   string         `json:"detail,omitempty"`
	Metadata map[string]any `json:"metadata,omitempty"`
	Seq      uint64         `json:"seq"`
	PrevHash string         `json:"prev_hash"`
	Hash     string         `json:"hash"`
}

type recoveryAuditDoc struct {
	Seq      uint64         `json:"seq"`
	At       string         `json:"at"`
	Username string         `json:"username"`
	Action   string         `json:"action"`
	Target   string         `json:"target,omitempty"`
	Detail   string         `json:"detail,omitempty"`
	Metadata map[string]any `json:"metadata,omitempty"`
	PrevHash string         `json:"prev_hash"`
}

type recoveryCheckpoint struct {
	Seq  uint64 `json:"seq"`
	Hash string `json:"hash"`
}

type recoveryHead struct {
	Seq  uint64 `json:"seq"`
	Hash string `json:"hash"`
	MAC  string `json:"mac"`
}

func recoveryAuditMAC(key []byte, label string, parts ...string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(label))
	for _, part := range parts {
		mac.Write([]byte{0})
		mac.Write([]byte(part))
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func recoveryAuditHash(entry recoveryAuditEntry, key []byte) string {
	doc := recoveryAuditDoc{
		Seq: entry.Seq, At: entry.At.UTC().Format(time.RFC3339Nano),
		Username: entry.Username, Action: entry.Action,
		Target: entry.Target, Detail: entry.Detail,
		Metadata: entry.Metadata, PrevHash: entry.PrevHash,
	}
	data, _ := json.Marshal(doc)
	return recoveryAuditMAC(key, "entry", string(data))
}

func recoveryAuditKey(dir string) ([]byte, error) {
	path := filepath.Join(dir, "audit.key")
	if data, err := os.ReadFile(path); err == nil {
		if key, decErr := hex.DecodeString(strings.TrimSpace(string(data))); decErr == nil && len(key) >= 32 {
			return key[:32], nil
		}
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := writeFile0600(path, []byte(hex.EncodeToString(key)+"\n")); err != nil {
		return nil, err
	}
	return key, nil
}

// appendAuditRecovery records the automatic restore as the next entry in the
// audit chain. It is best-effort: a recovery never fails just because an old
// audit file cannot be read.
func appendAuditRecovery(dir, backupName string) {
	path := filepath.Join(dir, "audit.json")
	key, err := recoveryAuditKey(dir)
	if err != nil {
		return
	}
	entries := []recoveryAuditEntry{}
	if data, err2 := os.ReadFile(path); err2 == nil {
		if json.Unmarshal(data, &entries) != nil {
			entries = []recoveryAuditEntry{}
		}
	}
	legacy := len(entries) > 0
	for _, item := range entries {
		if item.Seq != 0 || item.Hash != "" || item.PrevHash != "" {
			legacy = false
			break
		}
	}
	if legacy {
		seq := uint64(0)
		prev := ""
		for i := len(entries) - 1; i >= 0; i-- {
			seq++
			entries[i].Seq = seq
			entries[i].PrevHash = prev
			entries[i].Hash = recoveryAuditHash(entries[i], key)
			prev = entries[i].Hash
		}
	}
	seq := uint64(1)
	prev := ""
	if len(entries) > 0 {
		seq = entries[0].Seq + 1
		prev = entries[0].Hash
	} else if data, err2 := os.ReadFile(filepath.Join(dir, "audit.checkpoint.json")); err2 == nil {
		var cp recoveryCheckpoint
		if json.Unmarshal(data, &cp) == nil && cp.Seq > 0 {
			seq = cp.Seq + 1
			prev = cp.Hash
		}
	}
	entry := recoveryAuditEntry{
		At: time.Now().UTC(), Username: "system", Action: "config auto-restored",
		Target:   backupName,
		Detail:   fmt.Sprintf("config.json was corrupt; restored latest backup %s; broken file kept as config.json.broken", backupName),
		Metadata: map[string]any{"backup": backupName}, Seq: seq, PrevHash: prev,
	}
	entry.Hash = recoveryAuditHash(entry, key)
	entries = append([]recoveryAuditEntry{entry}, entries...)
	if len(entries) > 1000 {
		entries = entries[:1000]
	}
	if err2 := os.MkdirAll(dir, 0o700); err2 != nil {
		return
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return
	}
	if err := writeFile0600(path, append(data, '\n')); err != nil {
		return
	}
	head := recoveryHead{Seq: entry.Seq, Hash: entry.Hash}
	head.MAC = recoveryAuditMAC(key, "head", strconv.FormatUint(head.Seq, 10), head.Hash)
	if headData, err := json.MarshalIndent(head, "", "  "); err == nil {
		_ = writeFile0600(filepath.Join(dir, "audit.head.json"), append(headData, '\n'))
	}
}

func writeFile0600(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	_ = os.Chmod(path, 0o600)
	return nil
}
