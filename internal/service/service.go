// Package service coordinates the registry, the read-only bd adapter and the
// in-memory snapshot cache. Pages are served from cached snapshots; a stale
// snapshot is refreshed in the background so the UI never waits on bd once a
// project is warm.
package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/matglas/oriel/internal/bd"
	"github.com/matglas/oriel/internal/config"
	"github.com/matglas/oriel/internal/model"
	"github.com/matglas/oriel/internal/projects"
)

func hasBeadsMeta(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".beads", "metadata.json"))
	return err == nil
}

// Service is the application core used by the HTTP UI and the CLI.
type Service struct {
	Reg       *projects.Registry
	BD        *bd.Runner
	Roots     []string
	TTL       time.Duration // snapshot freshness target
	DetailTTL time.Duration

	mu      sync.Mutex
	entries map[string]*snapEntry
	details map[string]*detailEntry
	aux     map[string]*auxEntry
	version string
	verAt   time.Time
}

type snapEntry struct {
	mu         sync.Mutex
	snap       *model.Snapshot
	at         time.Time
	err        error
	loading    chan struct{}
	refreshing bool
}

type detailEntry struct {
	mu   sync.Mutex
	data *model.IssueDetail
	at   time.Time
	err  error
}

type auxEntry struct {
	mu  sync.Mutex
	val any
	at  time.Time
	err error
}

// New builds a Service.
func New(reg *projects.Registry, runner *bd.Runner, roots []string) *Service {
	return &Service{
		Reg:       reg,
		BD:        runner,
		Roots:     roots,
		TTL:       5 * time.Second,
		DetailTTL: 20 * time.Second,
		entries:   map[string]*snapEntry{},
		details:   map[string]*detailEntry{},
		aux:       map[string]*auxEntry{},
	}
}

// Projects returns the registered projects.
func (s *Service) Projects() []model.Project { return s.Reg.List() }

// Project returns one registered project.
func (s *Service) Project(id string) (model.Project, bool) { return s.Reg.Get(id) }

// Discover returns unregistered and registered Beads folders under the roots.
func (s *Service) Discover() []model.Discovered {
	return projects.Discover(s.Roots, s.Reg.List())
}

// AddProject validates a folder with bd and registers it. The path may start
// with ~, may be absolute, or may be a folder name relative to one of the
// configured scan roots.
func (s *Service) AddProject(ctx context.Context, path string) (model.Project, error) {
	raw := strings.Trim(strings.TrimSpace(path), "\"'")
	if raw == "" {
		return model.Project{}, errors.New("path is required")
	}
	home, _ := os.UserHomeDir()
	raw = config.ExpandHome(raw, home)
	if !filepath.IsAbs(raw) {
		// A bare folder name resolves against the configured roots first.
		for _, root := range s.Roots {
			candidate := filepath.Join(root, raw)
			if hasBeadsMeta(candidate) {
				raw = candidate
				break
			}
		}
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return model.Project{}, err
	}
	abs = filepath.Clean(abs)
	if _, ok := s.Reg.FindByPath(abs); ok {
		return model.Project{}, fmt.Errorf("%s is already registered", abs)
	}
	if !hasBeadsMeta(abs) {
		if _, err := os.Stat(abs); err != nil {
			return model.Project{}, fmt.Errorf("folder not found: %s", abs)
		}
		// A parent folder may contain Beads projects one level down; point
		// at them instead of a generic "not a project" error.
		var nested []string
		for _, d := range projects.Discover([]string{abs}, nil) {
			if d.Path != abs {
				nested = append(nested, d.Path)
			}
		}
		if len(nested) > 0 {
			if len(nested) > 4 {
				nested = nested[:4]
			}
			return model.Project{}, fmt.Errorf("%s is not itself a Beads project; it contains: %s", abs, strings.Join(nested, ", "))
		}
		return model.Project{}, fmt.Errorf("%s does not contain .beads/metadata.json", abs)
	}
	if _, err := s.BD.Info(ctx, abs); err != nil {
		return model.Project{}, err
	}
	p, err := s.Reg.Add(abs)
	if err != nil {
		return model.Project{}, err
	}
	// Warm the snapshot in the background; the caller does not wait.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = s.refreshNow(ctx, p.ID)
	}()
	return p, nil
}

// RemoveProject unregisters a project and drops its cache.
func (s *Service) RemoveProject(id string) error {
	if err := s.Reg.Remove(id); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.entries, id)
	for k := range s.details {
		if strings.HasPrefix(k, id+"/") {
			delete(s.details, k)
		}
	}
	for k := range s.aux {
		if strings.HasSuffix(k, ":"+id) {
			delete(s.aux, k)
		}
	}
	s.mu.Unlock()
	return nil
}

// SetPinned pins or unpins a project.
func (s *Service) SetPinned(id string, pinned bool) error {
	return s.Reg.SetPinned(id, pinned)
}

func (s *Service) entry(id string) *snapEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[id]
	if !ok {
		e = &snapEntry{}
		s.entries[id] = e
	}
	return e
}

// Snapshot returns the cached snapshot for a project. If no snapshot exists
// yet it loads one synchronously; if the cached one is older than TTL it is
// returned immediately and refreshed in the background.
func (s *Service) Snapshot(ctx context.Context, id string) (*model.Snapshot, error) {
	p, ok := s.Reg.Get(id)
	if !ok {
		return nil, fmt.Errorf("no project with id %q", id)
	}
	e := s.entry(id)

	e.mu.Lock()
	if e.snap != nil {
		stale := time.Since(e.at) > s.TTL
		snap := e.snap
		e.mu.Unlock()
		if stale {
			s.kickRefresh(id)
		}
		return snap, nil
	}
	if e.loading != nil {
		ch := e.loading
		e.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.snap != nil {
			return e.snap, nil
		}
		if e.err != nil {
			return nil, e.err
		}
		return nil, errors.New("snapshot unavailable")
	}
	ch := make(chan struct{})
	e.loading = ch
	e.mu.Unlock()

	snap, err := s.fetchSnapshot(ctx, p)

	e.mu.Lock()
	if err == nil {
		e.snap = snap
		e.at = time.Now()
		e.err = nil
	} else {
		e.err = err
	}
	e.loading = nil
	close(ch)
	e.mu.Unlock()
	return snap, err
}

// Peek returns the cached snapshot without creating an entry or triggering a
// refresh. Unknown projects return nil.
func (s *Service) Peek(id string) *model.Snapshot {
	s.mu.Lock()
	e := s.entries[id]
	s.mu.Unlock()
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.snap
}

// Refresh forces a synchronous refresh of one project (the UI refresh button)
// and drops that project's derived caches (details, health, memories).
func (s *Service) Refresh(ctx context.Context, id string) (*model.Snapshot, error) {
	if _, ok := s.Reg.Get(id); !ok {
		return nil, fmt.Errorf("no project with id %q", id)
	}
	snap, err := s.refreshNow(ctx, id)
	if err == nil {
		s.mu.Lock()
		for k := range s.details {
			if strings.HasPrefix(k, id+"/") {
				delete(s.details, k)
			}
		}
		for k := range s.aux {
			if strings.HasSuffix(k, ":"+id) {
				delete(s.aux, k)
			}
		}
		s.mu.Unlock()
	}
	return snap, err
}

func (s *Service) refreshNow(ctx context.Context, id string) (*model.Snapshot, error) {
	p, ok := s.Reg.Get(id)
	if !ok {
		return nil, fmt.Errorf("no project with id %q", id)
	}
	e := s.entry(id)
	e.mu.Lock()
	ch := e.loading
	if ch != nil {
		e.mu.Unlock()
		// Another load is already in flight; wait for it then read.
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.err != nil {
			return nil, e.err
		}
		if e.snap != nil {
			return e.snap, nil
		}
		return nil, errors.New("snapshot unavailable")
	}
	ch = make(chan struct{})
	e.loading = ch
	e.mu.Unlock()

	snap, err := s.fetchSnapshot(ctx, p)

	e.mu.Lock()
	if err == nil {
		e.snap = snap
		e.at = time.Now()
		e.err = nil
	} else {
		e.err = err
	}
	e.loading = nil
	close(ch)
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return snap, nil
}

// Prewarm starts background snapshot loads for all registered projects.
func (s *Service) Prewarm() {
	for _, p := range s.Reg.List() {
		p := p
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			_, _ = s.Snapshot(ctx, p.ID)
		}()
	}
}

func (s *Service) fetchSnapshot(ctx context.Context, p model.Project) (*model.Snapshot, error) {
	type listRes struct {
		issues []model.Issue
		err    error
	}
	type statusRes struct {
		summary model.Summary
		err     error
	}
	lch := make(chan listRes, 1)
	sch := make(chan statusRes, 1)
	go func() {
		issues, err := s.BD.List(ctx, p.Path)
		lch <- listRes{issues, err}
	}()
	go func() {
		sum, err := s.BD.Status(ctx, p.Path)
		sch <- statusRes{sum, err}
	}()
	lr := <-lch
	sr := <-sch
	if lr.err != nil {
		return nil, lr.err
	}
	snap := buildSnapshot(p, lr.issues, sr.summary)
	if sr.err != nil {
		// The list is the essential data; keep going with computed counts when
		// bd status failed.
		snap.Summary = computedSummary(snap)
	}
	return snap, nil
}

func buildSnapshot(p model.Project, issues []model.Issue, summary model.Summary) *model.Snapshot {
	snap := &model.Snapshot{
		Project:      p,
		FetchedAt:    time.Now().UTC(),
		Summary:      summary,
		Issues:       issues,
		ByID:         make(map[string]*model.Issue, len(issues)),
		Children:     map[string][]string{},
		BlockedBy:    map[string][]string{},
		Blocking:     map[string][]string{},
		ReadyIDs:     map[string]bool{},
		BlockedIDs:   map[string]bool{},
		Dependencies: []model.Dependency{},
	}
	for i := range snap.Issues {
		it := &snap.Issues[i]
		snap.ByID[it.ID] = it
	}
	blockingTypes := map[string]bool{"blocks": true, "conditional-blocks": true, "waits-for": true}
	seenDep := map[string]bool{}
	for i := range snap.Issues {
		it := &snap.Issues[i]
		if it.Parent != "" {
			snap.Children[it.Parent] = appendUnique(snap.Children[it.Parent], it.ID)
		}
		for _, d := range it.Dependencies {
			if d.DependsOnID == "" || d.IssueID == "" {
				continue
			}
			key := d.IssueID + "\x00" + d.DependsOnID + "\x00" + d.Type
			if seenDep[key] {
				continue
			}
			seenDep[key] = true
			snap.Dependencies = append(snap.Dependencies, d)
			if d.Type == "parent-child" {
				snap.Children[d.DependsOnID] = appendUnique(snap.Children[d.DependsOnID], d.IssueID)
				continue
			}
			if !blockingTypes[d.Type] {
				continue
			}
			target := snap.ByID[d.DependsOnID]
			blockerOpen := target == nil || target.Status != "closed"
			// A closed dependent is not blocked; only active issues are.
			if d.IssueID == it.ID && blockerOpen && it.Status != "closed" {
				snap.BlockedBy[it.ID] = appendUnique(snap.BlockedBy[it.ID], d.DependsOnID)
				snap.Blocking[d.DependsOnID] = appendUnique(snap.Blocking[d.DependsOnID], it.ID)
				snap.BlockedIDs[it.ID] = true
			}
		}
	}
	for i := range snap.Issues {
		it := &snap.Issues[i]
		if it.Status == "open" && !snap.BlockedIDs[it.ID] {
			snap.ReadyIDs[it.ID] = true
		}
	}
	snap.Epics = computeEpics(snap)
	if summary.Total == 0 && len(snap.Issues) > 0 && summary.Open == 0 && summary.Closed == 0 {
		snap.Summary = computedSummary(snap)
	}
	snap.Revision = revisionHash(snap)
	return snap
}

// revisionHash covers the visible content only, not fetch timestamps, so an
// unchanged project does not look different on every background refresh.
func revisionHash(snap *model.Snapshot) string {
	data, err := json.Marshal(struct {
		Summary      model.Summary        `json:"summary"`
		Issues       []model.Issue        `json:"issues"`
		Dependencies []model.Dependency   `json:"dependencies"`
		Epics        []model.EpicProgress `json:"epics"`
	}{snap.Summary, snap.Issues, snap.Dependencies, snap.Epics})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func computedSummary(snap *model.Snapshot) model.Summary {
	sum := model.Summary{Total: len(snap.Issues)}
	blocked := map[string]bool{}
	for _, it := range snap.Issues {
		switch it.Status {
		case "open":
			sum.Open++
		case "in_progress":
			sum.InProgress++
		case "blocked":
			blocked[it.ID] = true
		case "deferred":
			sum.Deferred++
		case "closed":
			sum.Closed++
		}
	}
	for id := range snap.BlockedIDs {
		blocked[id] = true
	}
	sum.Blocked = len(blocked)
	sum.Ready = len(snap.ReadyIDs)
	return sum
}

func computeEpics(snap *model.Snapshot) []model.EpicProgress {
	var epics []model.EpicProgress
	for i := range snap.Issues {
		it := &snap.Issues[i]
		if it.Type != "epic" {
			continue
		}
		children := snap.Children[it.ID]
		if len(children) == 0 && it.Status == "closed" {
			continue
		}
		closed := 0
		for _, cid := range children {
			if c := snap.ByID[cid]; c != nil && c.Status == "closed" {
				closed++
			}
		}
		epics = append(epics, model.EpicProgress{
			Epic:             *it,
			TotalChildren:    len(children),
			ClosedChildren:   closed,
			EligibleForClose: len(children) > 0 && closed == len(children) && it.Status != "closed",
		})
	}
	sort.SliceStable(epics, func(i, j int) bool {
		if epics[i].Epic.Status == "closed" {
			return false
		}
		if epics[j].Epic.Status == "closed" {
			return true
		}
		return epics[i].Epic.Priority < epics[j].Epic.Priority
	})
	return epics
}

func refOf(it *model.Issue) model.IssueRef {
	return model.IssueRef{ID: it.ID, Title: it.Title, Status: it.Status, Priority: it.Priority, Type: it.Type}
}

func (s *Service) refList(snap *model.Snapshot, ids []string) []model.IssueRef {
	out := make([]model.IssueRef, 0, len(ids))
	for _, id := range ids {
		if it := snap.ByID[id]; it != nil {
			out = append(out, refOf(it))
		} else {
			out = append(out, model.IssueRef{ID: id, Title: "(not in current snapshot)"})
		}
	}
	return out
}

// Detail returns a full issue plus cross references and optional history.
func (s *Service) Detail(ctx context.Context, projectID, issueID string, withHistory bool) (*model.IssueDetail, error) {
	p, ok := s.Reg.Get(projectID)
	if !ok {
		return nil, fmt.Errorf("no project with id %q", projectID)
	}
	key := projectID + "/" + issueID
	if !withHistory {
		s.mu.Lock()
		de := s.details[key]
		s.mu.Unlock()
		if de != nil {
			de.mu.Lock()
			if de.data != nil && time.Since(de.at) < s.DetailTTL {
				d := de.data
				de.mu.Unlock()
				return d, nil
			}
			de.mu.Unlock()
		}
	}
	issue, err := s.BD.Show(ctx, p.Path, issueID)
	if err != nil {
		return nil, err
	}
	snap, snapErr := s.Snapshot(ctx, projectID)
	detail := &model.IssueDetail{Project: p, Issue: issue}
	if snapErr == nil && snap != nil {
		if issue.Parent != "" {
			if parent := snap.ByID[issue.Parent]; parent != nil {
				ref := refOf(parent)
				detail.Parent = &ref
			} else {
				detail.Parent = &model.IssueRef{ID: issue.Parent}
			}
		}
		detail.Children = s.refList(snap, snap.Children[issue.ID])
		detail.BlockedBy = s.refList(snap, snap.BlockedBy[issue.ID])
		detail.Blocks = s.refList(snap, snap.Blocking[issue.ID])
		if len(detail.BlockedBy) == 0 && len(issue.BlockedBy) > 0 {
			detail.BlockedBy = s.refList(snap, issue.BlockedBy)
		}
	}
	if withHistory {
		hist, err := s.BD.History(ctx, p.Path, issueID)
		if err != nil {
			return nil, err
		}
		detail.History = hist
	} else {
		s.mu.Lock()
		de := s.details[key]
		if de == nil {
			de = &detailEntry{}
			s.details[key] = de
		}
		s.mu.Unlock()
		de.mu.Lock()
		de.data = detail
		de.at = time.Now()
		de.mu.Unlock()
	}
	return detail, nil
}

// Memories returns persistent memories for a project (cached 60s).
func (s *Service) Memories(ctx context.Context, projectID string) ([]model.Memory, error) {
	p, ok := s.Reg.Get(projectID)
	if !ok {
		return nil, fmt.Errorf("no project with id %q", projectID)
	}
	key := "memories:" + projectID
	s.mu.Lock()
	ae := s.aux[key]
	if ae == nil {
		ae = &auxEntry{}
		s.aux[key] = ae
	}
	s.mu.Unlock()
	ae.mu.Lock()
	defer ae.mu.Unlock()
	if ae.val != nil && time.Since(ae.at) < 60*time.Second {
		return ae.val.([]model.Memory), nil
	}
	mem, err := s.BD.Memories(ctx, p.Path)
	if err != nil {
		return nil, err
	}
	ae.val = mem
	ae.at = time.Now()
	return mem, err
}

// Health collects bd info, version, lint and stale data (cached 60s).
func (s *Service) Health(ctx context.Context, projectID string) (*model.HealthView, error) {
	p, ok := s.Reg.Get(projectID)
	if !ok {
		return nil, fmt.Errorf("no project with id %q", projectID)
	}
	key := "health:" + projectID
	s.mu.Lock()
	ae := s.aux[key]
	if ae == nil {
		ae = &auxEntry{}
		s.aux[key] = ae
	}
	s.mu.Unlock()
	ae.mu.Lock()
	defer ae.mu.Unlock()
	if ae.val != nil && time.Since(ae.at) < 60*time.Second {
		return ae.val.(*model.HealthView), nil
	}

	hv := &model.HealthView{FetchedAt: time.Now().UTC()}
	var warnMu sync.Mutex
	addWarning := func(s string) {
		warnMu.Lock()
		hv.Warnings = append(hv.Warnings, s)
		warnMu.Unlock()
	}
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		info, err := s.BD.Info(ctx, p.Path)
		if err != nil {
			addWarning("info: " + err.Error())
			return
		}
		hv.Info = info
	}()
	go func() {
		defer wg.Done()
		v, err := s.versionCached(ctx)
		if err != nil {
			addWarning("version: " + err.Error())
			return
		}
		hv.BDVersion = v
	}()
	go func() {
		defer wg.Done()
		lint, err := s.BD.Lint(ctx, p.Path)
		if err != nil {
			addWarning("lint: " + err.Error())
			return
		}
		hv.Lint = lint
	}()
	go func() {
		defer wg.Done()
		stale, err := s.BD.Stale(ctx, p.Path)
		if err != nil {
			addWarning("stale: " + err.Error())
			return
		}
		hv.Stale = stale
	}()
	wg.Wait()

	meta := readMetadata(p.Path)
	hv.Info.Backend = meta.Backend
	hv.Info.DoltMode = meta.DoltMode
	hv.Info.Database = meta.Database
	hv.Info.ProjectID = meta.ProjectID
	hv.Info.LocalVersion = meta.LocalVersion
	if len(hv.Info.Backend) == 0 {
		hv.Info.Backend = meta.Database
	}
	if hv.BDVersion != "" && hv.Info.LocalVersion != "" && hv.BDVersion != hv.Info.LocalVersion {
		hv.Warnings = append(hv.Warnings,
			fmt.Sprintf("project last used bd %s; oriel is running bd %s", hv.Info.LocalVersion, hv.BDVersion))
	}

	// Do not cache a partial result produced by a cancelled request.
	if ctx.Err() == nil {
		ae.val = hv
		ae.at = time.Now()
	}
	return hv, nil
}

type projectMetadata struct {
	Database     string `json:"database"`
	Backend      string `json:"backend"`
	DoltMode     string `json:"dolt_mode"`
	DoltDatabase string `json:"dolt_database"`
	ProjectID    string `json:"project_id"`
	LocalVersion string
}

func readMetadata(projectPath string) projectMetadata {
	var m projectMetadata
	raw, err := os.ReadFile(filepath.Join(projectPath, ".beads", "metadata.json"))
	if err == nil {
		_ = json.Unmarshal(raw, &m)
	}
	m.Database = m.DoltDatabase
	if v, err := os.ReadFile(filepath.Join(projectPath, ".beads", ".local_version")); err == nil {
		m.LocalVersion = strings.TrimSpace(string(v))
	}
	return m
}

func (s *Service) versionCached(ctx context.Context) (string, error) {
	s.mu.Lock()
	if s.version != "" && time.Since(s.verAt) < 60*time.Second {
		v := s.version
		s.mu.Unlock()
		return v, nil
	}
	s.mu.Unlock()
	v, err := s.BD.Version(ctx)
	if err == nil {
		s.mu.Lock()
		s.version = v
		s.verAt = time.Now()
		s.mu.Unlock()
	}
	return v, err
}

// Version returns the cached bd version for the topbar.
func (s *Service) Version(ctx context.Context) string {
	v, _ := s.versionCached(ctx)
	return v
}

// kickRefresh starts one background snapshot load or refresh for a project.
// Concurrent callers are collapsed onto the in-flight refresh.
func (s *Service) kickRefresh(id string) {
	e := s.entry(id)
	e.mu.Lock()
	if e.refreshing {
		e.mu.Unlock()
		return
	}
	e.refreshing = true
	e.mu.Unlock()
	go func() {
		bg, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, _ = s.refreshNow(bg, id)
		e.mu.Lock()
		e.refreshing = false
		e.mu.Unlock()
	}()
}

// snapshotCached returns the cached snapshot without waiting on bd. A missing
// or stale snapshot triggers a background load or refresh. The loading result
// is true when no snapshot (or error) is available yet.
func (s *Service) snapshotCached(id string) (snap *model.Snapshot, err error, loading bool) {
	if _, ok := s.Reg.Get(id); !ok {
		return nil, fmt.Errorf("no project with id %q", id), false
	}
	e := s.entry(id)
	e.mu.Lock()
	snap = e.snap
	err = e.err
	stale := snap == nil || time.Since(e.at) > s.TTL
	e.mu.Unlock()
	if stale {
		s.kickRefresh(id)
	}
	if snap != nil {
		return snap, nil, false
	}
	if err != nil {
		return nil, err, false
	}
	return nil, nil, true
}

// Cards returns home-page cards from cached snapshots only, kicking off
// background reads for cold or stale projects so the page never waits on bd.
func (s *Service) Cards(ctx context.Context) []model.ProjectCard {
	ps := s.Reg.List()
	cards := make([]model.ProjectCard, len(ps))
	var wg sync.WaitGroup
	for i := range ps {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			card := model.ProjectCard{Project: ps[i]}
			snap, err, loading := s.snapshotCached(ps[i].ID)
			switch {
			case err != nil:
				card.Error = err.Error()
			case snap != nil:
				card.Snapshot = snap
			default:
				card.Loading = loading
			}
			cards[i] = card
		}()
	}
	wg.Wait()
	return cards
}

// LockedInfo describes a project's metadata even when bd fails.
func (s *Service) ProjectMetadata(projectID string) projectMetadata {
	p, ok := s.Reg.Get(projectID)
	if !ok {
		return projectMetadata{}
	}
	return readMetadata(p.Path)
}
