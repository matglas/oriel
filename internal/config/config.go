// Package config resolves oriel's XDG paths and optional settings file.
// oriel keeps configuration small on purpose: one optional JSON file and
// environment overrides, no database and no daemon state of its own.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultPort = 4139
	DefaultHost = "127.0.0.1"
)

// Config is the optional ~/.config/oriel/config.json.
type Config struct {
	// Roots are the folders scanned for Beads projects to offer on the add
	// screen. Defaults to ~/Projects. Explicitly added paths may live
	// elsewhere as long as oriel can read them.
	Roots []string `json:"roots,omitempty"`
	// Port is the default listen port (4139). PORT overrides it.
	Port int `json:"port,omitempty"`
	// Host is the default bind host (127.0.0.1).
	Host string `json:"host,omitempty"`
	// PollSeconds controls how often an open project refreshes from bd.
	PollSeconds int `json:"poll_seconds,omitempty"`
	// BD is the bd binary path. Defaults to "bd" on PATH.
	BD string `json:"bd,omitempty"`
}

// Paths holds the resolved config, state and cache locations.
type Paths struct {
	Home         string
	ConfigFile   string
	StateDir     string
	RegistryFile string
}

// ResolvePaths applies XDG directory rules plus ORIEL_STATE_DIR.
func ResolvePaths() Paths {
	home, _ := os.UserHomeDir()
	configHome := os.Getenv("XDG_CONFIG_HOME")
	if configHome == "" {
		configHome = filepath.Join(home, ".config")
	}
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	stateDir := os.Getenv("ORIEL_STATE_DIR")
	if stateDir == "" {
		stateDir = filepath.Join(dataHome, "oriel")
	}
	return Paths{
		Home:         home,
		ConfigFile:   filepath.Join(configHome, "oriel", "config.json"),
		StateDir:     stateDir,
		RegistryFile: filepath.Join(stateDir, "registry.json"),
	}
}

// Load reads config.json if present. Missing files are not an error.
func Load(path string) (Config, error) {
	var cfg Config
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// ExpandHome turns a leading ~ into the user's home directory.
func ExpandHome(p, home string) string {
	p = strings.TrimSpace(p)
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") && home != "" {
		return filepath.Join(home, p[2:])
	}
	return p
}

// Roots returns the effective project roots.
func (c Config) ResolvedRoots(defaultHome string) []string {
	raw := c.Roots
	if len(raw) == 0 {
		if defaultHome != "" {
			raw = []string{filepath.Join(defaultHome, "Projects")}
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, r := range raw {
		r = ExpandHome(r, defaultHome)
		if r == "" {
			continue
		}
		r = filepath.Clean(r)
		if seen[r] {
			continue
		}
		seen[r] = true
		out = append(out, r)
	}
	return out
}

// ListenHost resolves host precedence: explicit flag/env, config, default.
func (c Config) ListenHost(flagHost string) string {
	hosts := c.ListenHosts(flagHost)
	if len(hosts) == 0 {
		return DefaultHost
	}
	return hosts[0]
}

// ListenHosts resolves the bind addresses. A comma-separated list binds every
// address, e.g. "127.0.0.1,192.0.2.10" keeps loopback and adds a private
// network interface. The default is loopback only.
func (c Config) ListenHosts(flagHost string) []string {
	raw := flagHost
	if raw == "" {
		raw = os.Getenv("ORIEL_HOST")
	}
	if raw == "" {
		raw = c.Host
	}
	if raw == "" {
		raw = DefaultHost
	}
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(raw, ",") {
		h := strings.TrimSpace(part)
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, h)
	}
	if len(out) == 0 {
		return []string{DefaultHost}
	}
	return out
}

// ListenPort resolves port precedence: flag, PORT env, config, default 4139.
func (c Config) ListenPort(flagPort int) int {
	if flagPort > 0 {
		return flagPort
	}
	if p := os.Getenv("PORT"); p != "" {
		if n, err := strconv.Atoi(p); err == nil && n > 0 {
			return n
		}
	}
	if c.Port > 0 {
		return c.Port
	}
	return DefaultPort
}

// PollInterval returns the configured refresh cadence.
func (c Config) PollInterval() time.Duration {
	if c.PollSeconds > 0 {
		return time.Duration(c.PollSeconds) * time.Second
	}
	return 5 * time.Second
}
