// Command mongoscoop runs a mongosh script from a browser and downloads the
// result as a CSV. See README.md.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/Roaphy/mongoscoop/internal/config"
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
  mongoscoop --version

GUI options:
  --port N          port to listen on (default 8787)
  --bind ADDRESS    address to listen on (default 127.0.0.1)
  --token PASSWORD  a one-off plaintext login instead of the stored password
                    (or set MONGOSCOOP_TOKEN)
  --open=false      do not start a browser
  --config PATH     config file (default: %s)

The first sign-in is admin / admin; the page then asks for a new password.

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
	bind := flags.String("bind", "127.0.0.1", "address to listen on")
	port := flags.Int("port", 8787, "port to listen on")
	token := flags.String("token", "", "one-off plaintext password; prefer 'mongoscoop passwd'")
	openBrowser := flags.Bool("open", true, "open the browser")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}

	password := strings.TrimSpace(*token)
	if password == "" {
		password = strings.TrimSpace(os.Getenv("MONGOSCOOP_TOKEN"))
	}

	address := strings.TrimSpace(*bind)
	if address == "" {
		address = "127.0.0.1"
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if !isLoopback(address) && defaultLoginInUse(password, cfg) {
		fmt.Fprintf(os.Stderr, "warning: %s is reachable from other machines with the default admin / admin login; the first sign-in asks for a new password\n", address)
	}
	server, err := web.New(cfg, password, version)
	if err != nil {
		return err
	}

	if *port < 1 || *port > 65535 {
		return fmt.Errorf("port %d is not between 1 and 65535", *port)
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(address, fmt.Sprint(*port)))
	if err != nil {
		return fmt.Errorf("cannot listen on %s:%d: %w", address, *port, err)
	}

	url := fmt.Sprintf("http://%s/", listener.Addr().String())
	fmt.Printf("mongoscoop %s — %s\n", version, url)
	fmt.Printf("config: %s\n", cfg.Path())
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
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdown)
	}()

	if err := httpServer.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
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
		if err == flag.ErrHelp {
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
	uri, err := conn.URI()
	if err != nil {
		return err
	}

	source := strings.TrimSpace(*code)
	if source == "" {
		if strings.TrimSpace(*scriptPath) == "" {
			return errors.New("give a script with --script or --code")
		}
		data, err := os.ReadFile(*scriptPath)
		if err != nil {
			return err
		}
		source = string(data)
	}
	if strings.TrimSpace(source) == "" {
		return errors.New("the script is empty")
	}

	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	result, err := mongosh.Runner{Bin: cfg.MongoshBin}.Run(ctx, uri, source)
	for _, line := range result.Log {
		fmt.Fprintln(os.Stderr, line)
	}
	if err != nil {
		return err
	}

	columns := export.Columns(result.Rows, result.Columns)
	if strings.TrimSpace(*out) == "" {
		if err := export.Write(os.Stdout, columns, result.Rows, *excel); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "%d rows, %d columns\n", len(result.Rows), len(columns))
		return nil
	}
	file, err := os.Create(*out)
	if err != nil {
		return err
	}
	if err := export.Write(file, columns, result.Rows, *excel); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "%s: %d rows, %d columns\n", *out, len(result.Rows), len(columns))
	return nil
}

func isLoopback(address string) bool {
	address = strings.TrimSpace(strings.Trim(address, "[]"))
	if strings.EqualFold(address, "localhost") {
		return true
	}
	ip := net.ParseIP(address)
	return ip != nil && ip.IsLoopback()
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
