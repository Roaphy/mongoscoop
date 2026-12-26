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

package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// auditEntry is one thing an account did that an administrator may want to look
// up later: who, what, when, on what target, with non-secret metadata and its
// place in the tamper-evident chain. Passwords and row values never go in it.
type auditEntry struct {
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

// auditCheckpoint records the newest entry removed by pruning or a clear, so
// verification can still start from a known seq and hash.
type auditCheckpoint struct {
	Seq  uint64    `json:"seq"`
	Hash string    `json:"hash"`
	At   time.Time `json:"at,omitempty"`
	MAC  string    `json:"mac"`
}

// auditHead anchors the newest entry in the local log, so removing the newest
// entry is detectable too.
type auditHead struct {
	Seq  uint64 `json:"seq"`
	Hash string `json:"hash"`
	MAC  string `json:"mac"`
}

// auditLog is an append-only, newest-first list in one JSON file beside the
// config. Every add runs under one mutex: load, hash, write. That keeps
// concurrent actions from producing duplicate sequence numbers.
type auditLog struct {
	path           string
	keyPath        string
	checkpointPath string
	headPath       string
	mu             sync.Mutex
	forward        func(auditEntry)
}

func newAuditLog(path string) *auditLog {
	a := &auditLog{path: path}
	a.initPaths()
	return a
}

// initPaths fills the companion file paths for an auditLog built with only
// its main path, so tests and older callers keep working.
func (a *auditLog) initPaths() {
	dir := filepath.Dir(a.path)
	if a.keyPath == "" {
		a.keyPath = filepath.Join(dir, "audit.key")
	}
	if a.checkpointPath == "" {
		a.checkpointPath = filepath.Join(dir, "audit.checkpoint.json")
	}
	if a.headPath == "" {
		a.headPath = filepath.Join(dir, "audit.head.json")
	}
}

// auditCap is the most entries kept, whatever the day setting says.
const auditCap = 1000

// auditHashDoc is the canonical document that is signed for one entry. Keep
// this shape in sync with appendAuditRecovery in internal/config/recovery.go.
type auditHashDoc struct {
	Seq      uint64         `json:"seq"`
	At       string         `json:"at"`
	Username string         `json:"username"`
	Action   string         `json:"action"`
	Target   string         `json:"target,omitempty"`
	Detail   string         `json:"detail,omitempty"`
	Metadata map[string]any `json:"metadata,omitempty"`
	PrevHash string         `json:"prev_hash"`
}

func auditMAC(key []byte, label string, parts ...string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(label))
	for _, part := range parts {
		mac.Write([]byte{0})
		mac.Write([]byte(part))
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func auditEntryHash(entry auditEntry, key []byte) string {
	doc := auditHashDoc{
		Seq: entry.Seq, At: entry.At.UTC().Format(time.RFC3339Nano),
		Username: entry.Username, Action: entry.Action,
		Target: entry.Target, Detail: entry.Detail,
		Metadata: entry.Metadata, PrevHash: entry.PrevHash,
	}
	data, _ := json.Marshal(doc)
	return auditMAC(key, "entry", string(data))
}

func checkpointMAC(cp auditCheckpoint, key []byte) string {
	return auditMAC(key, "checkpoint", strconv.FormatUint(cp.Seq, 10), cp.Hash, cp.At.UTC().Format(time.RFC3339Nano))
}

func headMAC(head auditHead, key []byte) string {
	return auditMAC(key, "head", strconv.FormatUint(head.Seq, 10), head.Hash)
}

func readAuditKey(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("audit key was not found at %s", path)
		}
		return nil, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(key) < 32 {
		return nil, fmt.Errorf("audit key at %s is damaged", path)
	}
	return key[:32], nil
}

// loadOrCreateAuditKey reads audit.key or writes a new random 32-byte key with
// mode 0600. The key is deliberately kept outside config backups.
func loadOrCreateAuditKey(path string) ([]byte, error) {
	key, err := readAuditKey(path)
	if err == nil {
		return key, nil
	}
	if _, statErr := os.Stat(path); statErr == nil {
		return nil, err
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := writeAtomic(path, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

// add appends one entry to the chain and queues it for forwarding when
// forwarding is enabled. Forwarding never blocks the caller.
func (a *auditLog) add(entry auditEntry) error {
	a.mu.Lock()
	a.initPaths()
	key, err := loadOrCreateAuditKey(a.keyPath)
	if err != nil {
		a.mu.Unlock()
		return fmt.Errorf("cannot open the audit key: %w", err)
	}
	entries, err := a.loadEntriesLocked(key)
	if err != nil {
		a.mu.Unlock()
		return fmt.Errorf("cannot read the activity log: %w", err)
	}
	prevHash := ""
	var nextSeq uint64 = 1
	if len(entries) > 0 {
		prevHash = entries[0].Hash
		nextSeq = entries[0].Seq + 1
	} else if cp, err := a.readCheckpointLocked(); err == nil && cp != nil {
		prevHash = cp.Hash
		nextSeq = cp.Seq + 1
	}
	if entry.At.IsZero() {
		entry.At = time.Now()
	}
	entry.At = entry.At.UTC()
	if strings.TrimSpace(entry.Target) == "" {
		entry.Target = entry.Detail
	}
	entry.Seq = nextSeq
	entry.PrevHash = prevHash
	entry.Hash = auditEntryHash(entry, key)
	entries = append([]auditEntry{entry}, entries...)
	if len(entries) > auditCap {
		droppedTop := entries[auditCap]
		if cp := a.makeCheckpoint(droppedTop, key); cp != nil {
			if err := a.writeCheckpointLocked(*cp); err != nil {
				a.mu.Unlock()
				return fmt.Errorf("cannot write the audit checkpoint: %w", err)
			}
		}
		entries = entries[:auditCap]
	}
	if err := a.saveLocked(entries); err != nil {
		a.mu.Unlock()
		return fmt.Errorf("cannot write the activity log: %w", err)
	}
	if err := a.writeHeadLocked(auditHead{Seq: entry.Seq, Hash: entry.Hash}, key); err != nil {
		a.mu.Unlock()
		return fmt.Errorf("cannot write the audit head: %w", err)
	}
	forward := a.forward
	a.mu.Unlock()
	if forward != nil {
		forward(entry)
	}
	return nil
}

func (a *auditLog) makeCheckpoint(entry auditEntry, key []byte) *auditCheckpoint {
	cp := auditCheckpoint{Seq: entry.Seq, Hash: entry.Hash, At: entry.At.UTC()}
	cp.MAC = checkpointMAC(cp, key)
	return &cp
}

// entries lists the log newest first and drops what is older than days. A
// setting of 0 keeps everything. Dropped entries leave a signed checkpoint so
// verification continues to pass from the first kept entry.
func (a *auditLog) entries(days int) []auditEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.initPaths()
	key, err := loadOrCreateAuditKey(a.keyPath)
	if err != nil {
		return []auditEntry{}
	}
	entries, err := a.loadEntriesLocked(key)
	if err != nil {
		return []auditEntry{}
	}
	if days <= 0 {
		return entries
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -days)
	kept := make([]auditEntry, 0, len(entries))
	for _, entry := range entries {
		if !entry.At.Before(cutoff) {
			kept = append(kept, entry)
		}
	}
	if len(kept) != len(entries) {
		droppedTop := entries[len(kept)]
		if cp := a.makeCheckpoint(droppedTop, key); cp != nil {
			_ = a.writeCheckpointLocked(*cp)
		}
		if err := a.saveLocked(kept); err != nil {
			return kept
		}
		if len(kept) == 0 {
			_ = a.writeHeadLocked(auditHead{Seq: droppedTop.Seq, Hash: droppedTop.Hash}, key)
		}
	}
	return kept
}

// clear removes every entry after writing a checkpoint of the newest one. The
// caller audits the clear as the next tombstone entry.
func (a *auditLog) clear() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.initPaths()
	key, err := loadOrCreateAuditKey(a.keyPath)
	if err != nil {
		return err
	}
	entries, err := a.loadEntriesLocked(key)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		if cp := a.makeCheckpoint(entries[0], key); cp != nil {
			if err := a.writeCheckpointLocked(*cp); err != nil {
				return err
			}
		}
	}
	return a.saveLocked([]auditEntry{})
}

// loadEntriesLocked reads audit.json and migrates a pre-chain file (all
// entries without seq/hash) once. A mixed file is left alone so verification
// reports the tampered or damaged entry instead of hiding it.
func (a *auditLog) loadEntriesLocked(key []byte) ([]auditEntry, error) {
	entries, err := a.readEntriesFile()
	if err != nil || len(entries) == 0 {
		return entries, err
	}
	legacy := true
	for _, entry := range entries {
		if entry.Seq != 0 || entry.Hash != "" || entry.PrevHash != "" {
			legacy = false
			break
		}
	}
	if !legacy {
		return entries, nil
	}
	seq := uint64(0)
	prev := ""
	if cp, err := a.readCheckpointLocked(); err == nil && cp != nil {
		seq = cp.Seq
		prev = cp.Hash
	}
	for i := len(entries) - 1; i >= 0; i-- {
		seq++
		if entries[i].At.IsZero() {
			entries[i].At = time.Now().UTC()
		}
		entries[i].Seq = seq
		entries[i].PrevHash = prev
		entries[i].Hash = auditEntryHash(entries[i], key)
		prev = entries[i].Hash
	}
	return entries, nil
}

func (a *auditLog) readEntriesFile() ([]auditEntry, error) {
	data, err := os.ReadFile(a.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []auditEntry{}, nil
		}
		return nil, err
	}
	var entries []auditEntry
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	if entries == nil {
		entries = []auditEntry{}
	}
	return entries, nil
}

func (a *auditLog) saveLocked(entries []auditEntry) error {
	if err := os.MkdirAll(filepath.Dir(a.path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(a.path, append(data, '\n'), 0o600)
}

func (a *auditLog) readCheckpointLocked() (*auditCheckpoint, error) {
	data, err := os.ReadFile(a.checkpointPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var cp auditCheckpoint
	if err := json.Unmarshal(data, &cp); err != nil {
		return nil, fmt.Errorf("the audit checkpoint is not valid JSON: %w", err)
	}
	return &cp, nil
}

func (a *auditLog) writeCheckpointLocked(cp auditCheckpoint) error {
	data, err := json.MarshalIndent(cp, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(a.checkpointPath, append(data, '\n'), 0o600)
}

func (a *auditLog) writeHeadLocked(head auditHead, key []byte) error {
	head.MAC = headMAC(head, key)
	data, err := json.MarshalIndent(head, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(a.headPath, append(data, '\n'), 0o600)
}

// AuditVerifyResult is the outcome of mongoscoop audit verify and of the
// chain status shown on the Activity page.
type AuditVerifyResult struct {
	OK         bool             `json:"ok"`
	Entries    int              `json:"entries"`
	FirstSeq   uint64           `json:"first_seq,omitempty"`
	LastSeq    uint64           `json:"last_seq,omitempty"`
	Problem    string           `json:"problem,omitempty"`
	BadIndex   int              `json:"bad_index,omitempty"`
	BadSeq     uint64           `json:"bad_seq,omitempty"`
	Checkpoint *auditCheckpoint `json:"checkpoint,omitempty"`
	Head       *auditHead       `json:"head,omitempty"`
}

// VerifyAuditFile checks the chain, checkpoints and head beside auditPath. It
// returns the first bad entry in the result, never a secret or row value.
func VerifyAuditFile(auditPath string) AuditVerifyResult {
	result := AuditVerifyResult{}
	entries, err := os.ReadFile(auditPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			result.OK = true
			return result
		}
		result.Problem = "cannot read the activity log: " + err.Error()
		return result
	}
	log := newAuditLog(auditPath)
	var list []auditEntry
	if err := json.Unmarshal(entries, &list); err != nil {
		result.Problem = "the activity log is not valid JSON: " + err.Error()
		return result
	}
	result.Entries = len(list)
	if len(list) == 0 {
		if err := verifyEmptyAudit(log); err != nil {
			result.Problem = err.Error()
			return result
		}
		result.OK = true
		return result
	}
	key, err := readAuditKey(log.keyPath)
	if err != nil {
		result.Problem = err.Error()
		return result
	}
	var cp *auditCheckpoint
	if raw, err := os.ReadFile(log.checkpointPath); err == nil {
		var parsed auditCheckpoint
		if err := json.Unmarshal(raw, &parsed); err != nil {
			result.Problem = "the audit checkpoint is not valid JSON: " + err.Error()
			return result
		}
		if !hmac.Equal([]byte(parsed.MAC), []byte(checkpointMAC(parsed, key))) {
			result.Problem = "the audit checkpoint signature is wrong (the file was changed or the audit key changed)"
			return result
		}
		cp = &parsed
		result.Checkpoint = cp
	} else if !errors.Is(err, os.ErrNotExist) {
		result.Problem = "cannot read the audit checkpoint: " + err.Error()
		return result
	}
	var head *auditHead
	if raw, err := os.ReadFile(log.headPath); err == nil {
		var parsed auditHead
		if err := json.Unmarshal(raw, &parsed); err != nil {
			result.Problem = "the audit head is not valid JSON: " + err.Error()
			return result
		}
		if !hmac.Equal([]byte(parsed.MAC), []byte(headMAC(parsed, key))) {
			result.Problem = "the audit head signature is wrong (the file was changed or the audit key changed)"
			return result
		}
		head = &parsed
		result.Head = head
	} else if !errors.Is(err, os.ErrNotExist) {
		result.Problem = "cannot read the audit head: " + err.Error()
		return result
	}

	expectedSeq := uint64(1)
	expectedPrev := ""
	if cp != nil {
		expectedSeq = cp.Seq + 1
		expectedPrev = cp.Hash
	}
	for i := len(list) - 1; i >= 0; i-- {
		entry := list[i]
		if expectedSeq == 1 && i == len(list)-1 && cp == nil {
			result.FirstSeq = entry.Seq
		}
		if entry.Seq != expectedSeq {
			result.Problem = fmt.Sprintf("entry %d (seq %d, %q) has sequence %d; expected %d", i, entry.Seq, entry.Action, entry.Seq, expectedSeq)
			result.BadIndex = i
			result.BadSeq = entry.Seq
			return result
		}
		if entry.PrevHash != expectedPrev {
			result.Problem = fmt.Sprintf("entry %d (seq %d, %q) does not chain to the previous entry", i, entry.Seq, entry.Action)
			result.BadIndex = i
			result.BadSeq = entry.Seq
			return result
		}
		if !hmac.Equal([]byte(entry.Hash), []byte(auditEntryHash(entry, key))) {
			result.Problem = fmt.Sprintf("entry %d (seq %d, %q) has an invalid hash (the entry or the audit key was changed)", i, entry.Seq, entry.Action)
			result.BadIndex = i
			result.BadSeq = entry.Seq
			return result
		}
		expectedSeq++
		expectedPrev = entry.Hash
	}
	result.FirstSeq = list[len(list)-1].Seq
	result.LastSeq = list[0].Seq
	if head != nil {
		newest := list[0]
		if head.Seq != newest.Seq || head.Hash != newest.Hash {
			result.Problem = fmt.Sprintf("the newest entry (seq %d) does not match the audit head (seq %d); entries were removed", newest.Seq, head.Seq)
			result.BadIndex = 0
			result.BadSeq = newest.Seq
			return result
		}
	}
	result.OK = true
	return result
}

func verifyEmptyAudit(log *auditLog) error {
	raw, err := os.ReadFile(log.checkpointPath)
	cpExists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("cannot read the audit checkpoint: %w", err)
	}
	headRaw, headErr := os.ReadFile(log.headPath)
	headExists := headErr == nil
	if headErr != nil && !errors.Is(headErr, os.ErrNotExist) {
		return fmt.Errorf("cannot read the audit head: %w", headErr)
	}
	if !cpExists && !headExists {
		return nil
	}
	key, err := readAuditKey(log.keyPath)
	if err != nil {
		return err
	}
	var cp *auditCheckpoint
	if cpExists {
		var parsed auditCheckpoint
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return errors.New("the audit checkpoint is not valid JSON")
		}
		if !hmac.Equal([]byte(parsed.MAC), []byte(checkpointMAC(parsed, key))) {
			return errors.New("the audit checkpoint signature is wrong (the file was changed or the audit key changed)")
		}
		cp = &parsed
	}
	if headExists {
		var parsed auditHead
		if err := json.Unmarshal(headRaw, &parsed); err != nil {
			return errors.New("the audit head is not valid JSON")
		}
		if !hmac.Equal([]byte(parsed.MAC), []byte(headMAC(parsed, key))) {
			return errors.New("the audit head signature is wrong (the file was changed or the audit key changed)")
		}
		if cp == nil || parsed.Seq != cp.Seq || parsed.Hash != cp.Hash {
			return errors.New("the audit log is empty but the head names an entry that is missing")
		}
	}
	return nil
}

// auditChainStatus returns verification for the live log, used by the Activity
// page for administrators.
func (a *auditLog) chainStatus() AuditVerifyResult {
	if a == nil {
		return AuditVerifyResult{Problem: "the activity log is not initialized"}
	}
	return VerifyAuditFile(a.path)
}

// appendAuditLogFailure is a small hook so a write failure is never silent.
func logAuditFailure(err error) {
	if err != nil {
		log.Printf("audit: %v", err)
	}
}
