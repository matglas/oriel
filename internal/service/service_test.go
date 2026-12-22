package service

import (
	"testing"

	"github.com/matglas/oriel/internal/model"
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
