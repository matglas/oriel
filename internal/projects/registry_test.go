package projects

import (
	"os"
	"path/filepath"
	"testing"
)

func makeProject(t *testing.T, root, name string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Join(dir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".beads", "metadata.json"), []byte(`{"database":"dolt","backend":"dolt","dolt_mode":"embedded"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRegistryLifecycle(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state", "registry.json")
	reg, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	dir := makeProject(t, root, "alpha")
	p, err := reg.Add(dir)
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "alpha" {
		t.Fatalf("id = %q", p.ID)
	}
	// Duplicate path returns existing entry and does not duplicate.
	p2, err := reg.Add(dir)
	if err != nil || p2.ID != p.ID {
		t.Fatalf("duplicate add: %+v %v", p2, err)
	}
	if len(reg.List()) != 1 {
		t.Fatalf("want 1 project, got %d", len(reg.List()))
	}
	// Reload from disk.
	reg2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg2.List()) != 1 || reg2.List()[0].Path != dir {
		t.Fatalf("reload failed: %+v", reg2.List())
	}
	if err := reg2.SetPinned(p.ID, true); err != nil {
		t.Fatal(err)
	}
	got, ok := reg2.Get(p.ID)
	if !ok || !got.Pinned {
		t.Fatalf("pin failed: %+v", got)
	}
	if err := reg2.Remove(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := reg2.Get(p.ID); ok {
		t.Fatal("project still present after remove")
	}
}

func TestAddRejectsNonProject(t *testing.T) {
	root := t.TempDir()
	reg, _ := Open(filepath.Join(root, "registry.json"))
	if _, err := reg.Add(root); err == nil {
		t.Fatal("expected error for folder without .beads/metadata.json")
	}
	if _, err := reg.Add(filepath.Join(root, "missing")); err == nil {
		t.Fatal("expected error for missing folder")
	}
}

func TestIDCollisionGetsSuffix(t *testing.T) {
	root := t.TempDir()
	reg, _ := Open(filepath.Join(root, "registry.json"))
	a := makeProject(t, root, filepath.Join("one", "same"))
	b := makeProject(t, root, filepath.Join("two", "same"))
	pa, err := reg.Add(a)
	if err != nil {
		t.Fatal(err)
	}
	pb, err := reg.Add(b)
	if err != nil {
		t.Fatal(err)
	}
	if pa.ID == pb.ID {
		t.Fatalf("collision not resolved: %q", pa.ID)
	}
}

func TestDiscover(t *testing.T) {
	root := t.TempDir()
	makeProject(t, root, "alpha")
	// A Beads project nested inside another project folder must still be found.
	makeProject(t, filepath.Join(root, "alpha"), "alpha-sub")
	makeProject(t, filepath.Join(root, "group"), "beta")
	if err := os.MkdirAll(filepath.Join(root, "node_modules", "pkg", ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(root, "node_modules", "pkg", ".beads", "metadata.json"), []byte("{}"), 0o644)

	// Depth 4 below the root is the limit; depth 5 is ignored.
	makeProject(t, root, filepath.Join("l1", "l2", "l3", "level4"))
	makeProject(t, root, filepath.Join("l1", "l2", "l3", "level4", "level5"))
	// Linked git worktrees are ignored even if they contain .beads.
	wt := filepath.Join(root, "wt")
	makeProject(t, root, "wt")
	if err := os.WriteFile(filepath.Join(wt, ".git"), []byte("gitdir: /tmp/main/.git/worktrees/wt\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	registered, _ := Open(filepath.Join(t.TempDir(), "r.json"))
	alpha := makeProject(t, root, "alpha2")
	p, _ := registered.Add(alpha)

	found := Discover([]string{root}, registered.List())
	names := map[string]bool{}
	for _, d := range found {
		names[d.Name] = d.Registered
	}
	if _, ok := names["alpha"]; !ok {
		t.Fatalf("alpha not discovered: %+v", found)
	}
	if _, ok := names["alpha-sub"]; !ok {
		t.Fatalf("nested project alpha-sub not discovered: %+v", found)
	}
	if _, ok := names["beta"]; !ok {
		t.Fatalf("beta not discovered: %+v", found)
	}
	if ro, ok := names["alpha2"]; !ok || !ro {
		t.Fatalf("alpha2 should be discovered and marked registered: %+v", found)
	}
	if _, ok := names["level4"]; !ok {
		t.Fatalf("depth-4 project not discovered: %+v", found)
	}
	if _, ok := names["level5"]; ok {
		t.Fatalf("depth-5 project must be ignored: %+v", found)
	}
	if _, ok := names["wt"]; ok {
		t.Fatalf("git worktree must be ignored: %+v", found)
	}
	if _, ok := names["pkg"]; ok {
		t.Fatalf("node_modules must be skipped: %+v", found)
	}
	if !WithinRoots(p.Path, []string{root}) {
		t.Fatal("expected path within root")
	}
	if WithinRoots("/etc", []string{root}) {
		t.Fatal("unexpected path within root")
	}
}
