package ui

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/matglas/oriel/internal/bd"
	"github.com/matglas/oriel/internal/graph"
	"github.com/matglas/oriel/internal/model"
)

// ---------- shared view models ----------

type seg struct {
	Label string
	Count int
	Pct   int
	Class string
}

type homeView struct {
	base
	Cards      []model.ProjectCard
	Discovered []model.Discovered
	AddError   string
	AddPath    string
	ScanRoots  string
}

type overviewView struct {
	base
	Snap      *model.Snapshot
	Age       string
	Ready     []model.Issue
	Recent    []model.Issue
	Priority  []seg
	Types     []seg
	EpicRows  []epicRow
	Error     string
	StaleWarn string
}

type epicRow struct {
	Epic    model.EpicProgress
	Percent int
}

type issuesView struct {
	base
	Snap      *model.Snapshot
	Age       string
	Filters   issueFilters
	Issues    []model.Issue
	Total     int
	Options   issueOptions
	HasFilter bool
	Query     string
}

type issueFilters struct {
	Status   string
	Type     string
	Priority string
	Label    string
	Assignee string
	Epic     string
	Q        string
	Ready    bool
}

type issueOptions struct {
	Statuses   []string
	Types      []string
	Priorities []string
	Labels     []string
	Assignees  []string
	Epics      []model.EpicProgress
}

type detailView struct {
	base
	Detail    *model.IssueDetail
	Snap      *model.Snapshot
	Tab       string
	History   []historyRow
	PanelMode bool
}

type historyRow struct {
	Entry   model.HistoryEntry
	Changes []string
}

type graphView struct {
	base
	Nodes     []graphNodeView
	Edges     []graphEdgeView
	Width     int
	Height    int
	ShowAll   bool
	Epic      string
	Focus     string
	Epics     []model.EpicProgress
	Notice    string
	NodeCount int
	EdgeCount int
}

type graphNodeView struct {
	ID       string
	Title    string
	Status   string
	Priority int
	Type     string
	X, Y     int
	W, H     int
	Class    string
	Href     string
}

type graphEdgeView struct {
	From  string
	To    string
	Path  string
	Class string
	Type  string
	Title string
}

type boardView struct {
	base
	Snap             *model.Snapshot
	Age              string
	Columns          []boardColumn
	ShowClosed       bool
	Filters          issueFilters
	Options          issueOptions
	ClosedToggleHref string
}

type boardColumn struct {
	Key    string
	Label  string
	Class  string
	Issues []model.Issue
}

type epicsView struct {
	base
	Snap  *model.Snapshot
	Age   string
	Epics []epicRow
}

type healthPage struct {
	base
	Health *model.HealthView
	Age    string
}

type memoriesView struct {
	base
	Memories []model.Memory
	Query    string
	Age      string
}

// ---------- home ----------

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("fragment") == "cards" {
		v := homeView{
			base:  s.base(r, "Projects", "projects", "home"),
			Cards: s.svc.Cards(r.Context()),
		}
		s.render(w, r, http.StatusOK, "home_cards", v)
		return
	}
	s.renderHome(w, r, http.StatusOK, "", "")
}

func (s *Server) renderHome(w http.ResponseWriter, r *http.Request, status int, addErr, addPath string) {
	ctx := r.Context()
	cards := s.svc.Cards(ctx)
	var discovered []model.Discovered
	for _, d := range s.svc.Discover() {
		if !d.Registered {
			discovered = append(discovered, d)
		}
	}
	v := homeView{
		base:       s.base(r, "Projects", "projects", "home"),
		Cards:      cards,
		Discovered: discovered,
		AddError:   addErr,
		AddPath:    addPath,
		ScanRoots:  strings.Join(s.svc.Roots, ", "),
	}
	s.render(w, r, status, "home.html", v)
}

func (s *Server) handleProjectAdd(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.renderHome(w, r, http.StatusBadRequest, "Invalid form.", "")
		return
	}
	path := strings.TrimSpace(r.FormValue("path"))
	p, err := s.svc.AddProject(r.Context(), path)
	if err != nil {
		msg := err.Error()
		if bdErr := (*bd.Error)(nil); errors.As(err, &bdErr) && bdErr.Hint != "" {
			msg += " — " + bdErr.Hint
		}
		s.renderHome(w, r, http.StatusBadRequest, msg, path)
		return
	}
	http.Redirect(w, r, "/p/"+url.PathEscape(p.ID), http.StatusSeeOther)
}

func (s *Server) handleProjectRemove(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	if id == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if err := s.svc.RemoveProject(id); err != nil {
		s.renderError(w, r, http.StatusBadRequest, "Could not remove project", err.Error())
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) handleProjectPin(w http.ResponseWriter, r *http.Request) {
	id := r.FormValue("id")
	pinned := r.FormValue("pinned") == "1"
	if id != "" {
		_ = s.svc.SetPinned(id, pinned)
	}
	redirectBack(w, r, "/")
}

func redirectBack(w http.ResponseWriter, r *http.Request, fallback string) {
	ref := r.Header.Get("Referer")
	if ref != "" {
		if u, err := url.Parse(ref); err == nil && u.Scheme == "" || (err == nil && (u.Scheme == "http" || u.Scheme == "https")) {
			if u.Host == r.Host && strings.HasPrefix(u.Path, "/") &&
				!strings.HasPrefix(u.Path, "//") && !strings.Contains(u.Path, "\\") {
				http.Redirect(w, r, u.RequestURI(), http.StatusSeeOther)
				return
			}
		}
	}
	http.Redirect(w, r, fallback, http.StatusSeeOther)
}

// ---------- project helpers ----------

// loadSnapState returns the cached snapshot if ready. Otherwise it either
// renders the loading shell (full page) or a pending/error fragment and
// returns false, so the request never waits on bd.
func (s *Server) loadSnapState(w http.ResponseWriter, r *http.Request, active, view, title string) (*model.Snapshot, bool) {
	id := r.PathValue("id")
	if _, ok := s.svc.Project(id); !ok {
		s.notFound(w, r)
		return nil, false
	}
	snap, err, loading := s.svc.SnapshotCached(id)
	if snap != nil {
		return snap, true
	}
	if isFragmentRequest(r) {
		if err != nil {
			s.renderProjectFragmentError(w, r, err)
			return nil, false
		}
		if loading {
			s.renderPending(w)
			return nil, false
		}
		s.renderPending(w)
		return nil, false
	}
	if err != nil {
		s.renderProjectError(w, r, id, err)
		return nil, false
	}
	s.renderShell(w, r, active, view, title)
	return nil, false
}

func projectErrorParts(err error) (title, detail, hint string) {
	title = "Could not read this project"
	detail = err.Error()
	var bdErr *bd.Error
	if errors.As(err, &bdErr) {
		title = bdErr.Message
		if bdErr.Detail != "" {
			detail = bdErr.Detail
		}
		hint = bdErr.Hint
	}
	return title, detail, hint
}

func (s *Server) renderProjectFragmentError(w http.ResponseWriter, r *http.Request, err error) {
	title, detail, hint := projectErrorParts(err)
	s.renderFragmentError(w, r, title, detail, hint)
}

func (s *Server) renderProjectError(w http.ResponseWriter, r *http.Request, id string, err error) {
	base := s.base(r, "Project error", "", "project")
	title, detail, hint := projectErrorParts(err)
	ep := errorPage{base: base, Code: http.StatusBadGateway, Detail: detail, Hint: hint}
	ep.Title = title
	s.render(w, r, http.StatusBadGateway, "error.html", ep)
}

func (s *Server) renderPage(w http.ResponseWriter, r *http.Request, full, region string, data any) {
	if isFragmentRequest(r) {
		s.render(w, r, http.StatusOK, region, data)
		return
	}
	s.render(w, r, http.StatusOK, full, data)
}

func ageLabel(t time.Time) string {
	d := time.Since(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < 2*time.Second:
		return "just now"
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	default:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
}

// ---------- overview ----------

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := s.svc.Project(id)
	if !ok {
		s.notFound(w, r)
		return
	}
	snap, ok := s.loadSnapState(w, r, "overview", "overview", p.Name)
	if !ok {
		return
	}
	sum := snap.Summary
	prioCounts := map[int]int{}
	typeCounts := map[string]int{}
	var ready []model.Issue
	for i := range snap.Issues {
		it := &snap.Issues[i]
		prioCounts[it.Priority]++
		typeCounts[it.Type]++
		if snap.ReadyIDs[it.ID] {
			ready = append(ready, *it)
		}
	}
	sortIssues(ready)
	if len(ready) > 8 {
		ready = ready[:8]
	}
	recent := make([]model.Issue, len(snap.Issues))
	copy(recent, snap.Issues)
	sort.SliceStable(recent, func(i, j int) bool {
		ti, _ := parseTime(recent[i].UpdatedAt)
		tj, _ := parseTime(recent[j].UpdatedAt)
		return ti.After(tj)
	})
	if len(recent) > 8 {
		recent = recent[:8]
	}

	var priority []seg
	for p := 0; p <= 4; p++ {
		if prioCounts[p] == 0 {
			continue
		}
		priority = append(priority, seg{Label: priorityLabel(p), Count: prioCounts[p], Pct: pct(prioCounts[p], len(snap.Issues)), Class: priorityClass(p)})
	}
	var types []seg
	for t, c := range typeCounts {
		types = append(types, seg{Label: typeLabel(t), Count: c, Pct: pct(c, len(snap.Issues)), Class: "t-" + t})
	}
	sort.Slice(types, func(i, j int) bool {
		if types[i].Count != types[j].Count {
			return types[i].Count > types[j].Count
		}
		return types[i].Label < types[j].Label
	})
	var epicRows []epicRow
	for _, e := range snap.Epics {
		epicRows = append(epicRows, epicRow{Epic: e, Percent: pct(e.ClosedChildren, e.TotalChildren)})
	}
	if len(epicRows) > 6 {
		epicRows = epicRows[:6]
	}
	v := overviewView{
		base:     s.base(r, snap.Project.Name, "overview", "overview"),
		Snap:     snap,
		Age:      ageLabel(snap.FetchedAt),
		Ready:    ready,
		Recent:   recent,
		Priority: priority,
		Types:    types,
		EpicRows: epicRows,
		Error:    r.URL.Query().Get("error"),
	}
	if sum.Total == 0 && len(snap.Issues) > 0 {
		v.StaleWarn = "bd status returned no counts; showing counts computed from the issue list."
	}
	s.renderPage(w, r, "overview.html", "overview_region", v)
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, ok := s.svc.Project(id); !ok {
		s.notFound(w, r)
		return
	}
	// Queue the refresh; the page keeps loading data in the background.
	if err := s.svc.Refresh(r.Context(), id); err != nil {
		http.Redirect(w, r, "/p/"+url.PathEscape(id)+"?error="+url.QueryEscape(err.Error()), http.StatusSeeOther)
		return
	}
	redirectBack(w, r, "/p/"+url.PathEscape(id))
}

// ---------- issues ----------

func sortIssues(list []model.Issue) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Priority != list[j].Priority {
			return list[i].Priority < list[j].Priority
		}
		ti, _ := parseTime(list[i].UpdatedAt)
		tj, _ := parseTime(list[j].UpdatedAt)
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return list[i].ID < list[j].ID
	})
}

func parseFilters(r *http.Request) issueFilters {
	q := r.URL.Query()
	return issueFilters{
		Status:   strings.TrimSpace(q.Get("status")),
		Type:     strings.TrimSpace(q.Get("type")),
		Priority: strings.TrimSpace(q.Get("priority")),
		Label:    strings.TrimSpace(q.Get("label")),
		Assignee: strings.TrimSpace(q.Get("assignee")),
		Epic:     strings.TrimSpace(q.Get("epic")),
		Q:        strings.TrimSpace(q.Get("q")),
		Ready:    q.Get("ready") == "1",
	}
}

func (f issueFilters) active() bool {
	return f.Status != "" || f.Type != "" || f.Priority != "" || f.Label != "" || f.Assignee != "" || f.Epic != "" || f.Q != "" || f.Ready
}

func (f issueFilters) query(partial bool) string {
	vals := url.Values{}
	if f.Status != "" {
		vals.Set("status", f.Status)
	}
	if f.Type != "" {
		vals.Set("type", f.Type)
	}
	if f.Priority != "" {
		vals.Set("priority", f.Priority)
	}
	if f.Label != "" {
		vals.Set("label", f.Label)
	}
	if f.Assignee != "" {
		vals.Set("assignee", f.Assignee)
	}
	if f.Epic != "" {
		vals.Set("epic", f.Epic)
	}
	if f.Q != "" {
		vals.Set("q", f.Q)
	}
	if f.Ready {
		vals.Set("ready", "1")
	}
	if partial {
		vals.Set("partial", "1")
	}
	return vals.Encode()
}

func epicDescendants(snap *model.Snapshot, epic string) map[string]bool {
	descendants := map[string]bool{}
	if epic == "" {
		return descendants
	}
	var walk func(id string)
	walk = func(id string) {
		if descendants[id] {
			return
		}
		descendants[id] = true
		for _, c := range snap.Children[id] {
			walk(c)
		}
	}
	walk(epic)
	return descendants
}

func snapshotOptions(snap *model.Snapshot) issueOptions {
	typesSet := map[string]bool{}
	labelsSet := map[string]bool{}
	assigneesSet := map[string]bool{}
	for i := range snap.Issues {
		it := &snap.Issues[i]
		if it.Type != "" {
			typesSet[it.Type] = true
		}
		for _, l := range it.Labels {
			labelsSet[l] = true
		}
		if it.Assignee != "" {
			assigneesSet[it.Assignee] = true
		}
	}
	opts := issueOptions{
		Statuses:   []string{"open", "in_progress", "blocked", "deferred", "closed"},
		Priorities: []string{"P0", "P1", "P2", "P3", "P4"},
		Epics:      snap.Epics,
	}
	for t := range typesSet {
		opts.Types = append(opts.Types, t)
	}
	sort.Strings(opts.Types)
	for l := range labelsSet {
		opts.Labels = append(opts.Labels, l)
	}
	sort.Strings(opts.Labels)
	for a := range assigneesSet {
		opts.Assignees = append(opts.Assignees, a)
	}
	sort.Strings(opts.Assignees)
	return opts
}

func (s *Server) buildIssuesView(r *http.Request, snap *model.Snapshot) issuesView {
	f := parseFilters(r)
	descendants := epicDescendants(snap, f.Epic)
	var filtered []model.Issue
	needle := strings.ToLower(f.Q)
	for i := range snap.Issues {
		it := &snap.Issues[i]
		if f.Status != "" && it.Status != f.Status {
			continue
		}
		if f.Type != "" && it.Type != f.Type {
			continue
		}
		if f.Priority != "" && priorityLabel(it.Priority) != strings.ToUpper(f.Priority) && fmt.Sprintf("%d", it.Priority) != f.Priority {
			continue
		}
		if f.Ready && !snap.ReadyIDs[it.ID] {
			continue
		}
		if f.Label != "" && !containsString(it.Labels, f.Label) {
			continue
		}
		if f.Assignee != "" && it.Assignee != f.Assignee {
			continue
		}
		if f.Epic != "" && !descendants[it.ID] {
			continue
		}
		if needle != "" {
			hay := strings.ToLower(strings.Join([]string{it.ID, it.Title, it.Description, it.Design, it.AcceptanceCriteria, it.Notes, it.Assignee, strings.Join(it.Labels, " ")}, "\n"))
			if !strings.Contains(hay, needle) {
				continue
			}
		}
		filtered = append(filtered, *it)
	}
	sortIssues(filtered)
	return issuesView{
		base:      s.base(r, "Issues", "issues", "issues"),
		Snap:      snap,
		Age:       ageLabel(snap.FetchedAt),
		Filters:   f,
		Issues:    filtered,
		Total:     len(snap.Issues),
		Options:   snapshotOptions(snap),
		HasFilter: f.active(),
		Query:     f.query(false),
	}
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func (s *Server) handleIssues(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, ok := s.svc.Project(id)
	if !ok {
		s.notFound(w, r)
		return
	}
	snap, ok := s.loadSnapState(w, r, "issues", "issues", "Issues")
	if !ok {
		return
	}
	v := s.buildIssuesView(r, snap)
	if r.URL.Query().Get("partial") == "1" {
		s.render(w, r, http.StatusOK, "issues_partial.html", v)
		return
	}
	s.renderPage(w, r, "issues.html", "issues_region", v)
}

// ---------- issue detail ----------

func (s *Server) handleIssue(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	issueID := r.PathValue("issue")
	if _, ok := s.svc.Project(projectID); !ok {
		s.notFound(w, r)
		return
	}
	tab := r.URL.Query().Get("tab")
	withHistory := tab == "history"
	panel := r.URL.Query().Get("panel") == "1"

	detail, err, loading := s.svc.DetailCached(projectID, issueID, withHistory)
	if err != nil {
		code, title, detailText, hint := detailErrorParts(issueID, err)
		if panel {
			http.Error(w, title+": "+detailText, code)
			return
		}
		if isFragmentRequest(r) {
			s.renderFragmentError(w, r, title, detailText, hint)
			return
		}
		ep := errorPage{base: s.base(r, title, "", ""), Code: code, Detail: detailText, Hint: hint}
		ep.Title = title
		s.render(w, r, code, "error.html", ep)
		return
	}
	if loading {
		src := fragmentURL(r)
		if panel {
			if isFragmentRequest(r) {
				s.renderPending(w)
				return
			}
			v := panelLoadingView{base: s.base(r, issueID, "issues", "issue"), IssueID: issueID, AsyncSrc: src}
			s.render(w, r, http.StatusOK, "panel_loading.html", v)
			return
		}
		if isFragmentRequest(r) {
			s.renderPending(w)
			return
		}
		s.renderShell(w, r, "issues", "issue", issueID)
		return
	}
	v := detailView{
		base:      s.base(r, issueID, "issues", "issue"),
		Detail:    detail,
		Snap:      s.svc.Peek(projectID),
		Tab:       tab,
		PanelMode: panel,
	}
	if withHistory {
		v.History = historyRows(detail.History)
	}
	if panel {
		s.render(w, r, http.StatusOK, "panel.html", v)
		return
	}
	s.renderPage(w, r, "detail.html", "detail_region", v)
}

func detailErrorParts(issueID string, err error) (code int, title, detail, hint string) {
	var bdErr *bd.Error
	if errors.As(err, &bdErr) {
		switch bdErr.Kind {
		case bd.KindInvalid:
			return http.StatusBadRequest, "Invalid issue id", "Issue ids contain letters, digits, dots, dashes and underscores only.", ""
		case bd.KindNotFound:
			return http.StatusNotFound, "Issue not found", fmt.Sprintf("%s is not in this project's database.", issueID), ""
		}
	}
	title, detail, hint = projectErrorParts(err)
	return http.StatusBadGateway, title, detail, hint
}

func historyRows(entries []model.HistoryEntry) []historyRow {
	rows := make([]historyRow, len(entries))
	for i, e := range entries {
		rows[i] = historyRow{Entry: e}
		if i+1 < len(entries) {
			rows[i].Changes = diffIssue(entries[i+1].Issue, e.Issue)
		}
	}
	return rows
}

func diffIssue(old, cur model.Issue) []string {
	var out []string
	if old.Title != cur.Title {
		out = append(out, "title changed")
	}
	if old.Status != cur.Status {
		out = append(out, fmt.Sprintf("status %s → %s", old.Status, cur.Status))
	}
	if old.Priority != cur.Priority {
		out = append(out, fmt.Sprintf("priority P%d → P%d", old.Priority, cur.Priority))
	}
	if old.Assignee != cur.Assignee {
		out = append(out, fmt.Sprintf("assignee %q → %q", old.Assignee, cur.Assignee))
	}
	if strings.Join(old.Labels, ",") != strings.Join(cur.Labels, ",") {
		out = append(out, "labels changed")
	}
	if old.Description != cur.Description {
		out = append(out, "description changed")
	}
	if old.Notes != cur.Notes {
		out = append(out, "notes changed")
	}
	if old.Design != cur.Design {
		out = append(out, "design changed")
	}
	if old.AcceptanceCriteria != cur.AcceptanceCriteria {
		out = append(out, "acceptance criteria changed")
	}
	if old.CloseReason != cur.CloseReason {
		out = append(out, "close reason changed")
	}
	if len(out) == 0 {
		out = append(out, "changed")
	}
	return out
}

// ---------- board ----------

func boardFilters(r *http.Request) issueFilters {
	f := parseFilters(r)
	// The board only supports epic, label and type filters; Issues-only
	// params (status, priority, assignee, q, ready) are ignored here.
	return issueFilters{Type: f.Type, Label: f.Label, Epic: f.Epic}
}

func boardToggleHref(projectID string, f issueFilters, showClosed bool) string {
	vals := url.Values{}
	if f.Type != "" {
		vals.Set("type", f.Type)
	}
	if f.Label != "" {
		vals.Set("label", f.Label)
	}
	if f.Epic != "" {
		vals.Set("epic", f.Epic)
	}
	if showClosed {
		vals.Set("closed", "1")
	}
	href := "/p/" + url.PathEscape(projectID) + "/board"
	if q := vals.Encode(); q != "" {
		href += "?" + q
	}
	return href
}

func (s *Server) handleBoard(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, ok := s.svc.Project(id)
	if !ok {
		s.notFound(w, r)
		return
	}
	snap, ok := s.loadSnapState(w, r, "board", "board", "Board")
	if !ok {
		return
	}
	showClosed := r.URL.Query().Get("closed") == "1"
	f := boardFilters(r)
	descendants := epicDescendants(snap, f.Epic)
	cols := map[string][]model.Issue{}
	for i := range snap.Issues {
		it := snap.Issues[i]
		if f.Type != "" && it.Type != f.Type {
			continue
		}
		if f.Label != "" && !containsString(it.Labels, f.Label) {
			continue
		}
		if f.Epic != "" && !descendants[it.ID] {
			continue
		}
		var key string
		switch {
		case it.Status == "closed":
			key = "closed"
		case snap.ReadyIDs[it.ID]:
			key = "ready"
		case it.Status == "in_progress":
			key = "progress"
		case snap.BlockedIDs[it.ID] || it.Status == "blocked":
			key = "blocked"
		case it.Status == "deferred":
			key = "deferred"
		default:
			key = "open"
		}
		cols[key] = append(cols[key], it)
	}
	order := []boardColumn{
		{Key: "ready", Label: "Ready", Class: "col-ready"},
		{Key: "progress", Label: "In progress", Class: "col-progress"},
		{Key: "blocked", Label: "Blocked", Class: "col-blocked"},
		{Key: "open", Label: "Open", Class: "col-open"},
		{Key: "deferred", Label: "Deferred", Class: "col-deferred"},
	}
	if showClosed {
		order = append(order, boardColumn{Key: "closed", Label: "Closed", Class: "col-closed"})
	}
	for i := range order {
		list := cols[order[i].Key]
		sortIssues(list)
		if order[i].Key == "closed" && len(list) > 60 {
			list = list[:60]
		}
		order[i].Issues = list
	}
	v := boardView{
		base:             s.base(r, "Board", "board", "board"),
		Snap:             snap,
		Age:              ageLabel(snap.FetchedAt),
		Columns:          order,
		ShowClosed:       showClosed,
		Filters:          f,
		Options:          snapshotOptions(snap),
		ClosedToggleHref: boardToggleHref(snap.Project.ID, f, !showClosed),
	}
	s.renderPage(w, r, "board.html", "board_region", v)
}

// ---------- epics ----------

func (s *Server) handleEpics(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, ok := s.svc.Project(id)
	if !ok {
		s.notFound(w, r)
		return
	}
	snap, ok := s.loadSnapState(w, r, "epics", "epics", "Epics")
	if !ok {
		return
	}
	var rows []epicRow
	for _, e := range snap.Epics {
		rows = append(rows, epicRow{Epic: e, Percent: pct(e.ClosedChildren, e.TotalChildren)})
	}
	v := epicsView{
		base:  s.base(r, "Epics", "epics", "epics"),
		Snap:  snap,
		Age:   ageLabel(snap.FetchedAt),
		Epics: rows,
	}
	s.renderPage(w, r, "epics.html", "epics_region", v)
}

// ---------- graph ----------

func (s *Server) handleGraph(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, ok := s.svc.Project(id)
	if !ok {
		s.notFound(w, r)
		return
	}
	snap, ok := s.loadSnapState(w, r, "graph", "graph", "Graph")
	if !ok {
		return
	}
	q := r.URL.Query()
	showAll := q.Get("all") == "1"
	epicID := strings.TrimSpace(q.Get("epic"))
	focusID := strings.TrimSpace(q.Get("focus"))

	// Work on a copy: sorting or truncating must never mutate the cached
	// snapshot's Issues slice while other requests range over it.
	issues := append([]model.Issue(nil), snap.Issues...)
	deps := snap.Dependencies
	var notice string
	switch {
	case epicID != "":
		issues, deps = graph.ForEpic(issues, deps, epicID)
		notice = "Showing epic " + epicID + " and its descendants."
	case focusID != "":
		issues, deps = graph.Focus(issues, deps, focusID)
		notice = "Showing the connected component around " + focusID + "."
	case !showAll:
		var open []model.Issue
		for _, it := range issues {
			if it.Status != "closed" {
				open = append(open, it)
			}
		}
		issues = open
		notice = "Showing non-closed issues. Toggle “closed” to include the full graph."
	}
	if len(issues) == 0 {
		notice = "No issues match this graph scope."
	}
	const maxNodes = 250
	if len(issues) > maxNodes {
		sortIssues(issues)
		issues = issues[:maxNodes]
		notice = fmt.Sprintf("Graph is large; showing the first %d issues. Narrow it by epic or focus.", maxNodes)
		// graph.Compute ignores edges whose endpoints are not in the subset,
		// so the retained nodes keep their connections.
	}
	layout := graph.Compute(issues, deps)
	nodeByID := make(map[string]graphNodeView, len(layout.Nodes))
	nodes := make([]graphNodeView, 0, len(layout.Nodes))
	for _, n := range layout.Nodes {
		nv := graphNodeView{
			ID: n.ID, Title: n.Title, Status: n.Status, Priority: n.Priority, Type: n.Type,
			X: n.X, Y: n.Y, W: n.W, H: n.H,
			Class: statusClass(n.Status),
			Href:  "/p/" + url.PathEscape(snap.Project.ID) + "/issues/" + url.PathEscape(n.ID),
		}
		nodeByID[n.ID] = nv
		nodes = append(nodes, nv)
	}
	var edges []graphEdgeView
	for _, e := range layout.Edges {
		from, ok1 := nodeByID[e.From]
		to, ok2 := nodeByID[e.To]
		if !ok1 || !ok2 {
			continue
		}
		// Dependent (right) -> blocker (left). Edges between nodes in the same
		// layer (cycles) still render as a curve.
		x1 := from.X + from.W
		y1 := from.Y + from.H/2
		x2 := to.X
		y2 := to.Y + to.H/2
		if x2 < x1 {
			// Blocker is to the right (cycle or unstable layer): route around.
			mid := (x1 + x2) / 2
			path := fmt.Sprintf("M %d %d C %d %d, %d %d, %d %d", x1, y1, mid, y1, mid, y2, x2, y2)
			edges = append(edges, graphEdgeView{From: e.From, To: e.To, Path: path, Class: "dep-" + e.Type, Type: e.Type, Title: e.Type})
			continue
		}
		dx := x2 - x1
		if dx < 40 {
			dx = 40
		}
		c := dx / 2
		path := fmt.Sprintf("M %d %d C %d %d, %d %d, %d %d", x1, y1, x1+c, y1, x2-c, y2, x2, y2)
		edges = append(edges, graphEdgeView{From: e.From, To: e.To, Path: path, Class: "dep-" + e.Type, Type: e.Type, Title: e.Type})
	}
	v := graphView{
		base:      s.base(r, "Graph", "graph", "graph"),
		Nodes:     nodes,
		Edges:     edges,
		Width:     layout.Width,
		Height:    layout.Height,
		ShowAll:   showAll,
		Epic:      epicID,
		Focus:     focusID,
		Epics:     snap.Epics,
		Notice:    notice,
		NodeCount: len(nodes),
		EdgeCount: len(edges),
	}
	s.renderPage(w, r, "graph.html", "graph_region", v)
}

// ---------- health ----------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	_, ok := s.svc.Project(projectID)
	if !ok {
		s.notFound(w, r)
		return
	}
	hv, err, loading := s.svc.HealthCached(projectID)
	if hv == nil {
		if isFragmentRequest(r) {
			if err != nil {
				s.renderProjectFragmentError(w, r, err)
				return
			}
			s.renderPending(w)
			return
		}
		if err != nil {
			s.renderProjectError(w, r, projectID, err)
			return
		}
		if loading {
			s.renderShell(w, r, "health", "health", "Health")
			return
		}
		s.renderPending(w)
		return
	}
	v := healthPage{
		base:   s.base(r, "Health", "health", "health"),
		Health: hv,
		Age:    ageLabel(hv.FetchedAt),
	}
	s.renderPage(w, r, "health.html", "health_region", v)
}

// ---------- memories ----------

func (s *Server) handleMemories(w http.ResponseWriter, r *http.Request) {
	projectID := r.PathValue("id")
	_, ok := s.svc.Project(projectID)
	if !ok {
		s.notFound(w, r)
		return
	}
	memories, err, loading := s.svc.MemoriesCached(projectID)
	if loading && memories == nil {
		if isFragmentRequest(r) {
			s.renderPending(w)
			return
		}
		s.renderShell(w, r, "memories", "memories", "Memories")
		return
	}
	if err != nil && memories == nil {
		if isFragmentRequest(r) {
			s.renderProjectFragmentError(w, r, err)
			return
		}
		s.renderProjectError(w, r, projectID, err)
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query != "" {
		n := strings.ToLower(query)
		var filtered []model.Memory
		for _, m := range memories {
			if strings.Contains(strings.ToLower(m.Key), n) || strings.Contains(strings.ToLower(m.Text), n) {
				filtered = append(filtered, m)
			}
		}
		memories = filtered
	}
	v := memoriesView{
		base:     s.base(r, "Memories", "memories", "memories"),
		Memories: memories,
		Query:    query,
		Age:      "just now",
	}
	s.renderPage(w, r, "memories.html", "memories_region", v)
}
