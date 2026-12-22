// Package projects owns the on-disk registry of Beads project folders and
// the scanner that discovers .beads projects under configured roots.
//
// The registry stores references only. oriel never copies, moves or deletes
// project files.
package projects

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/matglas/oriel/internal/model"
)

// Registry is a small JSON-backed project registry with atomic writes.
type Registry struct {
	path string
	mu   sync.Mutex
	data registryFile
}

type registryFile struct {
	Version  int             `json:"version"`
	Projects []model.Project `json:"projects"`
}

// Open loads the registry file, creating an empty in-memory registry if it
// does not exist yet.
func Open(path string) (*Registry, error) {
	r := &Registry{path: path, data: registryFile{Version: 1}}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return r, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return r, nil
	}
	if err := json.Unmarshal(raw, &r.data); err != nil {
		return nil, fmt.Errorf("read registry %s: %w", path, err)
	}
	if r.data.Version == 0 {
		r.data.Version = 1
	}
	return r, nil
}

// List returns a copy of the registered projects in stable order.
func (r *Registry) List() []model.Project {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]model.Project, len(r.data.Projects))
	copy(out, r.data.Projects)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Pinned != out[j].Pinned {
			return out[i].Pinned
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// Get returns one registered project.
func (r *Registry) Get(id string) (model.Project, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.data.Projects {
		if p.ID == id {
			return p, true
		}
	}
	return model.Project{}, false
}

// FindByPath returns a registered project at path.
func (r *Registry) FindByPath(path string) (model.Project, bool) {
	clean := filepath.Clean(path)
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.data.Projects {
		if filepath.Clean(p.Path) == clean {
			return p, true
		}
	}
	return model.Project{}, false
}

// Add registers a project folder. It validates that the folder contains a
// .beads/metadata.json. Duplicate paths return the existing entry.
func (r *Registry) Add(path string) (model.Project, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return model.Project{}, err
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	if err != nil {
		return model.Project{}, fmt.Errorf("project folder: %w", err)
	}
	if !info.IsDir() {
		return model.Project{}, fmt.Errorf("%s is not a folder", abs)
	}
	if _, err := os.Stat(filepath.Join(abs, ".beads", "metadata.json")); err != nil {
		return model.Project{}, fmt.Errorf("%s does not contain .beads/metadata.json", abs)
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.data.Projects {
		if filepath.Clean(p.Path) == abs {
			return p, nil
		}
	}
	name := filepath.Base(abs)
	id := uniqueID(name, abs, r.data.Projects)
	p := model.Project{
		ID:      id,
		Name:    name,
		Path:    abs,
		AddedAt: time.Now().UTC(),
	}
	r.data.Projects = append(r.data.Projects, p)
	if err := r.saveLocked(); err != nil {
		r.data.Projects = r.data.Projects[:len(r.data.Projects)-1]
		return model.Project{}, err
	}
	return p, nil
}

func uniqueID(name, path string, existing []model.Project) string {
	base := slug(name)
	if base == "" {
		base = "project"
	}
	taken := func(id string) bool {
		for _, p := range existing {
			if p.ID == id {
				return true
			}
		}
		return false
	}
	if !taken(base) {
		return base
	}
	sum := sha256.Sum256([]byte(path))
	suffix := hex.EncodeToString(sum[:3])
	candidate := base + "-" + suffix
	for i := 2; taken(candidate); i++ {
		candidate = fmt.Sprintf("%s-%s-%d", base, suffix, i)
	}
	return candidate
}

func slug(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastDash = false
		case (r == ' ' || r == '-' || r == '_' || r == '.'):
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// Remove unregisters a project. Files on disk are left untouched.
func (r *Registry) Remove(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, p := range r.data.Projects {
		if p.ID == id {
			r.data.Projects = append(r.data.Projects[:i], r.data.Projects[i+1:]...)
			return r.saveLocked()
		}
	}
	return fmt.Errorf("no project with id %q", id)
}

// SetPinned toggles the pinned flag for a project.
func (r *Registry) SetPinned(id string, pinned bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.data.Projects {
		if r.data.Projects[i].ID == id {
			r.data.Projects[i].Pinned = pinned
			return r.saveLocked()
		}
	}
	return fmt.Errorf("no project with id %q", id)
}

func (r *Registry) saveLocked() error {
	dir := filepath.Dir(r.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r.data, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".registry-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, r.path)
}

// maxDiscoverDepth is how many directory levels below a scan root are walked;
// the root itself is depth 0.
const maxDiscoverDepth = 4

// Discover walks the given roots looking for folders that contain
// .beads/metadata.json. It also descends into Beads project folders so nested
// projects (for example a repo with sub-projects that each have their own
// .beads) are found, while skipping common dependency / metadata directories.
func Discover(roots []string, registered []model.Project) []model.Discovered {
	known := map[string]bool{}
	for _, p := range registered {
		known[filepath.Clean(p.Path)] = true
	}
	var out []model.Discovered
	seen := map[string]bool{}
	for _, root := range roots {
		root = filepath.Clean(root)
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		var walk func(dir string, depth int)
		walk = func(dir string, depth int) {
			if depth > maxDiscoverDepth {
				return
			}
			if depth > 0 && isGitWorktree(dir) {
				return
			}
			entries, err := os.ReadDir(dir)
			if err != nil {
				return
			}
			// Record this directory if it is a Beads project, but keep
			// descending so nested projects are discovered too.
			if containsBeads(dir) {
				if !seen[dir] {
					seen[dir] = true
					out = append(out, model.Discovered{
						Name:       filepath.Base(dir),
						Path:       dir,
						Registered: known[dir],
					})
				}
			}
			for _, e := range entries {
				if !e.IsDir() {
					continue
				}
				name := e.Name()
				if skipDir(name) {
					continue
				}
				walk(filepath.Join(dir, name), depth+1)
			}
		}
		walk(root, 0)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func containsBeads(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".beads", "metadata.json"))
	return err == nil
}

// isGitWorktree reports whether dir is a linked git worktree: its .git entry
// is a file pointing at the main repository's gitdir, unlike a regular checkout
// where .git is a directory.
func isGitWorktree(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && !info.IsDir()
}

func skipDir(name string) bool {
	switch name {
	case ".git", ".beads", ".worktrees", "node_modules", "vendor", "dist", "build", "target", ".venv", "venv", "__pycache__":
		return true
	}
	if strings.HasPrefix(name, ".") {
		return true
	}
	return false
}

// WithinRoots reports whether path is inside one of roots.
func WithinRoots(path string, roots []string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	for _, root := range roots {
		r, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(r, abs)
		if err != nil {
			continue
		}
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))) {
			return true
		}
	}
	return false
}

// WalkBeadsMeta finds .beads/metadata.json below dir for tests and callers
// that need a raw filesystem check.
func WalkBeadsMeta(dir string) (string, error) {
	var found string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && path != dir && skipDir(d.Name()) {
			return filepath.SkipDir
		}
		if !d.IsDir() && d.Name() == "metadata.json" && filepath.Base(filepath.Dir(path)) == ".beads" {
			found = path
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}
