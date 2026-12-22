package graph

import (
	"strings"
	"testing"

	"github.com/matglas/oriel/internal/model"
)

func iss(id, title string, priority int) model.Issue {
	return model.Issue{ID: id, Title: title, Status: "open", Priority: priority, Type: "task"}
}

func dep(from, to, typ string) model.Dependency {
	return model.Dependency{IssueID: from, DependsOnID: to, Type: typ}
}

func nodeByID(t *testing.T, l Layout, id string) Node {
	t.Helper()
	for _, n := range l.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("node %q not found in layout", id)
	return Node{}
}

func TestCompute(t *testing.T) {
	tests := []struct {
		name       string
		issues     []model.Issue
		deps       []model.Dependency
		wantLayers map[string]int
		wantOrder  []string
		wantEdges  []Edge
		wantWidth  int
		wantHeight int
	}{
		{
			name:       "empty input",
			wantLayers: map[string]int{},
		},
		{
			name: "single isolated node",
			issues: []model.Issue{
				{ID: "a", Title: "Alpha", Status: "open", Priority: 1, Type: "bug"},
			},
			wantLayers: map[string]int{"a": 0},
			wantOrder:  []string{"a"},
			wantWidth:  24 + 240 + 24,
			wantHeight: 24 + 56 + 24,
		},
		{
			name: "linear chain",
			issues: []model.Issue{
				iss("a", "A", 1),
				iss("b", "B", 1),
				iss("c", "C", 1),
			},
			deps: []model.Dependency{
				dep("a", "b", "blocks"),
				dep("b", "c", "blocks"),
			},
			wantLayers: map[string]int{"a": 2, "b": 1, "c": 0},
			wantOrder:  []string{"c", "b", "a"},
			wantEdges: []Edge{
				{From: "a", To: "b", Type: "blocks", LayerFrom: 2, LayerTo: 1},
				{From: "b", To: "c", Type: "blocks", LayerFrom: 1, LayerTo: 0},
			},
			wantWidth:  24 + 2*(240+90) + 240 + 24,
			wantHeight: 24 + 56 + 24,
		},
		{
			name: "diamond",
			issues: []model.Issue{
				iss("a", "A", 1),
				iss("b", "B", 2),
				iss("c", "C", 1),
				iss("d", "D", 1),
			},
			deps: []model.Dependency{
				dep("a", "b", "blocks"),
				dep("a", "c", "conditional-blocks"),
				dep("b", "d", "waits-for"),
				dep("c", "d", "blocks"),
			},
			wantLayers: map[string]int{"a": 2, "b": 1, "c": 1, "d": 0},
			// Layer 1 sorted by priority then id: c (1) before b (2).
			wantOrder: []string{"d", "c", "b", "a"},
			wantEdges: []Edge{
				{From: "a", To: "b", Type: "blocks", LayerFrom: 2, LayerTo: 1},
				{From: "a", To: "c", Type: "conditional-blocks", LayerFrom: 2, LayerTo: 1},
				{From: "b", To: "d", Type: "waits-for", LayerFrom: 1, LayerTo: 0},
				{From: "c", To: "d", Type: "blocks", LayerFrom: 1, LayerTo: 0},
			},
			wantWidth:  24 + 2*(240+90) + 240 + 24,
			wantHeight: 24 + 78 + 56 + 24,
		},
		{
			name: "cycle plus isolated node",
			issues: []model.Issue{
				iss("x", "X", 1),
				iss("b", "B", 1),
				iss("a", "A", 1),
			},
			deps: []model.Dependency{
				dep("a", "b", "blocks"),
				dep("b", "a", "blocks"),
			},
			wantLayers: map[string]int{"x": 0, "a": 1, "b": 1},
			// Cyclic nodes stable layer 1, sorted by priority then id.
			wantOrder: []string{"x", "a", "b"},
			wantEdges: []Edge{
				{From: "a", To: "b", Type: "blocks", LayerFrom: 1, LayerTo: 1},
				{From: "b", To: "a", Type: "blocks", LayerFrom: 1, LayerTo: 1},
			},
			wantWidth:  24 + (240 + 90) + 240 + 24,
			wantHeight: 24 + 78 + 56 + 24,
		},
		{
			name: "cycle after acyclic prefix",
			issues: []model.Issue{
				iss("d", "D", 1),
				iss("a", "A", 1),
				iss("b", "B", 1),
				iss("c", "C", 1),
			},
			deps: []model.Dependency{
				dep("a", "b", "blocks"),
				dep("b", "c", "blocks"),
				dep("c", "b", "blocks"),
			},
			// d is acyclic at layer 0; a depends on the b<->c cycle, so the
			// remaining cyclic nodes all land in stable layer 1.
			wantLayers: map[string]int{"d": 0, "a": 1, "b": 1, "c": 1},
			wantOrder:  []string{"d", "a", "b", "c"},
		},
		{
			name: "self loop is cyclic",
			issues: []model.Issue{
				iss("a", "A", 1),
			},
			deps: []model.Dependency{
				dep("a", "a", "blocks"),
			},
			// No acyclic nodes, so the stable cyclic layer is 0.
			wantLayers: map[string]int{"a": 0},
			wantOrder:  []string{"a"},
			wantEdges: []Edge{
				{From: "a", To: "a", Type: "blocks", LayerFrom: 0, LayerTo: 0},
			},
		},
		{
			name: "isolated nodes sorted by priority then id",
			issues: []model.Issue{
				iss("z", "Z", 2),
				iss("b", "B", 1),
				iss("a", "A", 1),
				iss("m", "M", 0),
			},
			wantLayers: map[string]int{"z": 0, "b": 0, "a": 0, "m": 0},
			wantOrder:  []string{"m", "a", "b", "z"},
			wantWidth:  24 + 240 + 24,
			wantHeight: 24 + 3*78 + 56 + 24,
		},
		{
			name: "filters non-blocking types and edges outside subset",
			issues: []model.Issue{
				iss("a", "A", 1),
				iss("b", "B", 1),
				iss("c", "C", 1),
			},
			deps: []model.Dependency{
				dep("a", "b", "related"),         // not followed
				dep("a", "b", "discovered-from"), // not followed
				dep("a", "outside", "blocks"),    // outside subset
				dep("outside2", "b", "blocks"),   // outside subset
				dep("b", "c", "parent-child"),    // followed
			},
			wantLayers: map[string]int{"a": 0, "b": 1, "c": 0},
			wantOrder:  []string{"a", "c", "b"},
			wantEdges: []Edge{
				{From: "b", To: "c", Type: "parent-child", LayerFrom: 1, LayerTo: 0},
			},
		},
		{
			name: "multiple blockers takes max layer",
			issues: []model.Issue{
				iss("a", "A", 1),
				iss("b", "B", 1),
				iss("c", "C", 1),
				iss("d", "D", 1),
			},
			deps: []model.Dependency{
				dep("c", "d", "blocks"),
				dep("b", "c", "blocks"),
				dep("b", "d", "blocks"),
				dep("a", "b", "blocks"),
			},
			// b directly depends on d (layer 0) and c (layer 1), so b gets
			// max(0, 1)+1 = 2.
			wantLayers: map[string]int{"d": 0, "c": 1, "b": 2, "a": 3},
			wantOrder:  []string{"d", "c", "b", "a"},
			wantEdges: []Edge{
				{From: "c", To: "d", Type: "blocks", LayerFrom: 1, LayerTo: 0},
				{From: "b", To: "c", Type: "blocks", LayerFrom: 2, LayerTo: 1},
				{From: "b", To: "d", Type: "blocks", LayerFrom: 2, LayerTo: 0},
				{From: "a", To: "b", Type: "blocks", LayerFrom: 3, LayerTo: 2},
			},
			wantWidth:  24 + 3*(240+90) + 240 + 24,
			wantHeight: 24 + 56 + 24,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Compute(tc.issues, tc.deps)
			if len(tc.issues) == 0 {
				if len(got.Nodes) != 0 || len(got.Edges) != 0 || got.Width != 0 || got.Height != 0 {
					t.Fatalf("empty input: got %+v, want zero Layout", got)
				}
				return
			}
			if len(got.Nodes) != len(tc.issues) {
				t.Fatalf("got %d nodes, want %d", len(got.Nodes), len(tc.issues))
			}
			for id, want := range tc.wantLayers {
				n := nodeByID(t, got, id)
				if n.Layer != want {
					t.Errorf("node %s layer = %d, want %d", id, n.Layer, want)
				}
				if n.W != 240 || n.H != 56 {
					t.Errorf("node %s size = %dx%d, want 240x56", id, n.W, n.H)
				}
				wantX := 24 + want*(240+90)
				if n.X != wantX {
					t.Errorf("node %s X = %d, want %d", id, n.X, wantX)
				}
			}
			if tc.wantOrder != nil {
				gotOrder := make([]string, len(got.Nodes))
				for i, n := range got.Nodes {
					gotOrder[i] = n.ID
				}
				if strings.Join(gotOrder, ",") != strings.Join(tc.wantOrder, ",") {
					t.Errorf("node order = %v, want %v", gotOrder, tc.wantOrder)
				}
				// Y positions are padding + indexInLayer*(H+rowGap).
				counts := map[int]int{}
				for _, n := range got.Nodes {
					idx := counts[n.Layer]
					counts[n.Layer]++
					wantY := 24 + idx*(56+22)
					if n.Y != wantY {
						t.Errorf("node %s Y = %d, want %d", n.ID, n.Y, wantY)
					}
				}
			}
			if tc.wantEdges != nil {
				if len(got.Edges) != len(tc.wantEdges) {
					t.Fatalf("got %d edges (%+v), want %d", len(got.Edges), got.Edges, len(tc.wantEdges))
				}
				for i, want := range tc.wantEdges {
					if got.Edges[i] != want {
						t.Errorf("edge[%d] = %+v, want %+v", i, got.Edges[i], want)
					}
				}
			}
			if tc.wantWidth != 0 && got.Width != tc.wantWidth {
				t.Errorf("Width = %d, want %d", got.Width, tc.wantWidth)
			}
			if tc.wantHeight != 0 && got.Height != tc.wantHeight {
				t.Errorf("Height = %d, want %d", got.Height, tc.wantHeight)
			}
		})
	}
}

func TestComputeCopiesFieldsAndTruncates(t *testing.T) {
	long := strings.Repeat("x", 60)
	exact := strings.Repeat("y", 42)
	short := strings.Repeat("z", 41)
	l := Compute([]model.Issue{
		{ID: "long", Title: long, Status: "in_progress", Priority: 0, Type: "epic"},
		{ID: "exact", Title: exact, Status: "open", Priority: 1, Type: "task"},
		{ID: "short", Title: short, Status: "closed", Priority: 2, Type: "bug"},
	}, nil)

	ln := nodeByID(t, l, "long")
	if ln.Status != "in_progress" || ln.Priority != 0 || ln.Type != "epic" {
		t.Errorf("fields not copied: %+v", ln)
	}
	if len([]rune(ln.Title)) != 42 || !strings.HasSuffix(ln.Title, "…") {
		t.Errorf("truncated title = %q (len %d), want 42 runes ending in ellipsis", ln.Title, len([]rune(ln.Title)))
	}
	if !strings.HasPrefix(ln.Title, strings.Repeat("x", 41)) {
		t.Errorf("truncated title prefix wrong: %q", ln.Title)
	}
	if en := nodeByID(t, l, "exact"); en.Title != exact {
		t.Errorf("42-rune title was modified: %q", en.Title)
	}
	if sn := nodeByID(t, l, "short"); sn.Title != short {
		t.Errorf("41-rune title was modified: %q", sn.Title)
	}
}

func TestComputeEmptyLayoutSlices(t *testing.T) {
	// Empty input must return zero Layout with no nodes/edges.
	l := Compute(nil, []model.Dependency{dep("a", "b", "blocks")})
	if l.Nodes != nil || l.Edges != nil || l.Width != 0 || l.Height != 0 {
		t.Fatalf("got %+v, want zero Layout", l)
	}
}

func TestFocus(t *testing.T) {
	issues := []model.Issue{
		iss("a", "A", 1),
		iss("b", "B", 1),
		iss("c", "C", 1),
		iss("x", "X", 1),
		iss("y", "Y", 1),
	}
	deps := []model.Dependency{
		dep("a", "b", "blocks"),
		dep("b", "c", "related"), // undirected reachability uses all dep types
		dep("x", "y", "blocks"),
		dep("a", "outside", "blocks"),
	}

	tests := []struct {
		name      string
		focus     string
		wantIssue []string
		wantDeps  []string
	}{
		{name: "component of a", focus: "a", wantIssue: []string{"a", "b", "c"}, wantDeps: []string{"a->b", "b->c"}},
		{name: "component of c", focus: "c", wantIssue: []string{"a", "b", "c"}, wantDeps: []string{"a->b", "b->c"}},
		{name: "other component", focus: "x", wantIssue: []string{"x", "y"}, wantDeps: []string{"x->y"}},
		{name: "missing focus", focus: "nope"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotIssues, gotDeps := Focus(issues, deps, tc.focus)
			if len(gotIssues) != len(tc.wantIssue) {
				t.Fatalf("got %d issues, want %d", len(gotIssues), len(tc.wantIssue))
			}
			for i, id := range tc.wantIssue {
				if gotIssues[i].ID != id {
					t.Errorf("issue[%d] = %s, want %s", i, gotIssues[i].ID, id)
				}
			}
			if len(gotDeps) != len(tc.wantDeps) {
				t.Fatalf("got %d deps (%+v), want %d", len(gotDeps), gotDeps, len(tc.wantDeps))
			}
			for i, want := range tc.wantDeps {
				got := gotDeps[i].IssueID + "->" + gotDeps[i].DependsOnID
				if got != want {
					t.Errorf("dep[%d] = %s, want %s", i, got, want)
				}
			}
		})
	}
}

func TestForEpic(t *testing.T) {
	issues := []model.Issue{
		{ID: "epic", Title: "Epic", Type: "epic"},
		{ID: "child", Title: "Child", Parent: "epic"},
		{ID: "grandchild", Title: "Grandchild", Parent: "child"},
		{ID: "depchild", Title: "Dep child"},
		{ID: "depgrand", Title: "Dep grandchild"},
		{ID: "other", Title: "Other"},
		{ID: "otherchild", Title: "Other child", Parent: "other"},
	}
	deps := []model.Dependency{
		dep("depchild", "epic", "parent-child"),
		dep("depgrand", "depchild", "parent-child"),
		dep("child", "depchild", "blocks"),
		dep("other", "epic", "related"), // related doesn't add membership
		dep("grandchild", "other", "blocks"),
		dep("epic", "other", "blocks"),
	}

	gotIssues, gotDeps := ForEpic(issues, deps, "epic")
	wantIssues := []string{"epic", "child", "grandchild", "depchild", "depgrand"}
	if len(gotIssues) != len(wantIssues) {
		t.Fatalf("got %d issues, want %d: %+v", len(gotIssues), len(wantIssues), gotIssues)
	}
	for i, id := range wantIssues {
		if gotIssues[i].ID != id {
			t.Errorf("issue[%d] = %s, want %s", i, gotIssues[i].ID, id)
		}
	}
	wantDeps := map[string]bool{
		"depchild->epic":     true,
		"depgrand->depchild": true,
		"child->depchild":    true,
	}
	if len(gotDeps) != len(wantDeps) {
		t.Fatalf("got %d deps, want %d: %+v", len(gotDeps), len(wantDeps), gotDeps)
	}
	for _, d := range gotDeps {
		key := d.IssueID + "->" + d.DependsOnID
		if !wantDeps[key] {
			t.Errorf("unexpected dep %s", key)
		}
	}

	// Unknown epic returns no issues and deps.
	none, noneDeps := ForEpic(issues, deps, "missing")
	if len(none) != 0 || len(noneDeps) != 0 {
		t.Errorf("unknown epic: got %d issues %d deps, want 0/0", len(none), len(noneDeps))
	}
}
