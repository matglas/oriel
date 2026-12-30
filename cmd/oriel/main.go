// Command oriel is a read-only local web UI for Beads projects.
//
// It is the "project window" of the castle: gatehouse is the human gate and
// barbican is the command guard. oriel reads project databases through the bd
// CLI with --readonly and renders them as cached, server-rendered pages.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/matglas/oriel/internal/bd"
	"github.com/matglas/oriel/internal/config"
	"github.com/matglas/oriel/internal/logs"
	"github.com/matglas/oriel/internal/projects"
	"github.com/matglas/oriel/internal/service"
	"github.com/matglas/oriel/internal/ui"
)

// version is overridable with -ldflags "-X main.version=…".
var version = "0.1.0"

func main() {
	log.SetFlags(0)
	args := os.Args[1:]
	if len(args) == 0 {
		usage(os.Stderr)
		os.Exit(2)
	}
	var err error
	switch args[0] {
	case "serve":
		err = cmdServe(args[1:])
	case "add":
		err = cmdAdd(args[1:])
	case "remove", "rm":
		err = cmdRemove(args[1:])
	case "list", "ls":
		err = cmdList(args[1:])
	case "pin":
		err = cmdPin(args[1:])
	case "castle":
		err = cmdCastle(args[1:])
	case "service":
		err = cmdService(args[1:])
	case "version", "--version", "-v":
		fmt.Printf("oriel %s\n", version)
	case "help", "--help", "-h":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "oriel: unknown command %q\n\n", args[0])
		usage(os.Stderr)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "oriel: %v\n", err)
		os.Exit(1)
	}
}

func usage(w *os.File) {
	fmt.Fprintf(w, `oriel %s — read-only project window for Beads

Usage:
  oriel serve [--host HOST[,HOST...]] [--port PORT] [--roots DIRS] [--state-dir DIR] [--bd PATH]
  oriel add <project-folder>
  oriel remove <project-id>
  oriel pin <project-id> [--off]
  oriel list
  oriel castle
  oriel service install|uninstall|restart|status   (macOS launchd LaunchAgent)
  oriel version

Environment:
  PORT            listen port (default 4139)
  ORIEL_HOST      listen host (default 127.0.0.1)
  ORIEL_ROOTS     comma-separated project roots (default ~/Projects)
  ORIEL_STATE_DIR registry directory (default ~/.local/share/oriel)
  ORIEL_BD        bd binary (default "bd" on PATH)
  GATEHOUSE_URL   gatehouse URL for the castle switcher (default http://localhost:4137/)
  ORIEL_URL       this tool's public URL for the castle switcher (default http://localhost:4139/)

Config:
  ~/.config/oriel/config.json may set roots, port, host, poll_seconds and bd.
  oriel reads ~/.config/gatehouse/tools.json for the castle switcher.
`, version)
}

type commonFlags struct {
	stateDir string
	bdBin    string
}

func addCommonFlags(fs *flag.FlagSet, c *commonFlags) {
	fs.StringVar(&c.stateDir, "state-dir", "", "registry directory (default ~/.local/share/oriel)")
	fs.StringVar(&c.bdBin, "bd", "", "bd binary (default from config or PATH)")
}

func resolve(c commonFlags, cfg config.Config, paths config.Paths) (config.Paths, string, error) {
	if c.stateDir != "" {
		abs, err := filepath.Abs(c.stateDir)
		if err != nil {
			return paths, "", err
		}
		paths.StateDir = abs
		paths.RegistryFile = filepath.Join(abs, "registry.json")
	}
	bin := c.bdBin
	if bin == "" {
		bin = os.Getenv("ORIEL_BD")
	}
	if bin == "" {
		bin = cfg.BD
	}
	if bin == "" {
		bin = "bd"
	}
	return paths, bin, nil
}

func openRegistry(paths config.Paths) (*projects.Registry, error) {
	if err := os.MkdirAll(paths.StateDir, 0o700); err != nil {
		return nil, err
	}
	return projects.Open(paths.RegistryFile)
}

func commandContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 60*time.Second)
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var host, rootsFlag string
	var port int
	var common commonFlags
	fs.StringVar(&host, "host", "", "listen host or comma-separated hosts (default 127.0.0.1)")
	fs.IntVar(&port, "port", 0, "listen port (default 4139)")
	fs.StringVar(&rootsFlag, "roots", "", "comma-separated project roots")
	addCommonFlags(fs, &common)
	if err := fs.Parse(args); err != nil {
		return err
	}
	paths := config.ResolvePaths()
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	paths, bdBin, err := resolve(common, cfg, paths)
	if err != nil {
		return err
	}
	roots := cfg.ResolvedRoots(paths.Home)
	if envRoots := os.Getenv("ORIEL_ROOTS"); envRoots != "" {
		roots = splitList(envRoots, paths.Home)
	}
	if rootsFlag != "" {
		roots = splitList(rootsFlag, paths.Home)
	}
	reg, err := openRegistry(paths)
	if err != nil {
		return err
	}
	runner := bd.New(bdBin)
	svc := service.New(reg, runner, roots)
	svc.TTL = cfg.PollInterval()
	if v, err := runner.Version(context.Background()); err == nil {
		log.Printf("bd %s via %s", v, bdBin)
		svc.SetVersion(v)
	} else {
		log.Printf("warning: %v", err)
	}
	srv, err := ui.New(svc, version)
	if err != nil {
		return err
	}
	portStr := strconv.Itoa(cfg.ListenPort(port))
	var listeners []net.Listener
	for _, h := range cfg.ListenHosts(host) {
		addr := net.JoinHostPort(h, portStr)
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			for _, prev := range listeners {
				_ = prev.Close()
			}
			return fmt.Errorf("listen %s: %w", addr, err)
		}
		listeners = append(listeners, ln)
	}
	firstURL := ""
	publicURL := ""
	var allowedHosts []string
	wildcard := false
	for _, ln := range listeners {
		displayHost, displayPort := splitAddr(ln.Addr().String())
		if displayHost == "" || displayHost == "::" || displayHost == "0.0.0.0" {
			wildcard = true
			displayHost = "127.0.0.1"
		} else {
			allowedHosts = append(allowedHosts, displayHost)
		}
		u := "http://" + net.JoinHostPort(displayHost, displayPort) + "/"
		if firstURL == "" {
			firstURL = u
		}
		if publicURL == "" && !isLoopbackHost(displayHost) {
			publicURL = u
		}
		fmt.Printf("oriel → %s\n", u)
	}
	if os.Getenv("ORIEL_ALLOWED_HOSTS") == "" {
		if wildcard {
			os.Setenv("ORIEL_ALLOWED_HOSTS", "*")
		} else {
			os.Setenv("ORIEL_ALLOWED_HOSTS", strings.Join(allowedHosts, ","))
		}
	}
	if publicURL == "" {
		publicURL = firstURL
	}
	if os.Getenv("ORIEL_URL") == "" {
		os.Setenv("ORIEL_URL", publicURL)
	}
	fmt.Printf("       projects %s · state %s\n", strings.Join(roots, ", "), paths.RegistryFile)

	svc.Prewarm()

	// When launched by the launchd service, keep its log files bounded
	// (copy-truncate rotation plus archive retention). A manual serve does
	// not touch logs unless ORIEL_LOG_DIR is set explicitly.
	if logDir := os.Getenv("ORIEL_LOG_DIR"); logDir != "" {
		logCtx, stopLogs := context.WithCancel(context.Background())
		defer stopLogs()
		go logs.Run(logCtx, logDir, logs.PolicyFromEnv(), logs.DefaultCheckInterval)
	}

	httpSrv := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	for _, ln := range listeners {
		ln := ln
		go func() {
			if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errCh <- err
			}
		}()
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	select {
	case <-stop:
		log.Print("shutting down")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return httpSrv.Shutdown(ctx)
	case err := <-errCh:
		return err
	}
}

func splitList(raw, home string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		p = config.ExpandHome(p, home)
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		p = filepath.Clean(p)
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

func splitAddr(addr string) (string, string) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, ""
	}
	return host, port
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func prepare(args []string) (config.Paths, config.Config, *projects.Registry, *bd.Runner, error) {
	fs := flag.NewFlagSet("oriel", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	var common commonFlags
	var off bool
	addCommonFlags(fs, &common)
	fs.BoolVar(&off, "off", false, "unpin (for oriel pin)")
	// Parse flags even if they appear after positional args by reordering:
	// collect flags until the first non-flag, then positional.
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a, "-") {
			flags = append(flags, a)
			if (a == "--state-dir" || a == "--bd" || a == "-state-dir" || a == "-bd") && i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		} else {
			positional = append(positional, a)
		}
	}
	if err := fs.Parse(flags); err != nil {
		return config.Paths{}, config.Config{}, nil, nil, err
	}
	paths := config.ResolvePaths()
	cfg, err := config.Load(paths.ConfigFile)
	if err != nil {
		return paths, cfg, nil, nil, err
	}
	paths, bdBin, err := resolve(common, cfg, paths)
	if err != nil {
		return paths, cfg, nil, nil, err
	}
	reg, err := openRegistry(paths)
	if err != nil {
		return paths, cfg, nil, nil, err
	}
	runner := bd.New(bdBin)
	runner.Timeout = 15 * time.Second
	_ = positional
	return paths, cfg, reg, runner, nil
}

func positionalArgs(args []string) []string {
	var out []string
	skip := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if skip {
			skip = false
			continue
		}
		if a == "--state-dir" || a == "--bd" || a == "-state-dir" || a == "-bd" {
			skip = true
			continue
		}
		if strings.HasPrefix(a, "--state-dir=") || strings.HasPrefix(a, "--bd=") || a == "-h" || a == "--help" {
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		out = append(out, a)
	}
	return out
}

func cmdAdd(args []string) error {
	paths, cfg, reg, runner, err := prepare(args)
	if err != nil {
		return err
	}
	pos := positionalArgs(args)
	if len(pos) == 0 {
		return errors.New("usage: oriel add <project-folder>")
	}
	root := pos[0]
	abs, err := filepath.Abs(config.ExpandHome(root, paths.Home))
	if err != nil {
		return err
	}
	ctx, cancel := commandContext()
	defer cancel()
	if _, err := runner.Info(ctx, abs); err != nil {
		return fmt.Errorf("not a readable Beads project: %w", err)
	}
	p, err := reg.Add(abs)
	if err != nil {
		return err
	}
	roots := cfg.ResolvedRoots(paths.Home)
	fmt.Printf("%s  %s  %s\n", p.ID, p.Name, p.Path)
	_ = roots
	return nil
}

func cmdRemove(args []string) error {
	_, _, reg, _, err := prepare(args)
	if err != nil {
		return err
	}
	pos := positionalArgs(args)
	if len(pos) == 0 {
		return errors.New("usage: oriel remove <project-id>")
	}
	if err := reg.Remove(pos[0]); err != nil {
		return err
	}
	fmt.Printf("removed %s from the registry (project files were not touched)\n", pos[0])
	return nil
}

func cmdPin(args []string) error {
	_, _, reg, _, err := prepare(args)
	if err != nil {
		return err
	}
	off := false
	for _, a := range args {
		if a == "--off" {
			off = true
		}
	}
	pos := positionalArgs(args)
	if len(pos) == 0 {
		return errors.New("usage: oriel pin <project-id> [--off]")
	}
	if err := reg.SetPinned(pos[0], !off); err != nil {
		return err
	}
	if off {
		fmt.Printf("unpinned %s\n", pos[0])
	} else {
		fmt.Printf("pinned %s\n", pos[0])
	}
	return nil
}

func cmdList(args []string) error {
	_, _, reg, _, err := prepare(args)
	if err != nil {
		return err
	}
	ps := reg.List()
	if len(ps) == 0 {
		fmt.Println("no projects registered; add one with: oriel add <project-folder>")
		return nil
	}
	for _, p := range ps {
		mark := " "
		if p.Pinned {
			mark = "*"
		}
		fmt.Printf("%s %-28s %s\n", mark, p.ID, p.Path)
	}
	return nil
}

func cmdCastle(args []string) error {
	entry := map[string]string{
		"name": "oriel",
		"role": "project window",
		"url":  "http://localhost:4139/",
	}
	doc := map[string]any{"tools": []any{
		map[string]string{"name": "gatehouse", "role": "human gate", "url": "http://localhost:4137/"},
		map[string]string{"name": "barbican", "role": "command guard", "url": "http://localhost:4138/"},
		entry,
	}}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "\nAdd the oriel entry to ~/.config/gatehouse/tools.json (see docs/CASTLE.md).")
	return nil
}
