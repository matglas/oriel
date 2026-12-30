package launchd

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeRunner struct {
	calls  [][]string
	output map[string]string
	failOn string
}

func (f *fakeRunner) Run(name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	key := strings.Join(args, " ")
	if f.failOn != "" && strings.Contains(key, f.failOn) {
		return []byte("boom"), errors.New("exit 1")
	}
	return []byte(f.output[key]), nil
}

func baseOptions(t *testing.T, runner Runner) (Options, string) {
	t.Helper()
	home := t.TempDir()
	exe := filepath.Join(home, "bin", "oriel")
	return Options{
		Platform:   "darwin",
		Executable: exe,
		Home:       home,
		UID:        501,
		Runner:     runner,
	}, home
}

func TestPlistContents(t *testing.T) {
	r := &fakeRunner{}
	opts, home := baseOptions(t, r)
	opts.Host = "127.0.0.1,192.0.2.10"
	opts.Port = "4139"
	opts.Roots = filepath.Join(home, "Projects")
	opts.StateDir = filepath.Join(home, ".local", "share", "oriel")
	data, err := Plist(opts)
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{
		"<string>oriel</string>",
		filepath.Join(home, "bin", "oriel"),
		"<string>serve</string>",
		"<string>--host</string>", "<string>127.0.0.1,192.0.2.10</string>",
		"<string>--port</string>", "<string>4139</string>",
		filepath.Join(home, "Library", "Logs", "oriel", "serve.log"),
		filepath.Join(home, "Library", "Logs", "oriel", "serve.err.log"),
		"<key>KeepAlive</key>", "<key>RunAtLoad</key>",
		"<key>ProcessType</key>", "<string>Interactive</string>",
		"<key>LimitLoadToSessionType</key>", "Aqua",
		"<key>ORIEL_LOG_DIR</key>",
		filepath.Join(home, "Library", "Logs", "oriel"),
	} {
		if !strings.Contains(s, want) {
			t.Errorf("plist missing %q", want)
		}
	}
	if strings.Contains(s, "localhost") && !strings.Contains(s, "127.0.0.1") {
		t.Error("unexpected host")
	}
}

func TestInstallDryRunTouchesNothing(t *testing.T) {
	r := &fakeRunner{}
	opts, home := baseOptions(t, r)
	opts.DryRun = true
	path, commands, err := Install(opts)
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(home, "Library", "LaunchAgents", "oriel.plist") {
		t.Fatalf("path = %q", path)
	}
	if len(commands) != 4 || !strings.Contains(commands[1], "bootstrap") {
		t.Fatalf("commands = %v", commands)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("dry run wrote plist: %v", err)
	}
	if len(r.calls) != 0 {
		t.Fatalf("dry run ran commands: %v", r.calls)
	}
}

func TestInstallAndUninstall(t *testing.T) {
	r := &fakeRunner{output: map[string]string{}}
	opts, home := baseOptions(t, r)
	path, commands, err := Install(opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(commands) != 4 {
		t.Fatalf("commands = %v", commands)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "serve") {
		t.Fatal("plist missing serve")
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("mode = %o", info.Mode().Perm())
	}
	if _, err := os.Stat(filepath.Join(home, "Library", "Logs", "oriel")); err != nil {
		t.Fatalf("log dir: %v", err)
	}
	// launchctl sequence: bootout, bootstrap, enable, kickstart
	if len(r.calls) != 4 || r.calls[0][1] != "bootout" || r.calls[1][1] != "bootstrap" || r.calls[2][1] != "enable" || r.calls[3][1] != "kickstart" {
		t.Fatalf("calls = %v", r.calls)
	}
	// Existing plist is not overwritten without --force.
	if _, _, err := Install(opts); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("expected force error, got %v", err)
	}
	opts.Force = true
	if _, _, err := Install(opts); err != nil {
		t.Fatalf("force install: %v", err)
	}
	if _, err := Uninstall(opts); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("plist still exists after uninstall")
	}
}

func TestStatus(t *testing.T) {
	r := &fakeRunner{output: map[string]string{
		"print gui/501/oriel": "gui/501/oriel = {\n\tpid = 4242\n\tprogram = /Users/x/bin/oriel\n}\n",
	}}
	opts, _ := baseOptions(t, r)
	rep, err := Status(opts)
	if err != nil {
		t.Fatal(err)
	}
	if rep.PlistExists {
		t.Fatal("plist should not exist yet")
	}
	if !rep.Loaded || rep.Pid != 4242 || rep.Program != "/Users/x/bin/oriel" {
		t.Fatalf("status = %+v", rep)
	}
}

func TestRejectsBadPlatformAndPort(t *testing.T) {
	opts, _ := baseOptions(t, &fakeRunner{})
	opts.Platform = "linux"
	if _, err := Plist(opts); err == nil {
		t.Fatal("expected platform error")
	}
	opts, _ = baseOptions(t, &fakeRunner{})
	opts.Port = "99999"
	if _, err := Plist(opts); err == nil {
		t.Fatal("expected port error")
	}
}

func TestRestartDryRun(t *testing.T) {
	r := &fakeRunner{output: map[string]string{
		"print gui/501/oriel": "gui/501/oriel = {\n\tpid = 10\n}\n",
	}}
	opts, _ := baseOptions(t, r)
	opts.DryRun = true
	res, commands, err := Restart(opts)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Loaded || len(commands) != 1 || !strings.Contains(commands[0], "kickstart -k") {
		t.Fatalf("restart = %+v %v", res, commands)
	}
	if len(r.calls) == 0 {
		t.Fatal("expected status probe only (no kickstart in dry run)")
	}
	for _, c := range r.calls {
		if len(c) > 1 && c[1] == "kickstart" {
			t.Fatalf("dry run ran kickstart: %v", r.calls)
		}
	}
}
