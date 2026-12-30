// Package bd is a small, strictly read-only adapter around the Beads CLI.
//
// Every invocation runs `bd --readonly --no-color` and passes fixed arguments
// through exec.CommandContext (never a shell). oriel never writes to a Beads
// database. The CLI is the compatibility boundary: Beads keeps ownership of
// its Dolt schema and oriel only consumes the JSON it prints.
package bd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/matglas/oriel/internal/model"
)

// Error kinds surfaced to the UI.
const (
	KindNotFound   = "not_found"
	KindTimeout    = "timeout"
	KindLocked     = "locked"
	KindPermission = "permission"
	KindInvalid    = "invalid"
	KindVersion    = "version"
	KindParse      = "parse"
	KindUnknown    = "unknown"
)

// Error is a classified bd failure with a human-facing hint.
type Error struct {
	Kind    string
	Message string
	Detail  string
	Hint    string
}

func (e *Error) Error() string {
	if e.Detail != "" {
		return e.Message + ": " + e.Detail
	}
	return e.Message
}

var issueIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidIssueID reports whether id is safe to pass to bd as an issue id.
func ValidIssueID(id string) bool {
	return issueIDPattern.MatchString(id)
}

// DefaultMaxConcurrent is the default number of simultaneous bd processes a
// Runner allows. Embedded Dolt opens are memory-heavy; keeping the fan-out
// small avoids starving the server and timing out under load.
const DefaultMaxConcurrent = 2

// Runner executes read-only bd commands.
type Runner struct {
	Bin           string
	Timeout       time.Duration
	MaxConcurrent int

	semOnce sync.Once
	sem     chan struct{}
}

func (r *Runner) acquire(ctx context.Context) (func(), error) {
	r.semOnce.Do(func() {
		n := r.MaxConcurrent
		if n <= 0 {
			n = DefaultMaxConcurrent
		}
		r.sem = make(chan struct{}, n)
	})
	select {
	case r.sem <- struct{}{}:
		return func() { <-r.sem }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func timeoutError(timeout time.Duration) *Error {
	return &Error{
		Kind:    KindTimeout,
		Message: "bd timed out",
		Detail:  fmt.Sprintf("no answer within %s", timeout),
		Hint:    "An agent may be holding the database busy. The page will retry on the next refresh.",
	}
}

// New returns a Runner using the given bd binary (or "bd" from PATH).
func New(bin string) *Runner {
	if strings.TrimSpace(bin) == "" {
		bin = "bd"
	}
	return &Runner{Bin: bin, Timeout: 20 * time.Second, MaxConcurrent: DefaultMaxConcurrent}
}

// Run executes bd read-only. dir is the project folder (passed as -C); an
// empty dir is only used for version queries.
func (r *Runner) Run(ctx context.Context, dir string, args ...string) ([]byte, error) {
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	release, err := r.acquire(runCtx)
	if err != nil {
		if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
			return nil, timeoutError(timeout)
		}
		return nil, ctx.Err()
	}
	defer release()

	full := []string{"--readonly", "--no-color"}
	if dir != "" {
		full = append(full, "-C", dir)
	}
	full = append(full, args...)

	cmd := exec.CommandContext(runCtx, r.Bin, full...)
	// Do not let a wedged child keep the pipes open after the deadline.
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	if err == nil {
		return stdout.Bytes(), nil
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		return nil, timeoutError(timeout)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var execErr *exec.Error
	var pathErr *os.PathError
	if errors.As(err, &execErr) || (errors.As(err, &pathErr) && errors.Is(pathErr.Err, os.ErrNotExist)) || errors.Is(err, exec.ErrNotFound) {
		return nil, &Error{
			Kind:    KindNotFound,
			Message: "bd binary not found",
			Detail:  err.Error(),
			Hint:    "Install the Beads CLI and make sure bd is on PATH (or set \"bd\" in ~/.config/oriel/config.json).",
		}
	}
	stderrText := strings.TrimSpace(stderr.String())
	return nil, classify(stderrText, err)
}

func classify(stderr string, err error) *Error {
	lower := strings.ToLower(stderr)
	detail := firstUsefulLine(stderr)
	if detail == "" {
		detail = err.Error()
	}
	switch {
	case strings.Contains(lower, "not found") || strings.Contains(lower, "no issues found") || strings.Contains(lower, "does not exist"):
		return &Error{Kind: KindNotFound, Message: "Issue not found", Detail: detail,
			Hint: "The issue may have been deleted or purged, or belongs to another project."}
	case strings.Contains(lower, "no such file") || strings.Contains(lower, "not a beads") || strings.Contains(lower, "no beads"):
		return &Error{Kind: KindInvalid, Message: "Not a readable Beads project", Detail: detail}
	case strings.Contains(lower, "permission denied") || strings.Contains(lower, "operation not permitted"):
		return &Error{Kind: KindPermission, Message: "bd cannot read this project", Detail: detail,
			Hint: "Check that the oriel process can read the project folder and its .beads directory."}
	case strings.Contains(lower, "database is locked") || strings.Contains(lower, "exclusive lock") || strings.Contains(lower, "another process holds"):
		return &Error{Kind: KindLocked, Message: "The Beads database is busy", Detail: detail,
			Hint: "Another bd command is writing. oriel only reads and will retry."}
	case strings.Contains(lower, "schema") && (strings.Contains(lower, "version") || strings.Contains(lower, "skew") || strings.Contains(lower, "newer")):
		return &Error{Kind: KindVersion, Message: "bd version is older than this project's schema", Detail: detail,
			Hint: "Upgrade the bd binary used by oriel to match the project's .beads/.local_version."}
	case strings.Contains(lower, "unknown flag") || strings.Contains(lower, "unknown command"):
		return &Error{Kind: KindVersion, Message: "This bd version does not support a read command oriel needs", Detail: detail,
			Hint: "Upgrade bd to 1.3.4 or newer."}
	default:
		return &Error{Kind: KindUnknown, Message: "bd failed", Detail: detail}
	}
}

func firstUsefulLine(s string) string {
	var fallback string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		if line == "" || strings.HasPrefix(lower, "warning:") ||
			strings.HasPrefix(lower, "fix:") || strings.HasPrefix(lower, "or:") ||
			strings.HasPrefix(lower, "hint:") {
			continue
		}
		if fallback == "" {
			fallback = line
		}
		if strings.Contains(lower, "error") || strings.Contains(lower, "not found") ||
			strings.Contains(lower, "locked") || strings.Contains(lower, "denied") {
			if len(line) > 500 {
				line = line[:500] + "…"
			}
			return line
		}
	}
	if len(fallback) > 500 {
		fallback = fallback[:500] + "…"
	}
	return fallback
}

// Version returns the bd CLI version (e.g. "1.3.4").
func (r *Runner) Version(ctx context.Context) (string, error) {
	out, err := r.Run(ctx, "", "version", "--json")
	if err != nil {
		// Older bd versions do not support --json on version.
		out, err = r.Run(ctx, "", "version")
		if err != nil {
			return "", err
		}
		fields := strings.Fields(strings.TrimSpace(string(out)))
		if len(fields) > 0 {
			return fields[len(fields)-1], nil
		}
		return strings.TrimSpace(string(out)), nil
	}
	var v rawVersion
	if json.Unmarshal(out, &v) == nil && v.Version != "" {
		return v.Version, nil
	}
	return strings.TrimSpace(string(out)), nil
}

// Info returns the project database summary.
func (r *Runner) Info(ctx context.Context, dir string) (model.ProjectInfo, error) {
	out, err := r.Run(ctx, dir, "info", "--json")
	if err != nil {
		return model.ProjectInfo{}, err
	}
	var raw rawInfo
	if err := json.Unmarshal(out, &raw); err != nil {
		return model.ProjectInfo{}, &Error{Kind: KindParse, Message: "Could not parse bd info", Detail: err.Error()}
	}
	return model.ProjectInfo{
		IssueCount:   raw.IssueCount,
		DatabasePath: raw.DatabasePath,
		Mode:         raw.Mode,
	}, nil
}

// Status returns the issue summary counts.
func (r *Runner) Status(ctx context.Context, dir string) (model.Summary, error) {
	out, err := r.Run(ctx, dir, "status", "--json")
	if err != nil {
		return model.Summary{}, err
	}
	var raw rawStatus
	if err := json.Unmarshal(out, &raw); err != nil {
		return model.Summary{}, &Error{Kind: KindParse, Message: "Could not parse bd status", Detail: err.Error()}
	}
	return model.Summary{
		Total:                raw.Summary.Total,
		Open:                 raw.Summary.Open,
		InProgress:           raw.Summary.InProgress,
		Blocked:              raw.Summary.Blocked,
		Deferred:             raw.Summary.Deferred,
		Closed:               raw.Summary.Closed,
		Ready:                raw.Summary.Ready,
		Pinned:               raw.Summary.Pinned,
		EpicsEligible:        raw.Summary.EpicsEligible,
		AverageLeadTimeHours: raw.Summary.AverageLeadTimeHours,
	}, nil
}

func normalizeIssues(out []byte) ([]model.Issue, error) {
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil
	}
	var raws []rawIssue
	if err := json.Unmarshal(out, &raws); err != nil {
		// bd sometimes prints null.
		if strings.TrimSpace(string(out)) == "null" {
			return nil, nil
		}
		return nil, &Error{Kind: KindParse, Message: "Could not parse bd issue JSON", Detail: err.Error()}
	}
	issues := make([]model.Issue, 0, len(raws))
	for _, raw := range raws {
		if in, ok := raw.normalize(); ok {
			issues = append(issues, in)
		}
	}
	return issues, nil
}

// List returns every issue, including closed ones.
func (r *Runner) List(ctx context.Context, dir string) ([]model.Issue, error) {
	out, err := r.Run(ctx, dir, "list", "--json", "--all", "--limit", "0")
	if err != nil {
		return nil, err
	}
	return normalizeIssues(out)
}

// Ready returns open issues with no active blockers.
func (r *Runner) Ready(ctx context.Context, dir string) ([]model.Issue, error) {
	out, err := r.Run(ctx, dir, "ready", "--json", "--limit", "0")
	if err != nil {
		return nil, err
	}
	return normalizeIssues(out)
}

// Blocked returns blocked issues with their blocked_by IDs.
func (r *Runner) Blocked(ctx context.Context, dir string) ([]model.Issue, error) {
	out, err := r.Run(ctx, dir, "blocked", "--json")
	if err != nil {
		return nil, err
	}
	return normalizeIssues(out)
}

// Show returns a full issue, optionally with comments.
func (r *Runner) Show(ctx context.Context, dir, id string) (model.Issue, error) {
	if !ValidIssueID(id) {
		return model.Issue{}, &Error{Kind: KindInvalid, Message: "Invalid issue id", Detail: id}
	}
	out, err := r.Run(ctx, dir, "show", id, "--json", "--include-comments")
	if err != nil {
		return model.Issue{}, err
	}
	var raws []rawIssue
	if err := json.Unmarshal(out, &raws); err != nil {
		return model.Issue{}, &Error{Kind: KindParse, Message: "Could not parse bd show", Detail: err.Error()}
	}
	if len(raws) == 0 {
		return model.Issue{}, &Error{Kind: KindNotFound, Message: "Issue not found", Detail: id}
	}
	issue, ok := raws[0].normalize()
	if !ok {
		return model.Issue{}, &Error{Kind: KindNotFound, Message: "Issue not found", Detail: id}
	}
	return issue, nil
}

// History returns the issue's Dolt commit history.
func (r *Runner) History(ctx context.Context, dir, id string) ([]model.HistoryEntry, error) {
	if !ValidIssueID(id) {
		return nil, &Error{Kind: KindInvalid, Message: "Invalid issue id", Detail: id}
	}
	out, err := r.Run(ctx, dir, "history", id, "--json")
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(out)) == 0 || strings.TrimSpace(string(out)) == "null" {
		return nil, nil
	}
	var raws []rawHistory
	if err := json.Unmarshal(out, &raws); err != nil {
		return nil, &Error{Kind: KindParse, Message: "Could not parse bd history", Detail: err.Error()}
	}
	entries := make([]model.HistoryEntry, 0, len(raws))
	for _, h := range raws {
		issue, _ := h.Issue.normalize()
		entries = append(entries, model.HistoryEntry{
			CommitHash: h.CommitHash,
			Committer:  h.Committer,
			CommitDate: h.CommitDate,
			Issue:      issue,
		})
	}
	return entries, nil
}

// Epics returns epic completion progress.
func (r *Runner) Epics(ctx context.Context, dir string) ([]model.EpicProgress, error) {
	out, err := r.Run(ctx, dir, "epic", "status", "--json")
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(out)) == 0 || strings.TrimSpace(string(out)) == "null" {
		return nil, nil
	}
	var raws []rawEpic
	if err := json.Unmarshal(out, &raws); err != nil {
		return nil, &Error{Kind: KindParse, Message: "Could not parse bd epic status", Detail: err.Error()}
	}
	outEpics := make([]model.EpicProgress, 0, len(raws))
	for _, e := range raws {
		epic, ok := e.Epic.normalize()
		if !ok {
			continue
		}
		outEpics = append(outEpics, model.EpicProgress{
			Epic:             epic,
			TotalChildren:    e.TotalChildren,
			ClosedChildren:   e.ClosedChildren,
			EligibleForClose: e.EligibleForClose,
		})
	}
	return outEpics, nil
}

// Lint returns template/lint findings.
func (r *Runner) Lint(ctx context.Context, dir string) (model.LintReport, error) {
	out, err := r.Run(ctx, dir, "lint", "--json")
	if err != nil {
		return model.LintReport{}, err
	}
	if len(bytes.TrimSpace(out)) == 0 || strings.TrimSpace(string(out)) == "null" {
		return model.LintReport{}, nil
	}
	var raw rawLintReport
	if err := json.Unmarshal(out, &raw); err != nil {
		return model.LintReport{}, &Error{Kind: KindParse, Message: "Could not parse bd lint", Detail: err.Error()}
	}
	report := model.LintReport{Total: raw.Total, Issues: raw.Issues}
	for _, res := range raw.Results {
		report.Results = append(report.Results, model.LintFinding{
			ID: res.ID, Title: res.Title, Type: res.Type, Missing: res.Missing, Warnings: res.Warnings,
		})
	}
	return report, nil
}

// Stale returns issues that have not changed recently.
func (r *Runner) Stale(ctx context.Context, dir string) ([]model.Issue, error) {
	out, err := r.Run(ctx, dir, "stale", "--json")
	if err != nil {
		return nil, err
	}
	return normalizeIssues(out)
}

// Memories returns persistent memory entries, sorted by key.
func (r *Runner) Memories(ctx context.Context, dir string) ([]model.Memory, error) {
	out, err := r.Run(ctx, dir, "memories", "--json")
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(out)) == 0 || strings.TrimSpace(string(out)) == "null" {
		return nil, nil
	}
	// bd memories --json is a key -> text map that also carries a numeric
	// "schema_version" key. Keep only string values.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, &Error{Kind: KindParse, Message: "Could not parse bd memories", Detail: err.Error()}
	}
	memories := make([]model.Memory, 0, len(raw))
	for k, v := range raw {
		var text string
		if err := json.Unmarshal(v, &text); err != nil {
			continue
		}
		memories = append(memories, model.Memory{Key: k, Text: text})
	}
	sortMemories(memories)
	return memories, nil
}

func sortMemories(m []model.Memory) {
	for i := 1; i < len(m); i++ {
		for j := i; j > 0 && strings.ToLower(m[j].Key) < strings.ToLower(m[j-1].Key); j-- {
			m[j], m[j-1] = m[j-1], m[j]
		}
	}
}
