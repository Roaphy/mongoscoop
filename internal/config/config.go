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

// Package config holds everything mongoscoop remembers between runs: saved
// connections, saved scripts and the few settings there are.
//
// It is one JSON file, mode 0600, because it holds database passwords. Point
// MONGOSCOOP_HOME at a directory to move it (the RPM's service does).
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"

	"github.com/Roaphy/mongoscoop/internal/sshtunnel"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Version is what `mongoscoop --version` prints for a plain `go build`. The RPM
// spec is the source of truth for released builds, and the release build passes
// its own value in.
const Version = "3.2.2"

const (
	DefaultMongoshBin        = "mongosh"
	DefaultTimeoutSeconds    = 300
	DefaultMaxTimeoutSeconds = 3600
	DefaultBind              = "127.0.0.1"
	DefaultPort              = 8787
	DefaultOpsAddr           = "127.0.0.1:9091"

	// DefaultIdleMinutes signs a browser out after this long without a request.
	DefaultIdleMinutes = 5

	// DefaultKeepDays is how long the run history and its CSVs are kept.
	DefaultKeepDays = 30

	// DefaultKeepRuns is how many finished runs the history holds.
	DefaultKeepRuns = 25

	// DefaultPreviewRows is how many rows the page shows under a run.
	DefaultPreviewRows = 200

	// DefaultSigninAttempts is how many failed sign-ins one address may make in
	// the lock window (DefaultSigninLockMinutes minutes).
	DefaultSigninAttempts = 10

	// DefaultSigninLockMinutes is how long an account and the computer that
	// tried it stay locked after too many failed sign-ins. The counter is a
	// sliding window of this length, so it is also when a try stops counting.
	DefaultSigninLockMinutes = 15

	// DefaultExplainThreshold is the documents-examined count above which a
	// query plan check warns. 0 turns the count warning off.
	DefaultExplainThreshold = 100000

	// MaxExplainThreshold is the largest plan warning count an administrator
	// may set.
	MaxExplainThreshold = 10000000

	// DefaultAuditDays is how long the audit log is kept.
	DefaultAuditDays = 30

	// DefaultMaxRows refuses a run bigger than this. A CSV of a million rows is
	// about 100 MB, which one query should not put on the disk by accident.
	DefaultMaxRows = 1000000

	// DefaultMaxWorkers is how many queries may run at once. One keeps the old
	// safe load on a small reporting server.
	DefaultMaxWorkers = 1

	// DefaultQueueLimit is how many extra queries may wait for a worker.
	DefaultQueueLimit = 4

	// DefaultMaxQueueWaitSeconds is how long a query may wait in the queue
	// before it is refused. The run time limit starts only when it runs.
	DefaultMaxQueueWaitSeconds = 60

	// DefaultMaxPerUser is how many queued and running jobs one account may
	// hold at once, so one person cannot fill the queue.
	DefaultMaxPerUser = 1

	// WeekStartMonday, WeekStartSunday and WeekStartSaturday are the days
	// MongoDB $dateTrunc accepts for startOfWeek in UTC week buckets.
	WeekStartMonday   = "monday"
	WeekStartSunday   = "sunday"
	WeekStartSaturday = "saturday"

	// DefaultWeekStart keeps the old Monday boundary for existing configs.
	DefaultWeekStart = WeekStartMonday

	// DefaultSupportURL is the destination of the Support link on the sign-in
	// page footer. It opens the Support section of the project README.
	DefaultSupportURL = "https://github.com/Roaphy/mongoscoop#support"
)

// DefaultUsername is the built-in administrator's name.
const DefaultUsername = "admin"

// DefaultGroup is the group an account joins when it is created without one,
// so "share with my group" always has a group to share with.
const DefaultGroup = "public"

// The two kinds of account: an administrator runs the server, a standard user
// only runs what was given to them.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// Who a finished run is shared with. Private is the default: its owner and the
// administrators, nobody else.
const (
	SharePrivate = "private"
	ShareGroup   = "group"
	SharePublic  = "public"
)

// MaxConnectionName is the longest data source name the page holds. A
// short label is enough here; the server, database, and login already have
// their own columns, so a whole connection string as a name is not needed.
const MaxConnectionName = 25

// Connection is one MongoDB server plus the login to use on it.
type Connection struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         string `json:"port"`
	Database     string `json:"database"`
	AuthDatabase string `json:"auth_database"`
	Username     string `json:"username"`
	Password     string `json:"password,omitempty"`
	Options      string `json:"options"`

	// PasswordEnc and URIEnc hold Password and URIString sealed with the key
	// beside the config, so a saved file never carries a password in clear
	// text. Save writes them and leaves the plain keys out; Load opens them.
	PasswordEnc string `json:"password_enc,omitempty"`
	URIEnc      string `json:"uri_enc,omitempty"`

	// RetryDisabled turns off automatic retries for transient failures on this
	// data source, even when the run asks for retries.
	RetryDisabled bool `json:"retry_disabled,omitempty"`

	// ReadOnly stops every write from this connection, even when the login
	// itself may write. The runner puts a guard in front of each script.
	// Writing is not supported for now, so normalize turns it on for every
	// connection: an old file, a hand-edited file, and a saved form all load
	// as read-only. The key stays in the file, so a later version can bring
	// the switch back without a migration.
	ReadOnly bool `json:"read_only,omitempty"`

	// Groups are the groups this connection is for: every account in one of them
	// may use it. No group keeps it to the administrators.
	Groups []string `json:"groups,omitempty"`

	// Group is the older single-group key; it is read into Groups once.
	Group string `json:"group,omitempty"`

	// Owner is the key an older version used to give a connection to one person.
	// It is read once into Group and then dropped from the file.
	Owner string `json:"owner,omitempty"`

	// URIString is a whole connection string someone pasted (mongodb:// or
	// mongodb+srv://), used instead of the fields above. It carries the
	// password, so it is never sent back to the browser.
	URIString string `json:"uri,omitempty"`

	// SSH jump host settings are optional. A non-empty SSHHost turns the tunnel
	// on for this data source; every operation then runs through the loopback
	// SOCKS5 proxy. The password and passphrase are sealed in the file and
	// never sent to the browser; the other fields are safe to show.
	SSHHost          string `json:"ssh_host,omitempty"`
	SSHPort          string `json:"ssh_port,omitempty"`
	SSHUser          string `json:"ssh_user,omitempty"`
	SSHAuth          string `json:"ssh_auth,omitempty"`
	SSHPassword      string `json:"ssh_password,omitempty"`
	SSHPassphrase    string `json:"ssh_passphrase,omitempty"`
	SSHPasswordEnc   string `json:"ssh_password_enc,omitempty"`
	SSHPassphraseEnc string `json:"ssh_passphrase_enc,omitempty"`
	SSHKeyPath       string `json:"ssh_key_path,omitempty"`
	SSHKnownHosts    string `json:"ssh_known_hosts,omitempty"`
	SSHFingerprint   string `json:"ssh_fingerprint,omitempty"`
}

// Script is a saved query someone can pick in the UI by name.
type Script struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`

	// Owner is the username that saved the script. Empty means it came from a
	// release before accounts existed, so only an administrator sees it.
	Owner string `json:"owner,omitempty"`

	// Visibility is who may open the script: private (its owner and the
	// administrators), group (the owner's group too) or public (anyone signed
	// in). Group is the owner's group as it was when the script was shared.
	Visibility string `json:"visibility,omitempty"`
	Group      string `json:"group,omitempty"`

	// Plan is the structured Shape search or summary descriptor this script
	// came from. It is optional: free-form scripts have none, and the page can
	// check the query plan later only when it is present.
	Plan json.RawMessage `json:"plan_descriptor,omitempty"`
}

// User is one account that can sign in to the page.
type User struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"password_hash,omitempty"`
	Role         string `json:"role"`

	// Groups are the groups this account belongs to. An account can be in more
	// than one, and it is in at least one: "public" unless an administrator
	// picks others.
	Groups []string `json:"groups,omitempty"`

	// Group is the older single-group key. It is read into Groups once and then
	// dropped from the file.
	Group string `json:"group,omitempty"`

	// MustChange marks a password an administrator handed out: the page asks
	// for a new one before the account can be used.
	MustChange bool `json:"must_change_password,omitempty"`

	// Disabled stops this account from signing in. It is the absence that
	// means active: an old file has no such key, and such an account loads
	// active, so the default needs no migration and no save turns an
	// account off by accident.
	Disabled  bool      `json:"disabled,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// ExportsConfig holds export-path switches. Streaming is off by default in
// the first release; the old in-memory path stays available as the kill switch.
type ExportsConfig struct {
	Streaming bool `json:"streaming"`
}

// Config is the whole state file.
type Config struct {
	Version           int           `json:"version"`
	Exports           ExportsConfig `json:"exports,omitempty"`
	MongoshBin        string        `json:"mongosh_bin"`
	TimeoutSeconds    int           `json:"timeout_seconds"`
	MaxTimeoutSeconds int           `json:"max_timeout_seconds"`

	// RetryDisabled turns off automatic retries for transient failures on every
	// data source. The default (false) keeps retries on. An administrator sets
	// it in Settings; a data source can turn retries off on its own.
	RetryDisabled bool `json:"retry_disabled,omitempty"`

	Connections []Connection `json:"connections"`
	Scripts     []Script     `json:"scripts"`
	Users       []User       `json:"users,omitempty"`

	// Bind and Port are where the browser UI listens. They live here so a
	// packaged install is moved to 0.0.0.0 or another port by editing this file
	// and restarting the service, not by editing the systemd unit. The command
	// line still wins when --bind or --port is given.
	Bind string `json:"bind"`
	Port int    `json:"port"`

	// TLSCert and TLSKey are PEM certificate and private-key paths for the
	// browser UI. Both set enables HTTPS without a proxy; both empty keeps
	// plain HTTP. --tls requires both to be set at startup.
	TLSCert string `json:"tls_cert,omitempty"`
	TLSKey  string `json:"tls_key,omitempty"`

	// OpsAddr is where the loopback-only operations listener answers /healthz,
	// /readyz and /metrics. It must be a loopback host and port.
	OpsAddr string `json:"ops_addr"`

	// PasswordHash is the login password as a salted PBKDF2-SHA256 hash, set
	// with `mongoscoop passwd`. It is never sent to the browser.
	PasswordHash string `json:"password_hash,omitempty"`

	// IdleMinutes signs a browser out after this many minutes without a request,
	// so an unattended screen does not stay open. 0 turns it off.
	IdleMinutes int `json:"idle_minutes"`

	// KeepDays drops run history older than this many days, CSVs included. 0
	// keeps everything.
	KeepDays int `json:"keep_days"`

	// KeepRuns is how many finished runs the history holds; the oldest goes when
	// a new one arrives.
	KeepRuns int `json:"keep_runs"`

	// PreviewRows is how many rows the page shows under a finished run. The CSV
	// keeps every row either way.
	PreviewRows int `json:"preview_rows"`

	// SigninAttempts is how many failed sign-ins one address may make in the
	// lock window before it has to wait. 0 turns the limit off.
	SigninAttempts int `json:"signin_attempts"`

	// SigninLockMinutes is how many minutes the lock lasts. Failed tries count
	// only inside this window, so the lock opens by itself when the oldest try
	// that reached the limit leaves it. 0 falls back to the default. It is
	// separate from SigninAttempts: a lock can be long or short on its own.
	SigninLockMinutes int `json:"signin_lock_minutes"`

	// AuditDays is how long the audit log is kept. 0 keeps everything.
	AuditDays int `json:"audit_days"`

	// Audit forwarding is off by default. A syslog target uses TCP (or TLS
	// when AuditSyslogTLS is set); a webhook URL is sealed on disk like a data
	// source password. Plain HTTP needs the explicit AuditWebhookAllowHTTP
	// opt-in.
	AuditForwardEnabled   bool   `json:"audit_forward_enabled,omitempty"`
	AuditSyslogAddr       string `json:"audit_syslog_addr,omitempty"`
	AuditSyslogTLS        bool   `json:"audit_syslog_tls,omitempty"`
	AuditSyslogCAFile     string `json:"audit_syslog_ca_file,omitempty"`
	AuditSyslogCertFile   string `json:"audit_syslog_cert_file,omitempty"`
	AuditSyslogKeyFile    string `json:"audit_syslog_key_file,omitempty"`
	AuditWebhookURL       string `json:"audit_webhook_url,omitempty"`
	AuditWebhookURLEnc    string `json:"audit_webhook_url_enc,omitempty"`
	AuditWebhookSecret    string `json:"audit_webhook_secret,omitempty"`
	AuditWebhookSecretEnc string `json:"audit_webhook_secret_enc,omitempty"`
	AuditWebhookAllowHTTP bool   `json:"audit_webhook_allow_http,omitempty"`

	// MaxRows refuses a run with more rows than this. 0 means no limit.
	MaxRows int `json:"max_rows"`

	// MaxWorkers is how many jobs may run at the same time.
	MaxWorkers int `json:"max_workers"`

	// QueueLimit is how many extra jobs may wait for a worker.
	QueueLimit int `json:"queue_limit"`

	// MaxQueueWaitSeconds is how long a job may wait in the queue.
	MaxQueueWaitSeconds int `json:"max_queue_wait_seconds"`

	// MaxPerUser is how many queued and running jobs one account may hold.
	MaxPerUser int `json:"max_per_user"`

	// CompanyName is the organisation that runs this server. It is shown beside
	// "Mongo Scoop" in the top bar, in the browser tab and on the sign-in page.
	// Empty means it shows nothing.
	CompanyName string `json:"company_name"`

	// HelpEmail is the address the sign-in page points at for help. Empty means
	// it shows nothing.
	HelpEmail string `json:"help_email"`

	// SupportURL is the destination of the Support link in the sign-in page
	// footer. Empty falls back to DefaultSupportURL. Set disable_external_links
	// to true in air-gapped builds to hide the link.
	SupportURL string `json:"support_url"`

	// DisableExternalLinks hides the Support entry and prevents the page from
	// creating a mailto link. Set this to true in config.json for air-gapped
	// builds. The default is false.
	DisableExternalLinks bool `json:"disable_external_links,omitempty"`

	// WeekStart is the first day of a UTC week in Shape summary date groups:
	// monday, sunday, or saturday. An old config without the key loads Monday.
	WeekStart string `json:"week_start"`

	// ExplainThreshold is the documents-examined count above which a plan
	// check warns. 0 turns the count warning off. An old config without the
	// key keeps DefaultExplainThreshold through Default().
	ExplainThreshold int `json:"explain_threshold"`

	path string
}

// Default is the state a first run starts from.
func Default() *Config {
	return &Config{
		Version:             1,
		MongoshBin:          DefaultMongoshBin,
		TimeoutSeconds:      DefaultTimeoutSeconds,
		MaxTimeoutSeconds:   DefaultMaxTimeoutSeconds,
		Connections:         []Connection{},
		Scripts:             []Script{},
		Users:               []User{},
		Bind:                DefaultBind,
		Port:                DefaultPort,
		OpsAddr:             DefaultOpsAddr,
		IdleMinutes:         DefaultIdleMinutes,
		KeepDays:            DefaultKeepDays,
		KeepRuns:            DefaultKeepRuns,
		PreviewRows:         DefaultPreviewRows,
		SigninAttempts:      DefaultSigninAttempts,
		SigninLockMinutes:   DefaultSigninLockMinutes,
		AuditDays:           DefaultAuditDays,
		MaxRows:             DefaultMaxRows,
		MaxWorkers:          DefaultMaxWorkers,
		QueueLimit:          DefaultQueueLimit,
		MaxQueueWaitSeconds: DefaultMaxQueueWaitSeconds,
		MaxPerUser:          DefaultMaxPerUser,
		WeekStart:           DefaultWeekStart,
		ExplainThreshold:    DefaultExplainThreshold,
		SupportURL:          DefaultSupportURL,
	}
}

// ValidWeekStart reports whether value is a UTC week start that MongoDB accepts
// for $dateTrunc.
func ValidWeekStart(value string) bool {
	switch value {
	case WeekStartMonday, WeekStartSunday, WeekStartSaturday:
		return true
	}
	return false
}

// NormalizeWeekStart trims and lowercases value. Unknown values fall back to
// Monday, so an old config without the key loads with the old week boundary.
func NormalizeWeekStart(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if ValidWeekStart(value) {
		return value
	}
	return DefaultWeekStart
}

// Dir is where the config, the run history and the CSVs live.
func Dir() (string, error) {
	if home := strings.TrimSpace(os.Getenv("MONGOSCOOP_HOME")); home != "" {
		return home, nil
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("cannot find a config directory (set MONGOSCOOP_HOME): %w", err)
	}
	return filepath.Join(base, "mongoscoop"), nil
}

// Path is the default config file.
func Path() (string, error) {
	if explicit := strings.TrimSpace(os.Getenv("MONGOSCOOP_CONFIG")); explicit != "" {
		return filepath.Clean(explicit), nil
	}
	if strings.TrimSpace(os.Getenv("MONGOSCOOP_HOME")) == "" {
		const hostConfig = "/etc/mongoscoop/config.json"
		if info, err := os.Stat(hostConfig); err == nil && !info.IsDir() {
			return hostConfig, nil
		}
	}
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// Load reads the config, or returns a default one when the file is not there
// yet. The returned Config remembers its own path, so Save() needs no argument.
func Load(path string) (*Config, error) {
	if strings.TrimSpace(path) == "" {
		p, err := Path()
		if err != nil {
			return nil, err
		}
		path = p
	}
	path = filepath.Clean(path)

	cfg := Default()
	cfg.path = path

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	loaded, err := parseConfig(data, path)
	if err == nil {
		return loaded, nil
	}
	recovered, recErr := recoverConfig(path, data, err)
	if recErr != nil {
		return nil, recErr
	}
	return recovered, nil
}

// Path is the file Save writes.
func (c *Config) Path() string { return c.path }

// SetPath points Save at path. A restore loads a backup file and then saves
// it as the live config, so the loaded copy must forget the backup path and
// take the live one; no other caller needs this.
func (c *Config) SetPath(path string) { c.path = filepath.Clean(path) }

func (c *Config) normalize() {
	if c.Version == 0 {
		c.Version = 1
	}
	if strings.TrimSpace(c.MongoshBin) == "" {
		c.MongoshBin = DefaultMongoshBin
	}
	if c.TimeoutSeconds <= 0 {
		c.TimeoutSeconds = DefaultTimeoutSeconds
	}
	if c.MaxTimeoutSeconds <= 0 {
		c.MaxTimeoutSeconds = DefaultMaxTimeoutSeconds
	}
	if c.MaxTimeoutSeconds > 3600 {
		c.MaxTimeoutSeconds = 3600
	}
	if strings.TrimSpace(c.Bind) == "" {
		c.Bind = DefaultBind
	}
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	if strings.TrimSpace(c.OpsAddr) == "" {
		c.OpsAddr = DefaultOpsAddr
	}
	if c.IdleMinutes < 0 {
		c.IdleMinutes = 0
	}
	if c.KeepDays < 0 {
		c.KeepDays = 0
	}
	if c.KeepRuns <= 0 {
		c.KeepRuns = DefaultKeepRuns
	}
	if c.PreviewRows <= 0 {
		c.PreviewRows = DefaultPreviewRows
	}
	if c.SigninAttempts < 0 {
		c.SigninAttempts = 0
	}
	if c.SigninLockMinutes <= 0 {
		c.SigninLockMinutes = DefaultSigninLockMinutes
	}
	if c.AuditDays < 0 {
		c.AuditDays = 0
	}
	if c.MaxRows < 0 {
		c.MaxRows = 0
	}
	if c.MaxWorkers <= 0 {
		c.MaxWorkers = DefaultMaxWorkers
	}
	if c.QueueLimit <= 0 {
		c.QueueLimit = DefaultQueueLimit
	}
	if c.MaxQueueWaitSeconds <= 0 {
		c.MaxQueueWaitSeconds = DefaultMaxQueueWaitSeconds
	}
	if c.MaxPerUser <= 0 {
		c.MaxPerUser = DefaultMaxPerUser
	}
	c.CompanyName = strings.TrimSpace(c.CompanyName)
	c.SupportURL = strings.TrimSpace(c.SupportURL)
	if c.SupportURL == "" {
		c.SupportURL = DefaultSupportURL
	}
	c.AuditSyslogAddr = strings.TrimSpace(c.AuditSyslogAddr)
	c.AuditSyslogCAFile = strings.TrimSpace(c.AuditSyslogCAFile)
	c.AuditSyslogCertFile = strings.TrimSpace(c.AuditSyslogCertFile)
	c.AuditSyslogKeyFile = strings.TrimSpace(c.AuditSyslogKeyFile)
	c.AuditWebhookURL = strings.TrimSpace(c.AuditWebhookURL)
	c.AuditWebhookSecret = strings.TrimSpace(c.AuditWebhookSecret)
	c.WeekStart = NormalizeWeekStart(c.WeekStart)
	if c.ExplainThreshold < 0 {
		c.ExplainThreshold = DefaultExplainThreshold
	}
	if c.ExplainThreshold > MaxExplainThreshold {
		c.ExplainThreshold = MaxExplainThreshold
	}
	if c.Connections == nil {
		c.Connections = []Connection{}
	}
	if c.Scripts == nil {
		c.Scripts = []Script{}
	}
	// The accounts come first: an old per-person assignment is turned into that
	// person's group below, which needs the accounts to be readable already.
	c.normalizeUsers()
	for i := range c.Connections {
		c.foldLegacyOwner(&c.Connections[i])
		c.Connections[i].normalize()
	}
	for i := range c.Scripts {
		c.Scripts[i].Name = strings.TrimSpace(c.Scripts[i].Name)
		c.Scripts[i].Owner = strings.TrimSpace(c.Scripts[i].Owner)
		c.Scripts[i].Visibility = strings.ToLower(strings.TrimSpace(c.Scripts[i].Visibility))
		switch c.Scripts[i].Visibility {
		case ShareGroup, SharePublic:
		default:
			c.Scripts[i].Visibility = SharePrivate
		}
		c.Scripts[i].Group = strings.TrimSpace(c.Scripts[i].Group)
		if len(c.Scripts[i].Plan) > 64<<10 || !json.Valid(c.Scripts[i].Plan) {
			c.Scripts[i].Plan = nil
		}
	}
}

// userGroups is the group list of an account: the names it was given, plus the
// older single group, and "public" when it would otherwise have none, so every
// account is in at least one group.
func userGroups(groups []string, legacy string) []string {
	out := normalizeGroups(groups)
	if name := strings.TrimSpace(legacy); name != "" {
		out = normalizeGroups(append(out, name))
	}
	if len(out) == 0 {
		out = []string{DefaultGroup}
	}
	return out
}

// normalizeGroups trims the names, drops the empties and the repeats, and sorts
// them so the same set always reads the same way.
func normalizeGroups(names []string) []string {
	out := make([]string, 0, len(names))
	seen := map[string]bool{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// foldLegacyOwner turns a connection saved for one person under the older
// "owner" key into an assignment for that person's group. An owner who is no
// longer an account leaves the connection to the administrators, so it cannot
// end up with a group that only looks like a name.
func (c *Config) foldLegacyOwner(conn *Connection) {
	owner := strings.TrimSpace(conn.Owner)
	conn.Owner = ""
	if owner == "" {
		return
	}
	if len(conn.Groups) > 0 || strings.TrimSpace(conn.Group) != "" {
		return
	}
	if user, ok := c.FindUser(owner); ok && len(user.Groups) > 0 {
		conn.Groups = []string{strings.TrimSpace(user.Groups[0])}
	}
}

func (c *Config) normalizeUsers() {
	kept := make([]User, 0, len(c.Users))
	seen := map[string]bool{}
	for _, user := range c.Users {
		user.Username = strings.TrimSpace(user.Username)
		if user.Username == "" {
			continue
		}
		key := strings.ToLower(user.Username)
		if seen[key] {
			continue
		}
		seen[key] = true
		user.Role = strings.ToLower(strings.TrimSpace(user.Role))
		if user.Role != RoleAdmin {
			user.Role = RoleUser
		}
		user.Groups = userGroups(user.Groups, user.Group)
		user.Group = ""
		if user.ID == "" {
			user.ID = NewID()
		}
		// An account from before the date was kept stays without one: the page
		// shows a dash, which is truer than today's date.
		kept = append(kept, user)
	}
	c.Users = kept
}

// Save writes the config privately: a temporary file, then a rename, so a
// crash cannot leave a half-written config behind.
func (c *Config) Save() error {
	if c.path == "" {
		return errors.New("config has no file path")
	}
	c.normalize()
	// The written copy carries the data source passwords sealed, and no plain
	// one. The config in memory keeps its own values, so a query can still use
	// the password it just loaded.
	written := *c
	written.Connections = make([]Connection, len(c.Connections))
	copy(written.Connections, c.Connections)
	if err := written.sealFields(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(&written, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Who owns the config now: the file, or the folder when this is the first
	// write. Root keeps that owner on the new file, so `sudo mongoscoop passwd`
	// does not leave a config the service cannot read.
	who := ownerOf(c.path)
	// A fresh temporary file for every save: two saves at the same time, from the
	// page and from `mongoscoop passwd`, must not write over each other's bytes.
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil && runtime.GOOS != "windows" {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := renameOver(tmpName, c.path); err != nil {
		return err
	}
	cleanup = false
	if runtime.GOOS != "windows" {
		// an existing file keeps its own mode through the write above on some
		// systems, so state it here as well
		_ = os.Chmod(c.path, 0o600)
	}
	if err := handOver(c.path, who); err != nil {
		return fmt.Errorf("cannot give %s to the account that owns it: %w", c.path, err)
	}
	return nil
}

// renameOver puts the new file in place. On Windows a rename over a file that
// another save is replacing can fail for a moment with "Access is denied", so
// it tries again a few times before it gives up.
func renameOver(from, to string) error {
	if runtime.GOOS != "windows" {
		return os.Rename(from, to)
	}
	var err error
	for i := 0; i < 50; i++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	return err
}

func (c *Connection) normalize() {
	// Read only is the rule for now, not a choice: turn it on here, the one
	// place every loaded, saved and hand-written connection passes through.
	c.ReadOnly = true
	c.Host = strings.Trim(strings.TrimSpace(c.Host), "[]")
	c.Port = strings.TrimSpace(c.Port)
	if c.Port == "" {
		c.Port = "27017"
	}
	c.Database = strings.Trim(strings.TrimSpace(c.Database), "/")
	c.AuthDatabase = strings.TrimSpace(c.AuthDatabase)
	if c.AuthDatabase == "" && c.Username != "" {
		c.AuthDatabase = "admin"
	}
	c.Username = strings.TrimSpace(c.Username)
	c.Options = strings.TrimSpace(c.Options)
	c.Groups = normalizeGroups(append(append([]string{}, c.Groups...), c.Group))
	c.Group = ""
	c.Owner = ""
	c.URIString = strings.TrimSpace(c.URIString)
	c.SSHHost = strings.Trim(strings.TrimSpace(c.SSHHost), "[]")
	c.SSHPort = strings.TrimSpace(c.SSHPort)
	c.SSHUser = strings.TrimSpace(c.SSHUser)
	c.SSHAuth = strings.ToLower(strings.TrimSpace(c.SSHAuth))
	c.SSHKeyPath = strings.TrimSpace(c.SSHKeyPath)
	c.SSHKnownHosts = strings.TrimSpace(c.SSHKnownHosts)
	c.SSHFingerprint = strings.TrimSpace(c.SSHFingerprint)
	if c.SSHHost == "" {
		c.SSHPort = ""
		c.SSHUser = ""
		c.SSHAuth = ""
		c.SSHKeyPath = ""
		c.SSHKnownHosts = ""
		c.SSHFingerprint = ""
		c.SSHPassword = ""
		c.SSHPassphrase = ""
		c.SSHPasswordEnc = ""
		c.SSHPassphraseEnc = ""
	} else {
		if c.SSHPort == "" {
			c.SSHPort = "22"
		}
		if c.SSHAuth == "" {
			if c.SSHKeyPath != "" {
				c.SSHAuth = "key"
			} else {
				c.SSHAuth = "password"
			}
		}
	}
	c.Name = maskConnectionName(strings.TrimSpace(c.Name))
	c.Name = limitRunes(c.Name, MaxConnectionName)
	if c.Name == "" {
		if c.URIString != "" {
			c.Name = uriHostLabel(c.URIString)
		} else {
			c.Name = c.Host
		}
	}
	c.Name = limitRunes(c.Name, MaxConnectionName)
}

// URI is the connection string mongosh is started with: the same shape as
// mongodb://user:pass@host:port/database?authSource=admin, with the login
// percent-encoded so a password with @ or : still works.
// SSHEnabled reports whether this data source uses an SSH jump host.
func (c Connection) SSHEnabled() bool { return strings.TrimSpace(c.SSHHost) != "" }

// SSHConfig returns the jump host settings for the tunnel package.
func (c Connection) SSHConfig() sshtunnel.Config {
	return sshtunnel.Config{
		Host:        c.SSHHost,
		Port:        c.SSHPort,
		User:        c.SSHUser,
		Auth:        c.SSHAuth,
		Password:    c.SSHPassword,
		KeyPath:     c.SSHKeyPath,
		Passphrase:  c.SSHPassphrase,
		KnownHosts:  c.SSHKnownHosts,
		Fingerprint: c.SSHFingerprint,
	}
}

// SSHWhere is the readable jump host label for the page and summaries. It
// carries no password or passphrase.
func (c Connection) SSHWhere() string {
	if !c.SSHEnabled() {
		return ""
	}
	port := strings.TrimSpace(c.SSHPort)
	if port == "" {
		port = sshtunnel.DefaultPort
	}
	host := strings.Trim(strings.TrimSpace(c.SSHHost), "[]")
	if strings.TrimSpace(c.SSHUser) == "" {
		return net.JoinHostPort(host, port)
	}
	return strings.TrimSpace(c.SSHUser) + "@" + net.JoinHostPort(host, port)
}

func (c Connection) checkSSHBaseURI(raw string) error {
	if !c.SSHEnabled() {
		return nil
	}
	lower := strings.ToLower(strings.TrimSpace(raw))
	if strings.HasPrefix(lower, "mongodb+srv://") {
		return errors.New("SSH jump host: mongodb+srv:// is not supported with SSH; use mongodb:// with the database host and port.")
	}
	if parsed, err := url.Parse(raw); err == nil {
		for key := range parsed.Query() {
			switch strings.ToLower(key) {
			case "proxyhost", "proxyport", "proxyusername", "proxypassword":
				return errors.New("SSH jump host: remove proxyHost, proxyPort, proxyUsername and proxyPassword from the connection options.")
			}
		}
	}
	return nil
}

// URI is the base connection string mongosh is started with. For an SSH data
// source, use the tunnel to add the loopback proxy options; this base string
// alone must not be handed to mongosh.
func (c Connection) URI() (string, error) {
	raw, err := c.baseURI()
	if err != nil {
		return "", err
	}
	if err := c.checkSSHBaseURI(raw); err != nil {
		return "", err
	}
	return raw, nil
}

func (c Connection) baseURI() (string, error) {
	if raw := strings.TrimSpace(c.URIString); raw != "" {
		return checkURIString(raw)
	}
	host := strings.Trim(strings.TrimSpace(c.Host), "[]")
	if host == "" {
		return "", errors.New("Host: enter a host name or IP address.")
	}
	if !validHost(host) {
		return "", fmt.Errorf("Host: %q is not a server name or IP address", host)
	}
	port := strings.TrimSpace(c.Port)
	if port == "" {
		port = "27017"
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("Port: %q is not a number between 1 and 65535", port)
	}

	u := &url.URL{Scheme: "mongodb", Host: net.JoinHostPort(host, port)}
	if db := strings.Trim(strings.TrimSpace(c.Database), "/"); db != "" {
		u.Path = "/" + db
	}
	if strings.TrimSpace(c.Username) != "" {
		u.User = url.UserPassword(c.Username, c.Password)
	}

	q := url.Values{}
	authDB := strings.TrimSpace(c.AuthDatabase)
	if authDB == "" && strings.TrimSpace(c.Username) != "" {
		authDB = "admin"
	}
	if authDB != "" {
		q.Set("authSource", authDB)
	}
	options := parseOptions(c.Options)
	keys := make([]string, 0, len(options))
	for key := range options {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		q.Set(key, options[key])
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// parsedURI reads the pasted connection string, so a source saved as one string
// shows its server, database and login in the table as well.
func (c Connection) parsedURI() (*url.URL, bool) {
	raw := strings.TrimSpace(c.URIString)
	if raw == "" {
		return nil, false
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, false
	}
	return parsed, true
}

// Where is the readable half of a connection for menus and summaries: the host
// and port for a pasted connection string, otherwise the typed host and port.
func (c Connection) Where() string {
	if parsed, ok := c.parsedURI(); ok {
		if parsed.Host != "" {
			return parsed.Host
		}
		return "connection string"
	}
	host := strings.Trim(strings.TrimSpace(c.Host), "[]")
	port := strings.TrimSpace(c.Port)
	if port == "" {
		port = "27017"
	}
	if host == "" {
		return ""
	}
	return net.JoinHostPort(host, port)
}

// DatabaseName is the database of a connection: the one in the pasted
// connection string, or the typed one. An empty answer means the string names
// no database, and mongosh uses the login's own.
func (c Connection) DatabaseName() string {
	if parsed, ok := c.parsedURI(); ok {
		return strings.Trim(parsed.Path, "/")
	}
	return strings.Trim(strings.TrimSpace(c.Database), "/")
}

// LoginName is the user of a connection: the one in the pasted connection
// string, or the typed one. The password stays in the string.
func (c Connection) LoginName() string {
	if parsed, ok := c.parsedURI(); ok {
		if parsed.User == nil {
			return ""
		}
		return parsed.User.Username()
	}
	return strings.TrimSpace(c.Username)
}

// DisplayURI is the connection string with its password masked. The page shows
// this so a saved connection looks like what was saved, without the password
// ever travelling back to the browser.
func (c Connection) DisplayURI() string {
	raw := strings.TrimSpace(c.URIString)
	if raw == "" {
		built, err := c.URI()
		if err != nil {
			return ""
		}
		raw = built
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if parsed.User == nil {
		return raw
	}
	if _, hasPassword := parsed.User.Password(); !hasPassword {
		return raw
	}
	// Rebuilt by hand: url.UserPassword would percent-encode the mask and show
	// reader:%2A%2A%2A instead of reader:***.
	masked := parsed.User.Username() + ":***"
	if scheme := strings.Index(raw, "://"); scheme >= 0 {
		prefix, remainder := raw[:scheme+3], raw[scheme+3:]
		if at := strings.LastIndex(remainder, "@"); at >= 0 {
			return prefix + masked + remainder[at:]
		}
	}
	return raw
}

// validHost says whether a host can sit in a connection string. A server name,
// IPv4 or IPv6 address is fine. A space, a control character or one of the URL
// separators would change the meaning of the connection string, so it is
// refused.
func validHost(host string) bool {
	if host == "" {
		return false
	}
	for _, r := range host {
		if r < 0x20 || r == 0x7f {
			return false
		}
		switch r {
		case ' ', '\t', '\r', '\n', '/', '?', '#', '@', '\\', ',', ';':
			return false
		}
	}
	return true
}

// checkURIString accepts a pasted connection string. The same checks as the
// save form run here, so a hand-edited or loaded value is held to the same
// rule; replica set topology and TLS trust are still mongosh's job.
func checkURIString(raw string) (string, error) {
	if problem := validateConnectionString(strings.TrimSpace(raw)); problem != nil {
		return "", errors.New(problem.Message)
	}
	return raw, nil
}

// limitRunes cuts s to n runes (letters as a person counts them), never in
// the middle of a letter.
func limitRunes(s string, n int) string {
	if n < 0 {
		n = 0
	}
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n])
}

// maskConnectionName hides a real password when a name is written as a
// connection string. The page shows names to every signed-in user, so a name
// such as mongodb://user:secret@host/db must become
// mongodb://user:***@host/db. A masked name typed by the administrator
// (mongodb://user:***@host/db) is already safe and passes as it is.
func maskConnectionName(name string) string {
	parsed, err := url.Parse(name)
	if err != nil || parsed.User == nil {
		return name
	}
	if _, hasPassword := parsed.User.Password(); !hasPassword {
		return name
	}
	masked := parsed.User.Username() + ":***"
	if scheme := strings.Index(name, "://"); scheme >= 0 {
		prefix, remainder := name[:scheme+3], name[scheme+3:]
		if at := strings.LastIndex(remainder, "@"); at >= 0 {
			return strings.TrimSpace(prefix + masked + remainder[at:])
		}
	}
	return name
}

// uriHostLabel is the readable part of a connection string, used as a name:
// mongodb://user:pass@db.internal:27017/sales?x=1 -> db.internal:27017
func uriHostLabel(raw string) string {
	rest := raw
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	}
	if i := strings.LastIndex(rest, "@"); i >= 0 {
		rest = rest[i+1:]
	}
	if i := strings.IndexAny(rest, "/?"); i >= 0 {
		rest = rest[:i]
	}
	if rest = strings.TrimSpace(rest); rest == "" {
		return "connection string"
	}
	return rest
}

// parseOptions reads "tls=true&replicaSet=rs0" the way it is typed in the form.
func parseOptions(raw string) map[string]string {
	out := map[string]string{}
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "?")
	raw = strings.TrimPrefix(raw, "&")
	if raw == "" {
		return out
	}
	for _, part := range strings.Split(raw, "&") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, value, _ := strings.Cut(part, "=")
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		out[key] = strings.TrimSpace(value)
	}
	return out
}

// FindConnection accepts an id or a name, which is what the CLI takes.
func (c *Config) FindConnection(idOrName string) (Connection, bool) {
	want := strings.TrimSpace(idOrName)
	if want == "" {
		return Connection{}, false
	}
	for _, conn := range c.Connections {
		if conn.ID == want {
			return conn, true
		}
	}
	for _, conn := range c.Connections {
		if strings.EqualFold(conn.Name, want) {
			return conn, true
		}
	}
	return Connection{}, false
}

// FindScript accepts a name, for `mongoscoop run --script-name`.
func (c *Config) FindScript(idOrName string) (Script, bool) {
	want := strings.TrimSpace(idOrName)
	if want == "" {
		return Script{}, false
	}
	for _, script := range c.Scripts {
		if script.ID == want {
			return script, true
		}
	}
	for _, script := range c.Scripts {
		if strings.EqualFold(script.Name, want) {
			return script, true
		}
	}
	return Script{}, false
}

// PutConnection adds or replaces a connection and returns its id.
func (c *Config) PutConnection(conn Connection) string {
	conn.normalize()
	if conn.ID == "" {
		conn.ID = NewID()
	}
	for i := range c.Connections {
		if c.Connections[i].ID == conn.ID {
			c.Connections[i] = conn
			return conn.ID
		}
	}
	c.Connections = append(c.Connections, conn)
	return conn.ID
}

// PutScript adds or replaces a saved script and returns its id.
func (c *Config) PutScript(script Script) string {
	script.Name = strings.TrimSpace(script.Name)
	if script.Name == "" {
		script.Name = "Untitled query"
	}
	if script.ID == "" {
		script.ID = NewID()
	}
	for i := range c.Scripts {
		if c.Scripts[i].ID == script.ID {
			c.Scripts[i] = script
			return script.ID
		}
	}
	c.Scripts = append(c.Scripts, script)
	return script.ID
}

// RemoveConnection deletes by id and reports whether it was there.
func (c *Config) RemoveConnection(id string) bool {
	for i := range c.Connections {
		if c.Connections[i].ID == id {
			c.Connections = append(c.Connections[:i], c.Connections[i+1:]...)
			return true
		}
	}
	return false
}

// FindUser accepts a username or an id, ignoring case on the name.
func (c *Config) FindUser(idOrName string) (User, bool) {
	want := strings.TrimSpace(idOrName)
	if want == "" {
		return User{}, false
	}
	for _, user := range c.Users {
		if user.ID == want {
			return user, true
		}
	}
	for _, user := range c.Users {
		if strings.EqualFold(user.Username, want) {
			return user, true
		}
	}
	return User{}, false
}

// PutUser adds or replaces an account and returns its id. An existing account
// keeps its id and creation date, so its history stays attached.
func (c *Config) PutUser(user User) string {
	user.Username = strings.TrimSpace(user.Username)
	user.Role = strings.ToLower(strings.TrimSpace(user.Role))
	if user.Role != RoleAdmin {
		user.Role = RoleUser
	}
	user.Groups = userGroups(user.Groups, user.Group)
	user.Group = ""
	if user.ID == "" {
		if existing, ok := c.FindUser(user.Username); ok {
			user.ID = existing.ID
			if user.PasswordHash == "" {
				user.PasswordHash = existing.PasswordHash
			}
			if user.CreatedAt.IsZero() {
				user.CreatedAt = existing.CreatedAt
			}
		}
	}
	if user.ID == "" {
		user.ID = NewID()
	}
	if user.CreatedAt.IsZero() {
		user.CreatedAt = time.Now().UTC()
	}
	for i := range c.Users {
		if c.Users[i].ID == user.ID {
			c.Users[i] = user
			return user.ID
		}
	}
	c.Users = append(c.Users, user)
	return user.ID
}

// RemoveUser deletes an account by id or username.
func (c *Config) RemoveUser(idOrName string) bool {
	user, ok := c.FindUser(idOrName)
	if !ok {
		return false
	}
	for i := range c.Users {
		if c.Users[i].ID == user.ID {
			c.Users = append(c.Users[:i], c.Users[i+1:]...)
			return true
		}
	}
	return false
}

// EnsureAdmin makes sure an administrator account exists, and reports whether
// it had to write one. A config from 1.1 only carries a password hash, which
// becomes the admin account's password.
func (c *Config) EnsureAdmin() (User, bool) {
	for _, user := range c.Users {
		if user.Role == RoleAdmin {
			if user.PasswordHash == "" && strings.TrimSpace(c.PasswordHash) != "" {
				user.PasswordHash = c.PasswordHash
				c.PutUser(user)
				return user, true
			}
			return user, false
		}
	}
	hash := strings.TrimSpace(c.PasswordHash)
	admin := User{Username: DefaultUsername, Role: RoleAdmin, PasswordHash: hash, MustChange: hash == ""}
	c.PutUser(admin)
	saved, ok := c.FindUser(admin.Username)
	if !ok {
		return admin, true
	}
	return saved, true
}

// RemoveScript deletes by id and reports whether it was there.
func (c *Config) RemoveScript(id string) bool {
	for i := range c.Scripts {
		if c.Scripts[i].ID == id {
			c.Scripts = append(c.Scripts[:i], c.Scripts[i+1:]...)
			return true
		}
	}
	return false
}

// NewID is a short random id for connections, scripts and runs.
func NewID() string {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(buf)
}
