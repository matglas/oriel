package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/matglas/oriel/internal/bd"
	"github.com/matglas/oriel/internal/model"
	"github.com/matglas/oriel/internal/projects"
)

func TestBuildSnapshotDerivesGraph(t *testing.T) {
	issues := []model.Issue{
		{ID: "e", Title: "Epic", Status: "open", Priority: 2, Type: "epic"},
		{ID: "child-open", Title: "Open child", Status: "open", Priority: 1, Type: "task", Parent: "e"},
		{ID: "child-closed", Title: "Closed child", Status: "closed", Priority: 1, Type: "task", Parent: "e"},
		{ID: "b", Title: "Blocker", Status: "open", Priority: 1, Type: "task",
			Dependencies: []model.Dependency{{IssueID: "b", DependsOnID: "c", Type: "blocks"}}},
		{ID: "c", Title: "Done blocker", Status: "closed", Priority: 1, Type: "task"},
		{ID: "x", Title: "Blocked", Status: "open", Priority: 0, Type: "bug",
			Dependencies: []model.Dependency{{IssueID: "x", DependsOnID: "b", Type: "blocks"}}},
		{ID: "rel", Title: "Related", Status: "open", Priority: 3, Type: "task",
			Dependencies: []model.Dependency{{IssueID: "rel", DependsOnID: "b", Type: "related"}}},
		{ID: "deferred", Title: "Deferred", Status: "deferred", Priority: 2, Type: "task"},
	}
	sum := model.Summary{Total: 8, Open: 5, Closed: 2, Deferred: 1, Ready: 3, Blocked: 1}
	snap := buildSnapshot(model.Project{ID: "p", Name: "p"}, issues, sum)

	if len(snap.ByID) != 8 {
		t.Fatalf("ByID = %d", len(snap.ByID))
	}
	if got := snap.BlockedBy["x"]; len(got) != 1 || got[0] != "b" {
		t.Fatalf("BlockedBy[x] = %v", got)
	}
	if !snap.BlockedIDs["x"] {
		t.Fatal("x should be blocked")
	}
	if len(snap.BlockedBy["b"]) != 0 || snap.BlockedIDs["b"] {
		t.Fatalf("closed blocker must not block b: %v", snap.BlockedBy["b"])
	}
	if snap.ReadyIDs["x"] || snap.ReadyIDs["c"] || snap.ReadyIDs["deferred"] {
		t.Fatal("blocked, closed and deferred issues must not be ready")
	}
	if !snap.ReadyIDs["b"] || !snap.ReadyIDs["rel"] || !snap.ReadyIDs["e"] {
		t.Fatal("expected b, rel and epic to be ready")
	}
	if snap.ReadyIDs["rel"] == false {
		t.Fatal("related dependency must not block")
	}
	children := snap.Children["e"]
	if len(children) != 2 {
		t.Fatalf("children = %v", children)
	}
	if len(snap.Epics) != 1 {
		t.Fatalf("epics = %+v", snap.Epics)
	}
	ep := snap.Epics[0]
	if ep.TotalChildren != 2 || ep.ClosedChildren != 1 || ep.EligibleForClose {
		t.Fatalf("epic progress = %+v", ep)
	}
	if len(snap.Dependencies) != 3 {
		t.Fatalf("deps = %d, want 3", len(snap.Dependencies))
	}
}

func TestClosedDependentIsNotBlocked(t *testing.T) {
	issues := []model.Issue{
		{ID: "closed-dep", Status: "closed", Dependencies: []model.Dependency{{IssueID: "closed-dep", DependsOnID: "open-blocker", Type: "blocks"}}},
		{ID: "open-blocker", Status: "open"},
	}
	snap := buildSnapshot(model.Project{ID: "p"}, issues, model.Summary{Total: 2, Closed: 1, Open: 1})
	if snap.BlockedIDs["closed-dep"] {
		t.Fatal("closed dependent must not be marked blocked")
	}
	if len(snap.Blocking["open-blocker"]) != 0 {
		t.Fatal("closed dependent must not appear as blocked work")
	}
	if !snap.ReadyIDs["open-blocker"] {
		t.Fatal("open blocker should be ready")
	}
}

func TestComputedSummaryFallback(t *testing.T) {
	issues := []model.Issue{
		{ID: "a", Status: "open"},
		{ID: "b", Status: "in_progress"},
		{ID: "c", Status: "closed"},
	}
	snap := buildSnapshot(model.Project{ID: "p"}, issues, model.Summary{Total: 0, Open: 0, Closed: 0})
	if snap.Summary.Total != 3 || snap.Summary.Open != 1 || snap.Summary.Closed != 1 {
		t.Fatalf("summary = %+v", snap.Summary)
	}
	if snap.ReadyIDs["b"] {
		t.Fatal("in_progress must not be ready")
	}
}

func TestCardsDoNotWaitForSlowBD(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "Projects", "demo")
	if err := os.MkdirAll(filepath.Join(proj, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".beads", "metadata.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "slow-bd")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nsleep 2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	reg, err := projects.Open(filepath.Join(root, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Add(proj); err != nil {
		t.Fatal(err)
	}
	svc := New(reg, bd.New(bin), []string{filepath.Join(root, "Projects")})

	start := time.Now()
	cards := svc.Cards(context.Background())
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("Cards blocked for %v on a slow bd", elapsed)
	}
	if len(cards) != 1 || !cards[0].Loading {
		t.Fatalf("expected one loading card, got %+v", cards)
	}
}

func TestSnapshotCachedIsNonBlockingAndLoadsInBackground(t *testing.T) {
	root := t.TempDir()
	proj := filepath.Join(root, "Projects", "demo")
	if err := os.MkdirAll(filepath.Join(proj, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".beads", "metadata.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(root, "slow-bd")
	calls := filepath.Join(root, "calls.log")
	script := `#!/bin/sh
echo "$*" >> "` + calls + `"
case "$*" in
  *" list --json --all --limit 0"*) sleep 0.15; echo '[{"id":"p-1","title":"One","status":"open","priority":1,"issue_type":"task"}]' ;;
  *" status --json"*) echo '{"schema_version":1,"summary":{"total_issues":1,"open_issues":1,"ready_issues":1}}' ;;
  *) echo '[]' ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	reg, err := projects.Open(filepath.Join(root, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := reg.Add(proj)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(reg, bd.New(bin), []string{filepath.Join(root, "Projects")})

	start := time.Now()
	snap, err, loading := svc.SnapshotCached(p.ID)
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("SnapshotCached blocked for %v", elapsed)
	}
	if snap != nil || err != nil || !loading {
		t.Fatalf("first state = snap %v err %v loading %v, want loading", snap, err, loading)
	}
	deadline := time.Now().Add(3 * time.Second)
	for snap == nil {
		if time.Now().After(deadline) {
			t.Fatal("background snapshot never completed")
		}
		time.Sleep(20 * time.Millisecond)
		snap, err, _ = svc.SnapshotCached(p.ID)
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(snap.Issues) != 1 || snap.Issues[0].ID != "p-1" {
		t.Fatalf("snapshot issues = %+v", snap.Issues)
	}
	logged, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(logged), " status ") || strings.Contains(string(logged), "list --json") != true {
		t.Fatalf("snapshot bd calls = %q, want list only", logged)
	}
}
