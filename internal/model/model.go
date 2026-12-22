// Package model holds the normalized data types shared by the bd adapter,
// the service layer and the UI. Nothing in this package talks to the
// filesystem or to the bd CLI.
package model

import "time"

// Project is one registered Beads project folder.
type Project struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	AddedAt time.Time `json:"added_at"`
	Pinned  bool      `json:"pinned,omitempty"`
}

// Dependency is one edge in the issue graph.
type Dependency struct {
	IssueID     string `json:"issue_id"`
	DependsOnID string `json:"depends_on_id"`
	Type        string `json:"type"`
	CreatedAt   string `json:"created_at,omitempty"`
	CreatedBy   string `json:"created_by,omitempty"`
}

// Comment is one comment on an issue.
type Comment struct {
	ID        string `json:"id"`
	Author    string `json:"author"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at,omitempty"`
	Source    string `json:"source,omitempty"`
}

// Issue is a normalized bead. It mirrors the fields bd returns for
// `bd list --json` and `bd show --json`.
type Issue struct {
	ID                 string       `json:"id"`
	Title              string       `json:"title"`
	Description        string       `json:"description,omitempty"`
	Design             string       `json:"design,omitempty"`
	AcceptanceCriteria string       `json:"acceptance_criteria,omitempty"`
	Notes              string       `json:"notes,omitempty"`
	SpecID             string       `json:"spec_id,omitempty"`
	Status             string       `json:"status"`
	Priority           int          `json:"priority"`
	Type               string       `json:"issue_type"`
	Assignee           string       `json:"assignee,omitempty"`
	Owner              string       `json:"owner,omitempty"`
	Labels             []string     `json:"labels,omitempty"`
	Parent             string       `json:"parent,omitempty"`
	CreatedAt          string       `json:"created_at,omitempty"`
	CreatedBy          string       `json:"created_by,omitempty"`
	UpdatedAt          string       `json:"updated_at,omitempty"`
	StartedAt          string       `json:"started_at,omitempty"`
	ClosedAt           string       `json:"closed_at,omitempty"`
	CloseReason        string       `json:"close_reason,omitempty"`
	DueAt              string       `json:"due_at,omitempty"`
	DeferUntil         string       `json:"defer_until,omitempty"`
	ExternalRef        string       `json:"external_ref,omitempty"`
	EstimateMinutes    int          `json:"estimated_minutes,omitempty"`
	Metadata           any          `json:"metadata,omitempty"`
	Dependencies       []Dependency `json:"dependencies,omitempty"`
	Comments           []Comment    `json:"comments,omitempty"`
	BlockedBy          []string     `json:"blocked_by,omitempty"`
	BlockedByCount     int          `json:"blocked_by_count,omitempty"`
	DependencyCount    int          `json:"dependency_count,omitempty"`
	DependentCount     int          `json:"dependent_count,omitempty"`
	CommentCount       int          `json:"comment_count,omitempty"`
	Revision           string       `json:"revision,omitempty"`
}

// Summary mirrors the `summary` object of `bd status --json`.
type Summary struct {
	Total                int     `json:"total_issues"`
	Open                 int     `json:"open_issues"`
	InProgress           int     `json:"in_progress_issues"`
	Blocked              int     `json:"blocked_issues"`
	Deferred             int     `json:"deferred_issues"`
	Closed               int     `json:"closed_issues"`
	Ready                int     `json:"ready_issues"`
	Pinned               int     `json:"pinned_issues"`
	EpicsEligible        int     `json:"epics_eligible_for_closure"`
	AverageLeadTimeHours float64 `json:"average_lead_time_hours"`
}

// EpicProgress mirrors one item of `bd epic status --json`.
type EpicProgress struct {
	Epic             Issue `json:"epic"`
	TotalChildren    int   `json:"total_children"`
	ClosedChildren   int   `json:"closed_children"`
	EligibleForClose bool  `json:"eligible_for_close"`
}

// LintFinding mirrors one item of `bd lint --json`.
type LintFinding struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Type     string   `json:"type"`
	Missing  []string `json:"missing"`
	Warnings int      `json:"warnings"`
}

// LintReport mirrors `bd lint --json`.
type LintReport struct {
	Total   int           `json:"total"`
	Issues  int           `json:"issues"`
	Results []LintFinding `json:"results"`
}

// HistoryEntry mirrors one entry of `bd history --json`. bd uses capitalized
// keys at the top level and the ordinary issue shape nested under Issue.
type HistoryEntry struct {
	CommitHash string `json:"CommitHash"`
	Committer  string `json:"Committer"`
	CommitDate string `json:"CommitDate"`
	Issue      Issue  `json:"Issue"`
}

// ProjectInfo is what `bd info --json` plus .beads metadata tells us about a
// project.
type ProjectInfo struct {
	IssueCount   int    `json:"issue_count"`
	DatabasePath string `json:"database_path"`
	Mode         string `json:"mode"`
	Backend      string `json:"backend,omitempty"`
	DoltMode     string `json:"dolt_mode,omitempty"`
	Database     string `json:"dolt_database,omitempty"`
	ProjectID    string `json:"project_id,omitempty"`
	LocalVersion string `json:"local_version,omitempty"`
}

// IssueRef is a compact reference used in detail panels and graphs.
type IssueRef struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Priority int    `json:"priority"`
	Type     string `json:"type"`
}

// Snapshot is the cached, read-only view of one project.
type Snapshot struct {
	Project   Project   `json:"project"`
	FetchedAt time.Time `json:"fetched_at"`
	// Revision is a content hash of the visible snapshot data. It changes
	// only when the project's state changes, not on every refetch.
	Revision     string              `json:"revision,omitempty"`
	Summary      Summary             `json:"summary"`
	Issues       []Issue             `json:"issues"`
	ByID         map[string]*Issue   `json:"-"`
	Dependencies []Dependency        `json:"dependencies"`
	Children     map[string][]string `json:"children,omitempty"`
	BlockedBy    map[string][]string `json:"blocked_by,omitempty"`
	Blocking     map[string][]string `json:"blocking,omitempty"`
	ReadyIDs     map[string]bool     `json:"ready_ids,omitempty"`
	BlockedIDs   map[string]bool     `json:"blocked_ids,omitempty"`
	Epics        []EpicProgress      `json:"epics,omitempty"`
}

// IssueDetail is the full view of a single issue plus cross-references from
// the snapshot.
type IssueDetail struct {
	Project   Project        `json:"project"`
	Issue     Issue          `json:"issue"`
	Parent    *IssueRef      `json:"parent,omitempty"`
	Children  []IssueRef     `json:"children,omitempty"`
	BlockedBy []IssueRef     `json:"blocked_by,omitempty"`
	Blocks    []IssueRef     `json:"blocks,omitempty"`
	History   []HistoryEntry `json:"history,omitempty"`
}

// HealthView is what the health page shows.
type HealthView struct {
	Info      ProjectInfo `json:"info"`
	BDVersion string      `json:"bd_version"`
	Lint      LintReport  `json:"lint"`
	Stale     []Issue     `json:"stale"`
	Warnings  []string    `json:"warnings,omitempty"`
	FetchedAt time.Time   `json:"fetched_at"`
}

// ProjectCard is the home-page summary of a project.
type ProjectCard struct {
	Project  Project   `json:"project"`
	Snapshot *Snapshot `json:"snapshot,omitempty"`
	Error    string    `json:"error,omitempty"`
	Loading  bool      `json:"loading,omitempty"`
}

// Discovered is a Beads project folder found under a configured root.
type Discovered struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Registered bool   `json:"registered"`
}

// Memory is one persistent memory entry.
type Memory struct {
	Key  string `json:"key"`
	Text string `json:"text"`
}
