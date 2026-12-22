package ui

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// toolLink is one entry in the castle switcher. The switcher is link-only,
// like gatehouse and barbican: oriel never proxies another tool.
type toolLink struct {
	Name    string
	Role    string
	URL     string
	Current bool
}

type toolsConfig struct {
	Tools []struct {
		Name string `json:"name"`
		Role string `json:"role"`
		URL  string `json:"url"`
	} `json:"tools"`
}

// Defaults match the castle ports: gatehouse 4137, barbican 4138, oriel 4139.
func defaultTools(gatehouseURL, barbicanURL, selfURL string) []toolLink {
	return []toolLink{
		{Name: "gatehouse", Role: "human gate", URL: withSlash(gatehouseURL)},
		{Name: "barbican", Role: "command guard", URL: withSlash(barbicanURL)},
		{Name: "oriel", Role: "project window", URL: withSlash(selfURL), Current: true},
	}
}

func withSlash(u string) string {
	if strings.HasSuffix(u, "/") {
		return u
	}
	return u + "/"
}

// toolsPath is the shared castle map written by the user.
func toolsPath() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "gatehouse", "tools.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "gatehouse", "tools.json")
}

func normalizeToolURL(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", false
	}
	if strings.HasPrefix(raw, "/") {
		if strings.HasPrefix(raw, "//") {
			return "", false
		}
		return raw, true
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", false
	}
	if u.Host == "" {
		return "", false
	}
	return u.String(), true
}

// loadTools reads ~/.config/gatehouse/tools.json and marks oriel current.
// Missing or invalid files fall back to the built-in castle defaults.
func loadTools(selfURL string) []toolLink {
	gatehouse := os.Getenv("GATEHOUSE_URL")
	if gatehouse == "" {
		gatehouse = "http://localhost:4137/"
	}
	barbican := os.Getenv("BARBICAN_URL")
	if barbican == "" {
		barbican = "http://localhost:4138/"
	}
	if env := os.Getenv("ORIEL_URL"); env != "" {
		selfURL = env
	}
	if selfURL == "" {
		selfURL = "http://localhost:4139/"
	}
	selfURL = withSlash(selfURL)
	links := defaultTools(gatehouse, barbican, selfURL)

	if path := toolsPath(); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			var cfg toolsConfig
			if json.Unmarshal(data, &cfg) == nil && len(cfg.Tools) > 0 {
				var parsed []toolLink
				for _, item := range cfg.Tools {
					name := strings.TrimSpace(item.Name)
					if name == "" {
						continue
					}
					target, ok := normalizeToolURL(item.URL)
					if !ok {
						continue
					}
					// Relative entries in tools.json belong to gatehouse.
					if strings.HasPrefix(target, "/") {
						target = strings.TrimRight(withSlash(gatehouse), "/") + target
					}
					parsed = append(parsed, toolLink{Name: name, Role: strings.TrimSpace(item.Role), URL: target})
				}
				if len(parsed) > 0 {
					links = parsed
				}
			}
		}
	}

	ensure := func(name, role, url string) {
		for _, l := range links {
			if strings.EqualFold(l.Name, name) {
				return
			}
		}
		links = append(links, toolLink{Name: name, Role: role, URL: withSlash(url)})
	}
	ensure("gatehouse", "human gate", gatehouse)
	ensure("barbican", "command guard", barbican)

	// oriel is always current, even if tools.json does not list it yet.
	found := false
	for i := range links {
		if strings.EqualFold(links[i].Name, "oriel") {
			links[i].Name = "oriel"
			links[i].Role = "project window"
			links[i].URL = selfURL
			links[i].Current = true
			found = true
		} else {
			links[i].Current = false
		}
	}
	if !found {
		links = append(links, toolLink{Name: "oriel", Role: "project window", URL: selfURL, Current: true})
	}
	return links
}
