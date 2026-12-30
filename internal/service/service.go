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

// backgroundWorkers is the fixed number of bd-backed background jobs oriel
// runs at once. Combined with bd.Runner's concurrency cap this keeps the
// process fan-out small and prevents refresh stampedes.
const backgroundWorkers = 2

// Service is the application core used by the HTTP UI and the CLI.
type Service struct {
	Reg       *projects.Registry
	BD        *bd.Runner
	Roots     []string
	TTL       time.Duration // snapshot freshness target
	DetailTTL time.Duration

	mu             sync.Mutex
	entries        map[string]*snapEntry
	details        map[string]*auxEntry
	aux            map[string]*auxEntry
	version        string
	verAt          time.Time
	versionLoading bool
	queue          *jobQueue
}

type snapEntry struct {
	mu      sync.Mutex
	snap    *model.Snapshot
	at      time.Time
	err     error
	loading bool
}

type auxEntry struct {
	mu      sync.Mutex
	val     any
	at      time.Time
	err     error
	loading bool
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
		details:   map[string]*auxEntry{},
		aux:       map[string]*auxEntry{},
		queue:     newJobQueue(backgroundWorkers),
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
	s.snapshotRefresh(p.ID, true, priorityUrgent)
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

// snapshotRefresh marks a project stale and queues a background refresh. It
// never blocks on bd. Existing snapshots stay visible while refreshing.
func (s *Service) snapshotRefresh(id string, force bool, priority int) {
	p, ok := s.Reg.Get(id)
	if !ok {
		return
	}
	e := s.entry(id)
	e.mu.Lock()
	if e.loading {
		e.mu.Unlock()
		return
	}
	now := time.Now()
	if !force && !e.at.IsZero() && now.Sub(e.at) < s.TTL {
		e.mu.Unlock()
		return
	}
	e.loading = true
	e.mu.Unlock()

	s.queue.enqueue("snap:"+id, func(ctx context.Context) {
		snap, err := s.fetchSnapshot(ctx, p)
		e.mu.Lock()
		if err == nil {
			e.snap = snap
			e.err = nil
		} else {
			e.err = err
		}
		e.at = time.Now()
		e.loading = false
		e.mu.Unlock()
	}, priority)
}

// SnapshotCached returns the cached snapshot for a project without waiting on
// bd. A missing or stale snapshot triggers a background refresh; loading is
// true while no snapshot (or error) is available yet. This path is for
// user-facing views, so its refresh is prioritized.
func (s *Service) SnapshotCached(id string) (snap *model.Snapshot, err error, loading bool) {
	return s.snapshotCached(id, priorityUrgent)
}

func (s *Service) snapshotCached(id string, priority int) (snap *model.Snapshot, err error, loading bool) {
	if _, ok := s.Reg.Get(id); !ok {
		return nil, fmt.Errorf("no project with id %q", id), false
	}
	e := s.entry(id)
	e.mu.Lock()
	snap, err = e.snap, e.err
	e.mu.Unlock()

	s.snapshotRefresh(id, false, priority)

	if snap != nil {
		return snap, nil, false
	}
	if err != nil {
		return nil, err, false
	}
	return nil, nil, true
}

// Peek returns the cached snapshot without creating an entry or triggering a
// refresh. Unknown or cold projects return nil.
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

// Refresh queues a fresh snapshot read and drops derived caches. It returns
// immediately; the UI loads the refreshed data in the background.
func (s *Service) Refresh(_ context.Context, id string) error {
	if _, ok := s.Reg.Get(id); !ok {
		return fmt.Errorf("no project with id %q", id)
	}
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
	s.snapshotRefresh(id, true, priorityUrgent)
	return nil
}

// Prewarm queues background loads for all registered projects.
func (s *Service) Prewarm() {
	for _, p := range s.Reg.List() {
		s.snapshotRefresh(p.ID, false, priorityLow)
	}
	s.Version(context.Background())
}

func (s *Service) fetchSnapshot(ctx context.Context, p model.Project) (*model.Snapshot, error) {
	// One bd invocation per refresh. The summary is derived from the issue
	// list in buildSnapshot, halving the work and latency of a cold load.
	issues, err := s.BD.List(ctx, p.Path)
	if err != nil {
		return nil, err
	}
	// model.Summary{} tells buildSnapshot to compute counts from the issues.
	return buildSnapshot(p, issues, model.Summary{}), nil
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
	for _, e := range snap.Epics {
		if e.EligibleForClose {
			sum.EpicsEligible++
		}
	}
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

// DetailCached returns a full issue plus cross references and optional
// history without blocking on bd. Cold/expired entries load in the background.
func (s *Service) DetailCached(projectID, issueID string, withHistory bool) (*model.IssueDetail, error, bool) {
	p, ok := s.Reg.Get(projectID)
	if !ok {
		return nil, fmt.Errorf("no project with id %q", projectID), false
	}
	if !bd.ValidIssueID(issueID) {
		return nil, &bd.Error{Kind: bd.KindInvalid, Message: "Invalid issue id", Detail: issueID}, false
	}
	// Keep the snapshot warm so dependency cross-references fill in.
	s.snapshotRefresh(projectID, false, priorityNormal)
	key := projectID + "/" + issueID
	if withHistory {
		key += "#history"
	}
	val, err, loading := s.getAuxEntry(s.details, key, s.DetailTTL, func(ctx context.Context) (any, error) {
		issue, err := s.BD.Show(ctx, p.Path, issueID)
		if err != nil {
			return nil, err
		}
		detail := &model.IssueDetail{Project: p, Issue: issue}
		snap := s.Peek(projectID)
		if snap != nil {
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
		}
		if len(detail.BlockedBy) == 0 && len(issue.BlockedBy) > 0 {
			if snap != nil {
				detail.BlockedBy = s.refList(snap, issue.BlockedBy)
			} else {
				detail.BlockedBy = smallRefs(issue.BlockedBy)
			}
		}
		if withHistory {
			hist, err := s.BD.History(ctx, p.Path, issueID)
			if err != nil {
				return nil, err
			}
			detail.History = hist
		}
		return detail, nil
	})
	if val == nil {
		return nil, err, loading
	}
	d, ok := val.(*model.IssueDetail)
	if !ok || d == nil {
		return nil, errors.New("issue detail unavailable"), false
	}
	return d, nil, false
}

func smallRefs(ids []string) []model.IssueRef {
	out := make([]model.IssueRef, 0, len(ids))
	for _, id := range ids {
		out = append(out, model.IssueRef{ID: id, Title: "(not in current snapshot)"})
	}
	return out
}

// MemoriesCached returns persistent memories without blocking on bd (cached 60s).
func (s *Service) MemoriesCached(projectID string) ([]model.Memory, error, bool) {
	p, ok := s.Reg.Get(projectID)
	if !ok {
		return nil, fmt.Errorf("no project with id %q", projectID), false
	}
	val, err, loading := s.getAuxEntry(s.aux, "memories:"+projectID, 60*time.Second, func(ctx context.Context) (any, error) {
		return s.BD.Memories(ctx, p.Path)
	})
	if val == nil {
		return nil, err, loading
	}
	mem, _ := val.([]model.Memory)
	return mem, nil, false
}

// HealthCached collects bd info, version, lint and stale data in the
// background and caches it for 60s.
func (s *Service) HealthCached(projectID string) (*model.HealthView, error, bool) {
	p, ok := s.Reg.Get(projectID)
	if !ok {
		return nil, fmt.Errorf("no project with id %q", projectID), false
	}
	val, err, loading := s.getAuxEntry(s.aux, "health:"+projectID, 60*time.Second, func(ctx context.Context) (any, error) {
		hv := &model.HealthView{FetchedAt: time.Now().UTC()}
		var warnMu sync.Mutex
		addWarning := func(msg string) {
			warnMu.Lock()
			hv.Warnings = append(hv.Warnings, msg)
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
			v, err := s.BD.Version(ctx)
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
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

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
		return hv, nil
	})
	if val == nil {
		return nil, err, loading
	}
	hv, ok := val.(*model.HealthView)
	if !ok || hv == nil {
		return nil, errors.New("health view unavailable"), false
	}
	return hv, nil, false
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

// Version returns the cached bd version for the topbar without blocking on a
// bd subprocess. A missing/expired version is refreshed in the background.
func (s *Service) Version(_ context.Context) string {
	s.mu.Lock()
	v := s.version
	fresh := v != "" && time.Since(s.verAt) < 60*time.Second
	need := !fresh && !s.versionLoading
	if need {
		s.versionLoading = true
	}
	s.mu.Unlock()
	if need {
		s.queue.enqueue("version", func(ctx context.Context) {
			ver, err := s.BD.Version(ctx)
			s.mu.Lock()
			if err == nil && ver != "" {
				s.version = ver
				s.verAt = time.Now()
			}
			s.versionLoading = false
			s.mu.Unlock()
		}, priorityLow)
	}
	return v
}

// SetVersion seeds the cached bd version (used at startup after the version
// probe already ran).
func (s *Service) SetVersion(v string) {
	v = strings.TrimSpace(v)
	if v == "" {
		return
	}
	s.mu.Lock()
	s.version = v
	s.verAt = time.Now()
	s.mu.Unlock()
}

// Cards returns home-page cards from cached snapshots only, kicking off
// background reads for cold or stale projects so the page never waits on bd.
func (s *Service) Cards(_ context.Context) []model.ProjectCard {
	ps := s.Reg.List()
	cards := make([]model.ProjectCard, len(ps))
	for i := range ps {
		card := model.ProjectCard{Project: ps[i]}
		snap, err, loading := s.snapshotCached(ps[i].ID, priorityNormal)
		switch {
		case err != nil:
			card.Error = err.Error()
		case snap != nil:
			card.Snapshot = snap
		default:
			card.Loading = loading
		}
		cards[i] = card
	}
	return cards
}

// getAuxEntry is the shared non-blocking cache for on-demand project views.
func (s *Service) getAuxEntry(m map[string]*auxEntry, key string, ttl time.Duration, load func(context.Context) (any, error)) (any, error, bool) {
	s.mu.Lock()
	ae := m[key]
	if ae == nil {
		ae = &auxEntry{}
		m[key] = ae
	}
	s.mu.Unlock()

	now := time.Now()
	ae.mu.Lock()
	if ae.val != nil && (ae.at.IsZero() || now.Sub(ae.at) < ttl) {
		v := ae.val
		ae.mu.Unlock()
		return v, nil, false
	}
	if ae.val == nil && ae.err != nil && !ae.at.IsZero() && now.Sub(ae.at) < ttl {
		err := ae.err
		ae.mu.Unlock()
		return nil, err, false
	}
	if ae.loading {
		v, err := ae.val, ae.err
		ae.mu.Unlock()
		if v != nil {
			return v, nil, false
		}
		if err != nil {
			return nil, err, false
		}
		return nil, nil, true
	}
	ae.loading = true
	ae.mu.Unlock()

	started := s.queue.enqueue("aux:"+key, func(ctx context.Context) {
		v, lerr := load(ctx)
		ae.mu.Lock()
		if lerr == nil {
			ae.val = v
			ae.err = nil
		} else {
			ae.err = lerr
		}
		ae.at = time.Now()
		ae.loading = false
		ae.mu.Unlock()
	}, priorityUrgent)
	if !started {
		// A stale job with the same key is still queued (for example after a
		// manual refresh dropped the map entry). Release the flag so the next
		// request retries instead of waiting forever.
		ae.mu.Lock()
		ae.loading = false
		ae.mu.Unlock()
		return nil, nil, true
	}

	ae.mu.Lock()
	v, err := ae.val, ae.err
	ae.mu.Unlock()
	if v != nil {
		return v, nil, false
	}
	if err != nil {
		return nil, err, false
	}
	return nil, nil, true
}

// LockedInfo describes a project's metadata even when bd fails.
func (s *Service) ProjectMetadata(projectID string) projectMetadata {
	p, ok := s.Reg.Get(projectID)
	if !ok {
		return projectMetadata{}
	}
	return readMetadata(p.Path)
}
