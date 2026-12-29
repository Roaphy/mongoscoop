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

// Command mongoscoop runs a mongosh script from a browser and downloads the
// result as a CSV. See README.md.
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
	"github.com/Roaphy/mongoscoop/internal/connect"
	"github.com/Roaphy/mongoscoop/internal/export"
	"github.com/Roaphy/mongoscoop/internal/mongosh"
	"github.com/Roaphy/mongoscoop/internal/web"
)

// version is replaced at build time by the release build.
var version = config.Version

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "mongoscoop: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "-h", "--help", "help":
			usage()
			return nil
		case "-v", "-V", "--version", "version":
			fmt.Printf("mongoscoop %s\n", version)
			return nil
		}
	}

	command := "gui"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		command = args[0]
		args = args[1:]
	}

	switch command {
	case "gui":
		return commandGUI(args)
	case "run":
		return commandRun(args)
	case "passwd":
		return commandPasswd(args)
	case "audit":
		return commandAudit(args)
	default:
		return fmt.Errorf("unknown command %q, try: mongoscoop --help", command)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, `mongoscoop %s — run a mongosh script and download the result as a CSV

Usage:
  mongoscoop                      open the browser UI on http://127.0.0.1:8787
  mongoscoop gui [options]        the same, with options
  mongoscoop run [options]        run one script without the browser
  mongoscoop passwd [options]     set the login password (stored hashed)
  mongoscoop audit verify         check the activity log hash chain
  mongoscoop --version

GUI options:
  --port N          port to listen on (default: "port" in config.json, else 8787)
  --bind ADDRESS    address to listen on (default: "bind" in config.json, else
                    127.0.0.1)
  --token PASSWORD  a one-off plaintext login instead of the stored password
                    (or set MONGOSCOOP_TOKEN, or MONGOSCOOP_TOKEN_FILE
                    pointing at a 0600 secret file)
  --ops-addr ADDR   loopback address for /healthz, /readyz and /metrics
                    (default: "ops_addr" in config.json, else 127.0.0.1:9091)
  --metrics-token TOKEN  bearer token for /metrics (or set
                    MONGOSCOOP_METRICS_TOKEN or MONGOSCOOP_METRICS_TOKEN_FILE;
                    empty locks /metrics)
  --tls             require HTTPS with tls_cert and tls_key from config.json
                    (setting both paths enables HTTPS without this flag)
  --open=false      do not start a browser
  --config PATH     config file (default: %s)

The first sign-in is admin / admin; the page then asks for a new password.

Audit verify options:
  --file PATH       audit.json to check (default: beside the config)
  --config PATH     config file whose folder holds audit.json

Passwd options:
  --config PATH     config file (default: %s)
  --stdin           read the new password from stdin instead of prompting

Run options:
  --connection NAME   saved connection to use (required)
  --script PATH       the .js file to run
  --code '...'        or the script itself
  --out PATH          write the CSV here instead of stdout
  --excel=false       no UTF-8 BOM (default is on, for Excel)

The script uses the same mongosh syntax as always, plus emit(rows):

  const rows = db.orders.find({ status: "paid" }, { _id: 0 }).toArray();
  emit(rows);
`, version, defaultConfigPath(), defaultConfigPath())
}

func defaultConfigPath() string {
	path, err := config.Path()
	if err != nil {
		return "~/.config/mongoscoop/config.json"
	}
	return path
}

func commandGUI(args []string) error {
	flags := flag.NewFlagSet("gui", flag.ContinueOnError)
	configPath := flags.String("config", "", "config file")
	bind := flags.String("bind", "", "address to listen on (default: config.json, else 127.0.0.1)")
	port := flags.Int("port", 0, "port to listen on (default: config.json, else 8787)")
	token := flags.String("token", "", "one-off plaintext password; prefer 'mongoscoop passwd'")
	opsAddrFlag := flags.String("ops-addr", "", "loopback address for operations endpoints")
	metricsTokenFlag := flags.String("metrics-token", "", "bearer token for /metrics; prefer MONGOSCOOP_METRICS_TOKEN")
	tlsFlag := flags.Bool("tls", false, "require HTTPS using tls_cert and tls_key from config.json")
	openBrowser := flags.Bool("open", true, "open the browser")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	password := strings.TrimSpace(*token)
	if password != "" {
		// The command line of a running process is readable by every user on
		// this machine, so a password in it is not a secret for long.
		fmt.Fprintln(os.Stderr, "warning: --token is visible in the process list; prefer MONGOSCOOP_TOKEN or `mongoscoop passwd`")
	}
	if password == "" {
		password = strings.TrimSpace(os.Getenv("MONGOSCOOP_TOKEN"))
	}
	if password == "" {
		if tokenFile := strings.TrimSpace(os.Getenv("MONGOSCOOP_TOKEN_FILE")); tokenFile != "" {
			value, err := readSecretFile(tokenFile)
			if err != nil {
				return err
			}
			password = value
		}
	}
	metricsToken := strings.TrimSpace(*metricsTokenFlag)
	if metricsToken != "" {
		fmt.Fprintln(os.Stderr, "warning: --metrics-token is visible in the process list; prefer MONGOSCOOP_METRICS_TOKEN")
	}
	if metricsToken == "" {
		metricsToken = strings.TrimSpace(os.Getenv("MONGOSCOOP_METRICS_TOKEN"))
	}
	if metricsToken == "" {
		if tokenFile := strings.TrimSpace(os.Getenv("MONGOSCOOP_METRICS_TOKEN_FILE")); tokenFile != "" {
			value, err := readSecretFile(tokenFile)
			if err != nil {
				return err
			}
			metricsToken = value
		}
	}
	opsFlagValue := strings.TrimSpace(*opsAddrFlag)
	if opsFlagValue == "" {
		opsFlagValue = strings.TrimSpace(os.Getenv("MONGOSCOOP_OPS_ADDR"))
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	ensureConfigFile(cfg)

	address, listenPort := listenAddress(*bind, *port, cfg)
	if err2 := publicBindProblem(address, password, cfg); err2 != nil {
		return err2
	}
	tlsEnabled, tlsConfig, err := uiTLSConfig(cfg, *tlsFlag)
	if err != nil {
		return err
	}
	preflight, err2 := web.StartupCheck(cfg)
	if err2 != nil {
		return fmt.Errorf("preflight check failed: %w", err2)
	}
	server, err := web.New(cfg, password, version)
	if err != nil {
		return err
	}
	defer server.Close()
	server.SeedMongosh(preflight.MongoshBin, preflight.MongoshVersion)

	if listenPort < 1 || listenPort > 65535 {
		return fmt.Errorf("port %d is not between 1 and 65535 (set it in %s or with --port)", listenPort, cfg.Path())
	}
	opsAddr, err := loopbackOpsAddr(opsListenAddress(opsFlagValue, cfg))
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(address, fmt.Sprint(listenPort)))
	if err != nil {
		if holder := web.PortHolder(listenPort); holder != "" {
			return fmt.Errorf("cannot listen on %s:%d (from %s or --bind/--port): port is in use by %s: %w", address, listenPort, cfg.Path(), holder, err)
		}
		return fmt.Errorf("cannot listen on %s:%d (from %s or --bind/--port): %w", address, listenPort, cfg.Path(), err)
	}
	server.SetListenPort(listenPort)
	opsListener, err := net.Listen("tcp", opsAddr)
	if err != nil {
		_ = listener.Close()
		return fmt.Errorf("cannot listen for operations on %s (from %s or --ops-addr): %w", opsAddr, cfg.Path(), err)
	}
	defer func() { _ = listener.Close() }()
	defer func() { _ = opsListener.Close() }()

	scheme := "http"
	if tlsEnabled {
		scheme = "https"
	}
	url := fmt.Sprintf("%s://%s/", scheme, listener.Addr().String())
	fmt.Printf("mongoscoop %s — %s\n", version, url)
	fmt.Printf("ops:    http://%s/ (healthz, readyz, metrics)\n", opsListener.Addr().String())
	fmt.Printf("config: %s\n", cfg.Path())
	if metricsToken == "" {
		fmt.Fprintln(os.Stderr, "warning: no metrics token is set; /metrics refuses every request until --metrics-token or MONGOSCOOP_METRICS_TOKEN is given")
	}
	switch {
	case password != "":
		fmt.Printf("login:  admin and the password from --token / MONGOSCOOP_TOKEN\n")
	case cfg.PasswordHash != "":
		fmt.Printf("login:  admin and the stored password\n")
	default:
		fmt.Printf("login:  admin / admin (the first sign-in asks for a new password)\n")
	}
	fmt.Printf("press Ctrl+C to stop\n\n")

	if *openBrowser {
		go func() {
			time.Sleep(300 * time.Millisecond)
			openInBrowser(url)
		}()
	}

	httpServer := &http.Server{
		Handler:           server.Handler(),
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: 10 * time.Second,
		// A connection that sits unused is closed, and one header block may
		// not grow past a megabyte, so one client cannot hold the server.
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}
	opsServer := &http.Server{
		Handler:           server.OpsHandler(metricsToken),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go server.RunScheduler(ctx)
	shutdown := func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		_ = opsServer.Shutdown(shutdownCtx)
	}
	go func() {
		<-ctx.Done()
		shutdown()
	}()

	type serveResult struct {
		name string
		err  error
	}
	served := make(chan serveResult, 2)
	go func() {
		if tlsEnabled {
			served <- serveResult{"ui", httpServer.ServeTLS(listener, "", "")}
			return
		}
		served <- serveResult{"ui", httpServer.Serve(listener)}
	}()
	go func() { served <- serveResult{"operations", opsServer.Serve(opsListener)} }()
	first := <-served
	if first.err == nil || errors.Is(first.err, http.ErrServerClosed) {
		return nil
	}
	shutdown()
	return fmt.Errorf("%s listener: %w", first.name, first.err)
}

func commandRun(args []string) error {
	flags := flag.NewFlagSet("run", flag.ContinueOnError)
	configPath := flags.String("config", "", "config file")
	connection := flags.String("connection", "", "saved connection name or id")
	scriptPath := flags.String("script", "", "the .js file to run")
	code := flags.String("code", "", "the script itself")
	out := flags.String("out", "", "write the CSV here instead of stdout")
	excel := flags.Bool("excel", true, "write a UTF-8 BOM for Excel")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	conn, ok := cfg.FindConnection(*connection)
	if !ok {
		return fmt.Errorf("no saved connection called %q; run `mongoscoop` and add one, or check --connection", *connection)
	}
	source := strings.TrimSpace(*code)
	if source == "" {
		if strings.TrimSpace(*scriptPath) == "" {
			return errors.New("give a script with --script or --code")
		}
		data, readErr := os.ReadFile(*scriptPath)
		if readErr != nil {
			return readErr
		}
		source = string(data)
	}
	if strings.TrimSpace(source) == "" {
		return errors.New("the script is empty")
	}

	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	uri, release, err := connect.MongoURI(ctx, conn, cfg.MongoshBin)
	if err != nil {
		return err
	}
	defer release()

	result, err := mongosh.Runner{Bin: cfg.MongoshBin, ReadOnly: conn.ReadOnly}.Run(ctx, uri, source)
	if result != nil {
		for _, line := range result.Log {
			fmt.Fprintln(os.Stderr, line)
		}
	}
	if err != nil {
		return err
	}

	columns := export.Columns(result.Rows, result.Columns)
	if strings.TrimSpace(*out) == "" {
		if err2 := export.Write(os.Stdout, columns, result.Rows, *excel); err2 != nil {
			return err2
		}
		fmt.Fprintf(os.Stderr, "%d rows, %d columns\n", len(result.Rows), len(columns))
		return nil
	}
	file, err := os.Create(*out)
	if err != nil {
		return err
	}
	if err := export.Write(file, columns, result.Rows, *excel); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "%s: %d rows, %d columns\n", *out, len(result.Rows), len(columns))
	return nil
}

// uiTLSConfig enables built-in HTTPS when tls_cert and tls_key are both set in
// config.json, or when --tls asks for it. One path without the other is a clear
// startup error, and --tls with no paths tells the administrator what to add.
func uiTLSConfig(cfg *config.Config, requireTLS bool) (bool, *tls.Config, error) {
	certPath, keyPath := "", ""
	if cfg != nil {
		certPath = strings.TrimSpace(cfg.TLSCert)
		keyPath = strings.TrimSpace(cfg.TLSKey)
	}
	if certPath == "" && keyPath == "" {
		if requireTLS {
			return false, nil, errors.New("--tls needs tls_cert and tls_key in config.json: PEM certificate and private-key paths")
		}
		return false, nil, nil
	}
	if certPath == "" || keyPath == "" {
		return false, nil, errors.New("TLS needs both tls_cert and tls_key in config.json")
	}
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return false, nil, fmt.Errorf("cannot load TLS certificate and key: %w", err)
	}
	return true, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, nil
}

// ensureConfigFile writes the config on the first start, so the bind and the
// port can be changed there without touching the systemd unit. A config from an
// older release is missing those two keys entirely, which makes the documented
// edit match nothing and leaves the page on 127.0.0.1, so the settings it lacks
// are written into the file here. A read-only home is not an error.
func ensureConfigFile(cfg *config.Config) {
	data, err := os.ReadFile(cfg.Path())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			_ = cfg.Save()
		}
		return
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err != nil {
		return // leave a file we cannot read alone
	}
	_, hasBind := keys["bind"]
	_, hasPort := keys["port"]
	_, hasOps := keys["ops_addr"]
	if !hasBind || !hasPort || !hasOps {
		_ = cfg.Save()
	}
}

// listenAddress picks where the UI listens: the command line first, then the
// config file, then the built-in default. A packaged install keeps the bind and
// port in config.json, so moving it to the LAN needs no systemd drop-in.
func listenAddress(flagBind string, flagPort int, cfg *config.Config) (string, int) {
	address := strings.TrimSpace(flagBind)
	if address == "" && cfg != nil {
		address = strings.TrimSpace(cfg.Bind)
	}
	if address == "" {
		address = config.DefaultBind
	}

	port := flagPort
	if port == 0 && cfg != nil {
		port = cfg.Port
	}
	if port == 0 {
		port = config.DefaultPort
	}
	return address, port
}

// opsListenAddress picks where the operations listener binds: the command
// line or environment first, then the config file, then the built-in default.
func opsListenAddress(flagAddr string, cfg *config.Config) string {
	addr := strings.TrimSpace(flagAddr)
	if addr == "" && cfg != nil {
		addr = strings.TrimSpace(cfg.OpsAddr)
	}
	if addr == "" {
		addr = config.DefaultOpsAddr
	}
	return addr
}

// loopbackOpsAddr checks that the operations listener is host:port on a
// loopback address and returns a clean address to bind. It refuses public
// interfaces, host names other than localhost and bad ports, so liveness,
// readiness and metrics cannot accidentally become a public route.
func loopbackOpsAddr(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("the operations listener needs a loopback address such as 127.0.0.1:9091")
	}
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		return "", fmt.Errorf("the operations listener address %q must be host:port: %w", raw, err)
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", fmt.Errorf("the operations listener must use a loopback address such as 127.0.0.1:9091, not %q", host)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 0 || n > 65535 {
		return "", fmt.Errorf("the operations listener port %q is not a number between 0 and 65535", port)
	}
	return net.JoinHostPort(host, port), nil
}

func isLoopback(address string) bool {
	address = strings.TrimSpace(strings.Trim(address, "[]"))
	if strings.EqualFold(address, "localhost") {
		return true
	}
	ip := net.ParseIP(address)
	return ip != nil && ip.IsLoopback()
}

// publicBindProblem says why the page may not open a public address while the
// first sign-in is still admin / admin. Such a page is a door left open until
// someone walks past it, so the server does not open the port at all.
func publicBindProblem(address, token string, cfg *config.Config) error {
	if isLoopback(address) || !defaultLoginInUse(token, cfg) {
		return nil
	}
	return fmt.Errorf("refusing to listen on %s with the default admin / admin login: set a password first with `mongoscoop passwd`, or start with --token / MONGOSCOOP_TOKEN", address)
}

// defaultLoginInUse reports whether the first sign-in still uses admin / admin.
func defaultLoginInUse(token string, cfg *config.Config) bool {
	return strings.TrimSpace(token) == "" && strings.TrimSpace(cfg.PasswordHash) == ""
}

func openInBrowser(url string) {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		command = exec.Command("open", url)
	default:
		command = exec.Command("xdg-open", url)
	}
	_ = command.Start()
}
