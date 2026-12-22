package bd

import (
	"encoding/json"
	"strings"

	"github.com/matglas/oriel/internal/model"
)

// rawIssue is the JSON shape returned by `bd list`, `bd show`, `bd ready`,
// `bd blocked` and `bd stale`. Only the fields oriel renders are modeled.
type rawIssue struct {
	ID                 string          `json:"id"`
	Title              string          `json:"title"`
	Description        string          `json:"description"`
	Design             string          `json:"design"`
	AcceptanceCriteria string          `json:"acceptance_criteria"`
	Notes              string          `json:"notes"`
	SpecID             string          `json:"spec_id"`
	Status             string          `json:"status"`
	Priority           int             `json:"priority"`
	IssueType          string          `json:"issue_type"`
	IsBlocked          bool            `json:"is_blocked"`
	Assignee           string          `json:"assignee"`
	Owner              string          `json:"owner"`
	EstimatedMinutes   int             `json:"estimated_minutes"`
	CreatedAt          string          `json:"created_at"`
	CreatedBy          string          `json:"created_by"`
	UpdatedAt          string          `json:"updated_at"`
	StartedAt          string          `json:"started_at"`
	ClosedAt           string          `json:"closed_at"`
	CloseReason        string          `json:"close_reason"`
	DueAt              string          `json:"due_at"`
	DeferUntil         string          `json:"defer_until"`
	ExternalRef        string          `json:"external_ref"`
	Labels             []string        `json:"labels"`
	Parent             string          `json:"parent"`
	Dependencies       []rawDependency `json:"dependencies"`
	Comments           []rawComment    `json:"comments"`
	BlockedBy          []string        `json:"blocked_by"`
	BlockedByCount     int             `json:"blocked_by_count"`
	DependencyCount    int             `json:"dependency_count"`
	DependentCount     int             `json:"dependent_count"`
	CommentCount       int             `json:"comment_count"`
	Revision           string          `json:"revision"`
	Metadata           json.RawMessage `json:"metadata"`
}

// rawDependency covers both the edge form returned by `bd list` (issue_id /
// depends_on_id / type) and the nested issue form returned by `bd show`
// (id / dependency_type).
type rawDependency struct {
	IssueID        string `json:"issue_id"`
	DependsOnID    string `json:"depends_on_id"`
	Type           string `json:"type"`
	CreatedAt      string `json:"created_at"`
	CreatedBy      string `json:"created_by"`
	ID             string `json:"id"`
	DependencyType string `json:"dependency_type"`
}

type rawComment struct {
	ID        string `json:"id"`
	IssueID   string `json:"issue_id"`
	Author    string `json:"author"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
	Source    string `json:"source"`
}

type rawStatus struct {
	Summary rawSummary `json:"summary"`
}

type rawSummary struct {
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

type rawEpic struct {
	Epic             rawIssue `json:"epic"`
	TotalChildren    int      `json:"total_children"`
	ClosedChildren   int      `json:"closed_children"`
	EligibleForClose bool     `json:"eligible_for_close"`
}

type rawLintReport struct {
	Total   int             `json:"total"`
	Issues  int             `json:"issues"`
	Results []rawLintResult `json:"results"`
}

type rawLintResult struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Type     string   `json:"type"`
	Missing  []string `json:"missing"`
	Warnings int      `json:"warnings"`
}

type rawInfo struct {
	IssueCount   int    `json:"issue_count"`
	DatabasePath string `json:"database_path"`
	Mode         string `json:"mode"`
}

type rawVersion struct {
	Version string `json:"version"`
	Branch  string `json:"branch"`
	Build   string `json:"build"`
}

type rawHistory struct {
	CommitHash string   `json:"CommitHash"`
	Committer  string   `json:"Committer"`
	CommitDate string   `json:"CommitDate"`
	Issue      rawIssue `json:"Issue"`
}

// normalize converts a raw bd issue into the model shape. It returns false
// for entries that have no id (bd occasionally emits null or empty rows).
func (r rawIssue) normalize() (model.Issue, bool) {
	if strings.TrimSpace(r.ID) == "" {
		return model.Issue{}, false
	}
	out := model.Issue{
		ID:                 r.ID,
		Title:              r.Title,
		Description:        r.Description,
		Design:             r.Design,
		AcceptanceCriteria: r.AcceptanceCriteria,
		Notes:              r.Notes,
		SpecID:             r.SpecID,
		Status:             r.Status,
		Priority:           r.Priority,
		Type:               r.IssueType,
		Assignee:           r.Assignee,
		Owner:              r.Owner,
		Labels:             r.Labels,
		Parent:             r.Parent,
		CreatedAt:          r.CreatedAt,
		CreatedBy:          r.CreatedBy,
		UpdatedAt:          r.UpdatedAt,
		StartedAt:          r.StartedAt,
		ClosedAt:           r.ClosedAt,
		CloseReason:        r.CloseReason,
		DueAt:              r.DueAt,
		DeferUntil:         r.DeferUntil,
		ExternalRef:        r.ExternalRef,
		EstimateMinutes:    r.EstimatedMinutes,
		BlockedBy:          r.BlockedBy,
		BlockedByCount:     r.BlockedByCount,
		DependencyCount:    r.DependencyCount,
		DependentCount:     r.DependentCount,
		CommentCount:       r.CommentCount,
		Revision:           r.Revision,
	}
	if len(r.Metadata) > 0 && string(r.Metadata) != "null" {
		var m any
		if json.Unmarshal(r.Metadata, &m) == nil {
			out.Metadata = m
		}
	}
	for _, d := range r.Dependencies {
		dep := model.Dependency{
			IssueID:     d.IssueID,
			DependsOnID: d.DependsOnID,
			Type:        d.Type,
			CreatedAt:   d.CreatedAt,
			CreatedBy:   d.CreatedBy,
		}
		if dep.Type == "" {
			dep.Type = d.DependencyType
		}
		if dep.IssueID == "" {
			dep.IssueID = r.ID
		}
		if dep.DependsOnID == "" && d.ID != "" && d.ID != r.ID {
			dep.DependsOnID = d.ID
		}
		if dep.Type == "" && d.DependencyType != "" {
			dep.Type = d.DependencyType
		}
		if dep.DependsOnID != "" {
			out.Dependencies = append(out.Dependencies, dep)
		}
	}
	for _, c := range r.Comments {
		out.Comments = append(out.Comments, model.Comment{
			ID:        c.ID,
			Author:    c.Author,
			Text:      c.Text,
			CreatedAt: c.CreatedAt,
			Source:    c.Source,
		})
	}
	return out, true
}
