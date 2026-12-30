// Package launchd installs oriel as a per-user macOS LaunchAgent so
// `oriel serve` starts at login and keeps running.
//
// Install must be run by the human from a terminal outside nono: the agent
// sandbox cannot write ~/Library/LaunchAgents or talk to the user's launchd
// domain. The plist contains only the executable, serve flags, PATH and log
// locations.
package launchd

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/matglas/oriel/internal/logs"
)

const (
	Label         = "oriel"
	PlistName     = "oriel.plist"
	launchctlPath = "/bin/launchctl"
	defaultPATH   = "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin"
)

// Runner runs a command and returns its combined output. Tests replace it.
type Runner interface {
	Run(name string, args ...string) ([]byte, error)
}

type execRunner struct{}

func (execRunner) Run(name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	return cmd.CombinedOutput()
}

// Options describe the service install. Empty fields fall back to the current
// environment (ORIEL_HOST, PORT, ORIEL_ROOTS, ORIEL_STATE_DIR, ORIEL_BD) and
// then to the normal serve defaults.
type Options struct {
	Platform        string
	Executable      string
	Home            string
	UID             int
	LaunchAgentsDir string
	LogDir          string
	Host            string
	Port            string
	Roots           string
	StateDir        string
	BDPath          string
	DryRun          bool
	Force           bool
	RestartTimeout  time.Duration
	Runner          Runner
	Stat            func(string) (os.FileInfo, error)
}

// Paths are the absolute paths used by the service.
type Paths struct {
	Plist     string
	StdoutLog string
	StderrLog string
}

type resolved struct {
	platform    string
	executable  string
	home        string
	uid         int
	plistPath   string
	agentDir    string
	logDir      string
	stdoutLog   string
	stderrLog   string
	host        string
	port        string
	roots       string
	stateDir    string
	bdPath      string
	launchAgent string
	dryRun      bool
	force       bool
	runner      Runner
	stat        func(string) (os.FileInfo, error)
	env         map[string]string
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func validatePort(raw string) error {
	port, err := strconv.Atoi(raw)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("service: invalid port %q", raw)
	}
	return nil
}

func (o Options) resolve() (resolved, error) {
	r := resolved{platform: o.Platform, dryRun: o.DryRun, force: o.Force, runner: o.Runner}
	if r.platform == "" {
		r.platform = runtime.GOOS
	}
	if r.platform != "darwin" {
		return r, fmt.Errorf("service: macOS launchd services are only supported on darwin (this is %s)", r.platform)
	}
	home := o.Home
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil || h == "" {
			return r, fmt.Errorf("service: resolve home directory")
		}
		home = h
	}
	r.home = home

	executable := o.Executable
	if executable == "" {
		exe, err := os.Executable()
		if err != nil {
			return r, fmt.Errorf("service: resolve current executable: %w", err)
		}
		executable = exe
	}
	abs, err := filepath.Abs(executable)
	if err != nil {
		return r, fmt.Errorf("service: absolute executable path: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	r.executable = filepath.Clean(abs)

	r.uid = o.UID
	if r.uid == 0 {
		r.uid = os.Getuid()
	}
	agentDir := o.LaunchAgentsDir
	if agentDir == "" {
		agentDir = filepath.Join(home, "Library", "LaunchAgents")
	}
	r.agentDir = filepath.Clean(agentDir)
	r.plistPath = filepath.Join(r.agentDir, PlistName)
	r.launchAgent = "gui/" + strconv.Itoa(r.uid) + "/" + Label

	logDir := o.LogDir
	if logDir == "" {
		logDir = filepath.Join(home, "Library", "Logs", Label)
	}
	r.logDir = filepath.Clean(logDir)
	r.stdoutLog = filepath.Join(r.logDir, "serve.log")
	r.stderrLog = filepath.Join(r.logDir, "serve.err.log")

	r.host = firstNonEmpty(o.Host, os.Getenv("ORIEL_HOST"), "127.0.0.1")
	r.port = firstNonEmpty(o.Port, os.Getenv("PORT"), "4139")
	r.roots = firstNonEmpty(o.Roots, os.Getenv("ORIEL_ROOTS"), filepath.Join(home, "Projects"))
	r.stateDir = firstNonEmpty(o.StateDir, os.Getenv("ORIEL_STATE_DIR"), filepath.Join(home, ".local", "share", Label))
	r.bdPath = firstNonEmpty(o.BDPath, os.Getenv("ORIEL_BD"))
	if err := validatePort(r.port); err != nil {
		return r, err
	}
	// The service tells serve where its launchd logs live so serve can keep
	// them bounded, and records any ORIEL_LOG_* overrides present at install.
	r.env = logs.EnvVars()
	r.env["ORIEL_LOG_DIR"] = r.logDir
	if r.runner == nil {
		r.runner = execRunner{}
	}
	r.stat = o.Stat
	if r.stat == nil {
		r.stat = os.Stat
	}
	return r, nil
}

// PathsFor returns the plist and log paths that Install would use.
func PathsFor(opts Options) (Paths, error) {
	r, err := opts.resolve()
	if err != nil {
		return Paths{}, err
	}
	return Paths{Plist: r.plistPath, StdoutLog: r.stdoutLog, StderrLog: r.stderrLog}, nil
}

// Plist renders the LaunchAgent property list without writing it.
func Plist(opts Options) ([]byte, error) {
	r, err := opts.resolve()
	if err != nil {
		return nil, err
	}
	return renderPlist(r), nil
}

func (r resolved) arguments() []string {
	args := []string{r.executable, "serve", "--host", r.host, "--port", r.port}
	if r.roots != "" {
		args = append(args, "--roots", r.roots)
	}
	if r.stateDir != "" {
		args = append(args, "--state-dir", r.stateDir)
	}
	if r.bdPath != "" {
		args = append(args, "--bd", r.bdPath)
	}
	return args
}

// Install writes the LaunchAgent and loads it with launchctl. Dry-run writes
// nothing and runs nothing.
func Install(opts Options) (path string, commands []string, err error) {
	r, err := opts.resolve()
	if err != nil {
		return "", nil, err
	}
	commands = loadCommands(r)
	if r.dryRun {
		return r.plistPath, commands, nil
	}
	if !r.force {
		if _, statErr := os.Stat(r.plistPath); statErr == nil {
			return r.plistPath, commands, fmt.Errorf("service: %s already exists; pass --force to overwrite", r.plistPath)
		} else if !os.IsNotExist(statErr) {
			return r.plistPath, commands, fmt.Errorf("service: inspect %s: %w", r.plistPath, statErr)
		}
	}
	if err := os.MkdirAll(r.logDir, 0o755); err != nil {
		return r.plistPath, commands, fmt.Errorf("service: create log directory: %w", err)
	}
	if err := os.MkdirAll(r.agentDir, 0o755); err != nil {
		return r.plistPath, commands, fmt.Errorf("service: create LaunchAgents directory: %w", err)
	}
	if err := writeFileAtomic(r.plistPath, renderPlist(r), 0o644); err != nil {
		return r.plistPath, commands, err
	}
	// Best effort: a stale or already-loaded job must not block bootstrap.
	_, _ = r.runner.Run(launchctlPath, "bootout", r.launchAgent)
	domain := "gui/" + strconv.Itoa(r.uid)
	if out, runErr := r.runner.Run(launchctlPath, "bootstrap", domain, r.plistPath); runErr != nil {
		return r.plistPath, commands, fmt.Errorf("service: launchctl bootstrap: %w: %s", runErr, strings.TrimSpace(string(out)))
	}
	if out, runErr := r.runner.Run(launchctlPath, "enable", r.launchAgent); runErr != nil {
		return r.plistPath, commands, fmt.Errorf("service: launchctl enable: %w: %s", runErr, strings.TrimSpace(string(out)))
	}
	if out, runErr := r.runner.Run(launchctlPath, "kickstart", "-k", r.launchAgent); runErr != nil {
		return r.plistPath, commands, fmt.Errorf("service: launchctl kickstart: %w: %s", runErr, strings.TrimSpace(string(out)))
	}
	return r.plistPath, commands, nil
}

// Uninstall boots the job out and removes its plist. Logs and state stay.
func Uninstall(opts Options) (commands []string, err error) {
	r, err := opts.resolve()
	if err != nil {
		return nil, err
	}
	commands = []string{formatCommand(launchctlPath, "bootout", r.launchAgent)}
	if r.dryRun {
		return commands, nil
	}
	_, _ = r.runner.Run(launchctlPath, "bootout", r.launchAgent)
	if removeErr := os.Remove(r.plistPath); removeErr != nil && !os.IsNotExist(removeErr) {
		return commands, fmt.Errorf("service: remove %s: %w", r.plistPath, removeErr)
	}
	return commands, nil
}

// StatusReport is the observed LaunchAgent state.
type StatusReport struct {
	PlistPath    string
	PlistExists  bool
	PlistVisible bool
	Loaded       bool
	Pid          int
	Program      string
	Detail       string
}

// Status reports whether the plist exists and whether launchd has the job
// loaded. It never writes anything.
func Status(opts Options) (StatusReport, error) {
	r, err := opts.resolve()
	if err != nil {
		return StatusReport{}, err
	}
	report := StatusReport{PlistPath: r.plistPath, PlistVisible: true}
	if _, statErr := r.stat(r.plistPath); statErr == nil {
		report.PlistExists = true
	} else if os.IsPermission(statErr) {
		report.PlistVisible = false
	} else if !os.IsNotExist(statErr) {
		return report, fmt.Errorf("service: inspect %s: %w", r.plistPath, statErr)
	}
	if out, loaded := r.jobStatus(); loaded {
		report.Loaded = true
		report.Detail = strings.TrimSpace(string(out))
		report.Pid, report.Program = parseJob(out)
	}
	return report, nil
}

// RestartResult describes the observed restart.
type RestartResult struct {
	Loaded     bool
	Pid        int
	Program    string
	Executable string
}

// InsideJob reports whether this process descends from the oriel LaunchAgent.
func InsideJob() bool { return os.Getenv("XPC_SERVICE_NAME") == Label }

const (
	defaultRestartTimeout = 5 * time.Second
	restartPollInterval   = 100 * time.Millisecond
)

var (
	jobPIDLine     = regexp.MustCompile(`(?m)^\s*pid = ([0-9]+)\s*$`)
	jobProgramLine = regexp.MustCompile(`(?m)^\s*program = (.+?)\s*$`)
	jobListPIDLine = regexp.MustCompile(`(?m)^([0-9]+)[\t ]`)
)

func parseJob(out []byte) (pid int, program string) {
	if m := jobPIDLine.FindSubmatch(out); m != nil {
		pid, _ = strconv.Atoi(string(m[1]))
	} else if m := jobListPIDLine.FindSubmatch(out); m != nil {
		pid, _ = strconv.Atoi(string(m[1]))
	}
	if m := jobProgramLine.FindSubmatch(out); m != nil {
		program = strings.TrimSpace(string(m[1]))
	}
	return pid, program
}

func (r resolved) domain() string { return "gui/" + strconv.Itoa(r.uid) }

func (r resolved) jobStatus() ([]byte, bool) {
	if out, runErr := r.runner.Run(launchctlPath, "print", r.launchAgent); runErr == nil {
		return out, true
	}
	if out, runErr := r.runner.Run(launchctlPath, "list", Label); runErr == nil {
		return out, true
	}
	return nil, false
}

// Restart asks launchd to replace the running serve process. It refuses when
// invoked from inside the job unless Force is set.
func Restart(opts Options) (RestartResult, []string, error) {
	r, err := opts.resolve()
	if err != nil {
		return RestartResult{}, nil, err
	}
	if InsideJob() && !r.force && !r.dryRun {
		return RestartResult{}, nil, fmt.Errorf("service: refusing to restart from inside the oriel job; run it from a terminal outside the job, or pass --force")
	}
	out, loaded := r.jobStatus()
	beforePID, program := parseJob(out)
	result := RestartResult{Loaded: loaded, Program: program, Executable: r.executable}
	var commands []string
	if loaded {
		commands = append(commands, formatCommand(launchctlPath, "kickstart", "-k", r.launchAgent))
	} else {
		if _, statErr := r.stat(r.plistPath); statErr != nil {
			if os.IsNotExist(statErr) {
				return result, commands, fmt.Errorf("service: %s is not installed; run 'oriel service install' first", r.plistPath)
			}
			if os.IsPermission(statErr) {
				return result, commands, fmt.Errorf("service: cannot read %s from here (permission denied; run outside nono)", r.plistPath)
			}
			return result, commands, fmt.Errorf("service: inspect %s: %w", r.plistPath, statErr)
		}
		commands = append(commands,
			formatCommand(launchctlPath, "bootstrap", r.domain(), r.plistPath),
			formatCommand(launchctlPath, "enable", r.launchAgent))
	}
	if r.dryRun {
		return result, commands, nil
	}
	if loaded {
		if out, runErr := r.runner.Run(launchctlPath, "kickstart", "-k", r.launchAgent); runErr != nil {
			return result, commands, fmt.Errorf("service: launchctl kickstart: %w: %s", runErr, strings.TrimSpace(string(out)))
		}
	} else {
		if out, runErr := r.runner.Run(launchctlPath, "bootstrap", r.domain(), r.plistPath); runErr != nil {
			return result, commands, fmt.Errorf("service: launchctl bootstrap: %w: %s", runErr, strings.TrimSpace(string(out)))
		}
		if out, runErr := r.runner.Run(launchctlPath, "enable", r.launchAgent); runErr != nil {
			return result, commands, fmt.Errorf("service: launchctl enable: %w: %s", runErr, strings.TrimSpace(string(out)))
		}
	}
	timeout := opts.RestartTimeout
	if timeout <= 0 {
		timeout = defaultRestartTimeout
	}
	pid, waitErr := r.waitForPID(beforePID, timeout)
	if waitErr != nil {
		return result, commands, waitErr
	}
	result.Loaded = true
	result.Pid = pid
	return result, commands, nil
}

func (r resolved) waitForPID(prev int, timeout time.Duration) (int, error) {
	deadline := time.Now().Add(timeout)
	for {
		if out, loaded := r.jobStatus(); loaded {
			if pid, _ := parseJob(out); pid > 0 && pid != prev {
				return pid, nil
			}
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("service: launchd did not report a new pid within %s; check %s and 'oriel service status'", timeout, r.stderrLog)
		}
		time.Sleep(restartPollInterval)
	}
}

func loadCommands(r resolved) []string {
	domain := "gui/" + strconv.Itoa(r.uid)
	return []string{
		formatCommand(launchctlPath, "bootout", r.launchAgent),
		formatCommand(launchctlPath, "bootstrap", domain, r.plistPath),
		formatCommand(launchctlPath, "enable", r.launchAgent),
		formatCommand(launchctlPath, "kickstart", "-k", r.launchAgent),
	}
}

func renderPlist(r resolved) []byte {
	var b strings.Builder
	b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n")
	b.WriteString("<!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\">\n")
	b.WriteString("<plist version=\"1.0\">\n<dict>\n")
	writeKeyString(&b, "Label", Label)
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	for _, arg := range r.arguments() {
		writeString(&b, arg, 2)
	}
	b.WriteString("\t</array>\n")
	writeKeyBool(&b, "RunAtLoad", true)
	writeKeyBool(&b, "KeepAlive", true)
	writeKeyInt(&b, "ThrottleInterval", 5)
	// oriel serves a local interactive UI through bd subprocesses. Background
	// classification throttles CPU and I/O, which makes bd calls time out under
	// load; Interactive matches the app-like latency the UI expects.
	writeKeyString(&b, "ProcessType", "Interactive")
	writeKeyString(&b, "LimitLoadToSessionType", "Aqua")
	writeKeyString(&b, "WorkingDirectory", r.home)
	writeKeyString(&b, "StandardOutPath", r.stdoutLog)
	writeKeyString(&b, "StandardErrorPath", r.stderrLog)
	b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n")
	writeDictString(&b, "PATH", defaultPATH)
	keys := make([]string, 0, len(r.env))
	for k := range r.env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		writeDictString(&b, k, r.env[k])
	}
	b.WriteString("\t</dict>\n</dict>\n</plist>\n")
	return []byte(b.String())
}

func writeKeyString(b *strings.Builder, key, value string) {
	b.WriteString("\t<key>")
	escapeXML(b, key)
	b.WriteString("</key>\n\t<string>")
	escapeXML(b, value)
	b.WriteString("</string>\n")
}

func writeDictString(b *strings.Builder, key, value string) {
	b.WriteString("\t\t<key>")
	escapeXML(b, key)
	b.WriteString("</key>\n\t\t<string>")
	escapeXML(b, value)
	b.WriteString("</string>\n")
}

func writeString(b *strings.Builder, value string, depth int) {
	b.WriteString(strings.Repeat("\t", depth))
	b.WriteString("<string>")
	escapeXML(b, value)
	b.WriteString("</string>\n")
}

func writeKeyBool(b *strings.Builder, key string, value bool) {
	b.WriteString("\t<key>")
	escapeXML(b, key)
	b.WriteString("</key>\n\t")
	if value {
		b.WriteString("<true/>\n")
	} else {
		b.WriteString("<false/>\n")
	}
}

func writeKeyInt(b *strings.Builder, key string, value int) {
	b.WriteString("\t<key>")
	escapeXML(b, key)
	b.WriteString("</key>\n\t<integer>")
	b.WriteString(strconv.Itoa(value))
	b.WriteString("</integer>\n")
}

func escapeXML(b *strings.Builder, value string) {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(value))
	b.WriteString(buf.String())
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".oriel-plist-*")
	if err != nil {
		return fmt.Errorf("service: create temporary plist: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return fmt.Errorf("service: chmod temporary plist: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("service: write temporary plist: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("service: sync temporary plist: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("service: close temporary plist: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("service: install plist: %w", err)
	}
	return nil
}

func formatCommand(name string, args ...string) string {
	parts := make([]string, 0, len(args)+1)
	parts = append(parts, quoteArg(name))
	for _, arg := range args {
		parts = append(parts, quoteArg(arg))
	}
	return strings.Join(parts, " ")
}

func quoteArg(arg string) string {
	if arg == "" {
		return "''"
	}
	if !strings.ContainsAny(arg, " \t\n'\"\\$`") {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}
