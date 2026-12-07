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
const Version = "2.0.0"

const (
	DefaultMongoshBin     = "mongosh"
	DefaultTimeoutSeconds = 300
	DefaultBind           = "127.0.0.1"
	DefaultPort           = 8787
)

// DefaultUsername is the built-in administrator's name.
const DefaultUsername = "admin"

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

// Connection is one MongoDB server plus the login to use on it.
type Connection struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         string `json:"port"`
	Database     string `json:"database"`
	AuthDatabase string `json:"auth_database"`
	Username     string `json:"username"`
	Password     string `json:"password"`
	Options      string `json:"options"`

	// Owner is the username this connection is for. An empty owner means the
	// administrators only: a standard user never sees it.
	Owner string `json:"owner,omitempty"`

	// URIString is a whole connection string someone pasted (mongodb:// or
	// mongodb+srv://), used instead of the fields above. It carries the
	// password, so it is never sent back to the browser.
	URIString string `json:"uri,omitempty"`
}

// Script is a saved query someone can pick in the UI by name.
type Script struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Code string `json:"code"`

	// Owner is the username that saved the script. Empty means it came from a
	// release before accounts existed, so only an administrator sees it.
	Owner string `json:"owner,omitempty"`
}

// User is one account that can sign in to the page.
type User struct {
	ID           string `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"password_hash,omitempty"`
	Role         string `json:"role"`
	Group        string `json:"group,omitempty"`

	// MustChange marks a password an administrator handed out: the page asks
	// for a new one before the account can be used.
	MustChange bool      `json:"must_change_password,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// Config is the whole state file.
type Config struct {
	Version        int          `json:"version"`
	MongoshBin     string       `json:"mongosh_bin"`
	TimeoutSeconds int          `json:"timeout_seconds"`
	Connections    []Connection `json:"connections"`
	Scripts        []Script     `json:"scripts"`
	Users          []User       `json:"users,omitempty"`

	// Bind and Port are where the browser UI listens. They live here so a
	// packaged install is moved to 0.0.0.0 or another port by editing this file
	// and restarting the service, not by editing the systemd unit. The command
	// line still wins when --bind or --port is given.
	Bind string `json:"bind"`
	Port int    `json:"port"`

	// PasswordHash is the login password as a salted PBKDF2-SHA256 hash, set
	// with `mongoscoop passwd`. It is never sent to the browser.
	PasswordHash string `json:"password_hash,omitempty"`

	path string
}

// Default is the state a first run starts from.
func Default() *Config {
	return &Config{
		Version:        1,
		MongoshBin:     DefaultMongoshBin,
		TimeoutSeconds: DefaultTimeoutSeconds,
		Connections:    []Connection{},
		Scripts:        []Script{},
		Users:          []User{},
		Bind:           DefaultBind,
		Port:           DefaultPort,
	}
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
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	cfg.path = path
	cfg.normalize()
	return cfg, nil
}

// Path is the file Save writes.
func (c *Config) Path() string { return c.path }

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
	if strings.TrimSpace(c.Bind) == "" {
		c.Bind = DefaultBind
	}
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	if c.Connections == nil {
		c.Connections = []Connection{}
	}
	if c.Scripts == nil {
		c.Scripts = []Script{}
	}
	for i := range c.Connections {
		c.Connections[i].normalize()
	}
	for i := range c.Scripts {
		c.Scripts[i].Name = strings.TrimSpace(c.Scripts[i].Name)
		c.Scripts[i].Owner = strings.TrimSpace(c.Scripts[i].Owner)
	}
	c.normalizeUsers()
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
		user.Group = strings.TrimSpace(user.Group)
		if user.ID == "" {
			user.ID = NewID()
		}
		if user.CreatedAt.IsZero() {
			user.CreatedAt = time.Now().UTC()
		}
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
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, c.path); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		// an existing file keeps its own mode through the write above on some
		// systems, so state it here as well
		_ = os.Chmod(c.path, 0o600)
	}
	return nil
}

func (c *Connection) normalize() {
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
	c.URIString = strings.TrimSpace(c.URIString)
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" {
		if c.URIString != "" {
			c.Name = uriHostLabel(c.URIString)
		} else {
			c.Name = c.Host
		}
	}
}

// URI is the connection string mongosh is started with: the same shape as
// mongodb://user:pass@host:port/database?authSource=admin, with the login
// percent-encoded so a password with @ or : still works.
func (c Connection) URI() (string, error) {
	if raw := strings.TrimSpace(c.URIString); raw != "" {
		return checkURIString(raw)
	}
	host := strings.Trim(strings.TrimSpace(c.Host), "[]")
	if host == "" {
		return "", errors.New("host is required")
	}
	port := strings.TrimSpace(c.Port)
	if port == "" {
		port = "27017"
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("port %q is not a number between 1 and 65535", port)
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

// Where is the readable half of a connection for menus and summaries: the host
// and port for a pasted connection string, otherwise the typed host and port.
func (c Connection) Where() string {
	if raw := strings.TrimSpace(c.URIString); raw != "" {
		if parsed, err := url.Parse(raw); err == nil && parsed.Host != "" {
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

// checkURIString accepts a pasted connection string. Only the shape is
// checked here; replica sets, SRV records and TLS options are mongosh's job.
func checkURIString(raw string) (string, error) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("the connection string cannot be read: %w", err)
	}
	switch parsed.Scheme {
	case "mongodb", "mongodb+srv":
	default:
		return "", errors.New("a connection string starts with mongodb:// or mongodb+srv://")
	}
	if parsed.Host == "" {
		return "", errors.New("the connection string has no host")
	}
	return raw, nil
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
	user.Group = strings.TrimSpace(user.Group)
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
