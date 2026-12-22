// Package graph computes a layered left-to-right layout of a dependency DAG
// for server-side SVG rendering, along with helpers for selecting subgraphs.
package graph

import (
	"sort"

	"github.com/matglas/oriel/internal/model"
)

const (
	nodeWidth  = 240
	nodeHeight = 56
	columnGap  = 90
	rowGap     = 22
	padding    = 24
	maxTitle   = 42
)

// blockingTypes are the dependency types followed for layering and rendering.
var blockingTypes = map[string]bool{
	"blocks":             true,
	"conditional-blocks": true,
	"waits-for":          true,
	"parent-child":       true,
}

// Node is one issue box in the layout.
type Node struct {
	ID       string
	Title    string
	Status   string
	Priority int
	Type     string
	Layer    int
	X        int // pixel x of node box top-left
	Y        int // pixel y of node box top-left
	W        int // box width
	H        int // box height
}

// Edge is one rendered dependency edge.
type Edge struct {
	From      string // issue id of the dependent (dep.IssueID)
	To        string // blocker id (dep.DependsOnID)
	Type      string
	LayerFrom int
	LayerTo   int
}

// Layout is the computed graph geometry.
type Layout struct {
	Nodes  []Node
	Edges  []Edge
	Width  int
	Height int
}

// Compute lays out the given issues using dependency edges between issues in the subset.
func Compute(issues []model.Issue, deps []model.Dependency) Layout {
	if len(issues) == 0 {
		return Layout{}
	}

	inSubset := make(map[string]bool, len(issues))
	for _, iss := range issues {
		inSubset[iss.ID] = true
	}

	// Collect followed edges with both endpoints in the subset, deduplicated
	// by (From, To) for layering purposes.
	type pair struct{ from, to string }
	seenPair := make(map[pair]bool)
	adj := make(map[string][]string) // blocker -> dependents
	indeg := make(map[string]int)    // dependents count of blockers
	var edges []model.Dependency

	for _, d := range deps {
		if !blockingTypes[d.Type] {
			continue
		}
		if !inSubset[d.IssueID] || !inSubset[d.DependsOnID] {
			continue
		}
		edges = append(edges, d)
		p := pair{d.IssueID, d.DependsOnID}
		if seenPair[p] {
			continue
		}
		if d.IssueID == d.DependsOnID {
			// Self-loops are cyclic: keep the node out of the acyclic queue.
			indeg[d.IssueID]++
			continue
		}
		seenPair[p] = true
		adj[d.DependsOnID] = append(adj[d.DependsOnID], d.IssueID)
		indeg[d.IssueID]++
	}

	// Kahn topological layering: Layer 0 = no blockers in subset; each node
	// gets max(blocker layer + 1).
	layerOf := make(map[string]int, len(issues))
	queue := make([]string, 0, len(issues))
	for _, iss := range issues {
		if indeg[iss.ID] == 0 {
			queue = append(queue, iss.ID)
			layerOf[iss.ID] = 0
		}
	}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for _, v := range adj[u] {
			if cand := layerOf[u] + 1; cand > layerOf[v] {
				layerOf[v] = cand
			}
			indeg[v]--
			if indeg[v] == 0 {
				queue = append(queue, v)
			}
		}
	}

	// Remaining cyclic nodes are placed in a stable layer after all acyclic
	// nodes.
	var cyclic []model.Issue
	maxLayer := -1
	for _, iss := range issues {
		if _, ok := layerOf[iss.ID]; ok {
			if layerOf[iss.ID] > maxLayer {
				maxLayer = layerOf[iss.ID]
			}
		}
	}
	for _, iss := range issues {
		if _, ok := layerOf[iss.ID]; !ok {
			cyclic = append(cyclic, iss)
		}
	}
	if len(cyclic) > 0 {
		sort.SliceStable(cyclic, func(i, j int) bool {
			if cyclic[i].Priority != cyclic[j].Priority {
				return cyclic[i].Priority < cyclic[j].Priority
			}
			return cyclic[i].ID < cyclic[j].ID
		})
		stableLayer := maxLayer + 1
		for _, iss := range cyclic {
			layerOf[iss.ID] = stableLayer
		}
	}

	// Sort nodes by Layer, then Priority asc, then ID.
	sorted := make([]model.Issue, len(issues))
	copy(sorted, issues)
	sort.SliceStable(sorted, func(i, j int) bool {
		li, lj := layerOf[sorted[i].ID], layerOf[sorted[j].ID]
		if li != lj {
			return li < lj
		}
		if sorted[i].Priority != sorted[j].Priority {
			return sorted[i].Priority < sorted[j].Priority
		}
		return sorted[i].ID < sorted[j].ID
	})

	nodes := make([]Node, 0, len(sorted))
	indexInLayer := make(map[int]int)
	for _, iss := range sorted {
		layer := layerOf[iss.ID]
		idx := indexInLayer[layer]
		indexInLayer[layer] = idx + 1
		nodes = append(nodes, Node{
			ID:       iss.ID,
			Title:    truncateTitle(iss.Title),
			Status:   iss.Status,
			Priority: iss.Priority,
			Type:     iss.Type,
			Layer:    layer,
			X:        padding + layer*(nodeWidth+columnGap),
			Y:        padding + idx*(nodeHeight+rowGap),
			W:        nodeWidth,
			H:        nodeHeight,
		})
	}

	outEdges := make([]Edge, 0, len(edges))
	for _, d := range edges {
		outEdges = append(outEdges, Edge{
			From:      d.IssueID,
			To:        d.DependsOnID,
			Type:      d.Type,
			LayerFrom: layerOf[d.IssueID],
			LayerTo:   layerOf[d.DependsOnID],
		})
	}

	maxX, maxY := 0, 0
	for _, n := range nodes {
		if n.X+n.W > maxX {
			maxX = n.X + n.W
		}
		if n.Y+n.H > maxY {
			maxY = n.Y + n.H
		}
	}

	return Layout{
		Nodes:  nodes,
		Edges:  outEdges,
		Width:  maxX + padding,
		Height: maxY + padding,
	}
}

func truncateTitle(title string) string {
	runes := []rune(title)
	if len(runes) <= maxTitle {
		return title
	}
	return string(runes[:maxTitle-1]) + "…"
}

// Focus returns the connected component (undirected) containing focusID
// together with the dependencies within it, preserving input order.
// Returns empty results if focusID is not present.
func Focus(issues []model.Issue, deps []model.Dependency, focusID string) ([]model.Issue, []model.Dependency) {
	inSubset := make(map[string]bool, len(issues))
	for _, iss := range issues {
		inSubset[iss.ID] = true
	}
	if !inSubset[focusID] {
		return nil, nil
	}

	// Undirected adjacency across all dependency types between subset issues.
	adj := make(map[string][]string)
	for _, d := range deps {
		if !inSubset[d.IssueID] || !inSubset[d.DependsOnID] {
			continue
		}
		adj[d.IssueID] = append(adj[d.IssueID], d.DependsOnID)
		adj[d.DependsOnID] = append(adj[d.DependsOnID], d.IssueID)
	}

	visited := map[string]bool{focusID: true}
	queue := []string{focusID}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for _, v := range adj[u] {
			if !visited[v] {
				visited[v] = true
				queue = append(queue, v)
			}
		}
	}

	var outIssues []model.Issue
	for _, iss := range issues {
		if visited[iss.ID] {
			outIssues = append(outIssues, iss)
		}
	}
	var outDeps []model.Dependency
	for _, d := range deps {
		if visited[d.IssueID] && visited[d.DependsOnID] {
			outDeps = append(outDeps, d)
		}
	}
	return outIssues, outDeps
}

// ForEpic filters issues to epicID and all descendants via Parent links or
// parent-child dependency edges, plus the dependencies among the selected
// issues.
func ForEpic(issues []model.Issue, deps []model.Dependency, epicID string) ([]model.Issue, []model.Dependency) {
	selected := map[string]bool{epicID: true}

	// Parent-child dependencies: child (IssueID) depends on parent (DependsOnID).
	childrenViaDep := make(map[string][]string)
	for _, d := range deps {
		if d.Type == "parent-child" {
			childrenViaDep[d.DependsOnID] = append(childrenViaDep[d.DependsOnID], d.IssueID)
		}
	}

	// Fixed-point closure over Parent links and parent-child deps.
	for changed := true; changed; {
		changed = false
		for _, iss := range issues {
			if selected[iss.ID] {
				continue
			}
			if iss.Parent != "" && selected[iss.Parent] {
				selected[iss.ID] = true
				changed = true
			}
		}
		for parent, kids := range childrenViaDep {
			if !selected[parent] {
				continue
			}
			for _, kid := range kids {
				if !selected[kid] {
					selected[kid] = true
					changed = true
				}
			}
		}
	}

	var outIssues []model.Issue
	for _, iss := range issues {
		if selected[iss.ID] {
			outIssues = append(outIssues, iss)
		}
	}
	var outDeps []model.Dependency
	for _, d := range deps {
		if selected[d.IssueID] && selected[d.DependsOnID] {
			outDeps = append(outDeps, d)
		}
	}
	return outIssues, outDeps
}
