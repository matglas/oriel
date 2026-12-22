package ui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/matglas/oriel/internal/bd"
	"github.com/matglas/oriel/internal/projects"
	"github.com/matglas/oriel/internal/service"
)

const fakeBD = `#!/bin/sh
case "$*" in
  *" version --json"*) echo '{"version":"1.3.4","branch":"v1.3.4","build":"test"}' ;;
  *" version"*) echo 'bd version 1.3.4' ;;
  *" info --json"*) echo '{"issue_count":5,"database_path":"/tmp/demo/.beads/embeddeddolt","mode":"direct"}' ;;
  *" status --json"*) echo '{"schema_version":1,"summary":{"total_issues":5,"open_issues":4,"in_progress_issues":0,"blocked_issues":1,"deferred_issues":0,"closed_issues":1,"ready_issues":3,"pinned_issues":0,"epics_eligible_for_closure":0,"average_lead_time_hours":0}}' ;;
  *" list --json --all --limit 0"*) cat <<'EOF'
[
 {"id":"p-0","title":"Epic","description":"epic body","status":"open","priority":2,"issue_type":"epic","labels":["launch"],"created_at":"2026-12-01T10:00:00Z","updated_at":"2026-12-03T07:00:00Z"},
 {"id":"p-1","title":"First task","description":"Hello **world** <script>alert(1)</script>","status":"open","priority":1,"issue_type":"task","parent":"p-0","labels":["launch"],"comment_count":1,"created_at":"2026-12-02T10:00:00Z","updated_at":"2026-12-03T08:00:00Z"},
 {"id":"p-2","title":"Second bug","description":"broken","status":"open","priority":0,"issue_type":"bug","created_at":"2026-12-02T11:00:00Z","updated_at":"2026-12-03T09:00:00Z","dependencies":[{"issue_id":"p-2","depends_on_id":"p-3","type":"blocks","created_at":"2026-12-02T11:00:00Z"}]},
 {"id":"p-3","title":"Blocker","status":"open","priority":1,"issue_type":"task","created_at":"2026-12-02T09:00:00Z","updated_at":"2026-12-03T06:00:00Z"},
 {"id":"p-4","title":"Third","status":"closed","priority":2,"issue_type":"task","parent":"p-0","closed_at":"2026-12-03T05:00:00Z","updated_at":"2026-12-03T05:00:00Z"}
]
EOF
  ;;
  *" show p-1 "*) cat <<'EOF'
[{"id":"p-1","title":"First task","description":"Hello **world** <script>alert(1)</script>","design":"some design","notes":"a note","status":"open","priority":1,"issue_type":"task","parent":"p-0","labels":["launch"],"created_at":"2026-12-02T10:00:00Z","updated_at":"2026-12-03T08:00:00Z","created_by":"Matthias","comment_count":1,
  "comments":[{"id":"c1","author":"Matthias","text":"a comment","created_at":"2026-12-03T08:00:00Z"}]}]
EOF
  ;;
  *" show "*)
    id="$(printf '%s\n' "$*" | sed -n 's/.* show \([^ ]*\) .*/\1/p')"
    printf '[{"id":"%s","title":"Issue %s","description":"plain","status":"open","priority":2,"issue_type":"task"}]\n' "$id" "$id"
  ;;
  *" history "*) cat <<'EOF'
[{"CommitHash":"abc123456789","Committer":"beads","CommitDate":"2026-12-03T08:00:00+01:00","Issue":{"id":"p-1","title":"First task","status":"open","priority":2,"issue_type":"task"}},
 {"CommitHash":"def456789012","Committer":"beads","CommitDate":"2026-12-03T07:00:00+01:00","Issue":{"id":"p-1","title":"First task","status":"open","priority":1,"issue_type":"task"}}]
EOF
  ;;
  *" memories --json"*) echo '{"key-one":"memory text","schema_version":1}' ;;
  *" lint --json"*) echo '{"total":1,"issues":1,"results":[{"id":"p-1","title":"First task","type":"task","missing":["## Acceptance Criteria"],"warnings":1}]}' ;;
  *" stale --json"*) echo '[{"id":"p-0","title":"Epic","status":"open","priority":2,"issue_type":"epic","updated_at":"2026-12-01T10:00:00Z"}]' ;;
  *" epic status --json"*) echo '[{"epic":{"id":"p-0","title":"Epic","status":"open","priority":2,"issue_type":"epic"},"total_children":2,"closed_children":1,"eligible_for_close":false}]' ;;
  *" ready --json --limit 0"*) echo '[{"id":"p-0","title":"Epic","status":"open","priority":2,"issue_type":"epic"}]' ;;
  *" blocked --json"*) echo '[{"id":"p-2","title":"Second bug","status":"open","priority":0,"issue_type":"bug","blocked_by_count":1,"blocked_by":["p-3"]}]' ;;
  *) echo '[]' ;;
esac
`

type testEnv struct {
	srv    *httptest.Server
	client *http.Client
	dir    string
	svc    *service.Service
}

func setup(t *testing.T) testEnv {
	t.Helper()
	root := t.TempDir()
	bin := filepath.Join(root, "bd")
	if err := os.WriteFile(bin, []byte(fakeBD), 0o755); err != nil {
		t.Fatal(err)
	}
	proj := filepath.Join(root, "Projects", "demo")
	if err := os.MkdirAll(filepath.Join(proj, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	meta := `{"database":"dolt","backend":"dolt","dolt_mode":"embedded","dolt_database":"demo","project_id":"proj-1"}`
	if err := os.WriteFile(filepath.Join(proj, ".beads", "metadata.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".beads", ".local_version"), []byte("1.3.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	reg, err := projects.Open(filepath.Join(root, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Add(proj); err != nil {
		t.Fatal(err)
	}
	svc := service.New(reg, bd.New(bin), []string{filepath.Join(root, "Projects")})
	s, err := New(svc, "test")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)

	// Castle config: keep the test hermetic.
	cfgRoot := filepath.Join(root, "config")
	if err := os.MkdirAll(filepath.Join(cfgRoot, "gatehouse"), 0o755); err != nil {
		t.Fatal(err)
	}
	castle := `{"tools":[{"name":"gatehouse","role":"human gate","url":"http://localhost:4137/"},{"name":"barbican","role":"command guard","url":"http://localhost:4138/"},{"name":"oriel","role":"project window","url":"http://localhost:4139/"}]}`
	if err := os.WriteFile(filepath.Join(cfgRoot, "gatehouse", "tools.json"), []byte(castle), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", cfgRoot)
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	return testEnv{srv: ts, client: client, dir: root, svc: svc}
}

func get(t *testing.T, e testEnv, path string) (*http.Response, string) {
	t.Helper()
	res, err := e.client.Get(e.srv.URL + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res, string(body)
}

func TestHomeAndCastle(t *testing.T) {
	e := setup(t)
	res, body := get(t, e, "/")
	if res.StatusCode != 200 {
		t.Fatalf("status %d: %s", res.StatusCode, body)
	}
	for _, want := range []string{"demo", "Projects", "the castle", "gatehouse", "barbican", "oriel", "read-only"} {
		if !strings.Contains(body, want) {
			t.Errorf("home missing %q", want)
		}
	}
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
		t.Errorf("unexpected CSP: %q", csp)
	}
	_, body = get(t, e, "/healthz")
	if !strings.Contains(body, `"ok":true`) {
		t.Errorf("healthz: %s", body)
	}
}

func TestProjectPages(t *testing.T) {
	e := setup(t)
	cases := []struct {
		path string
		want []string
	}{
		{"/p/demo", []string{"Epic", "Ready now", "First task", "2", "Priority"}},
		{"/p/demo/issues", []string{"First task", "Second bug", "blocked by", "launch"}},
		{"/p/demo/board", []string{"Board", "Ready", "Second bug"}},
		{"/p/demo/graph?all=1", []string{"<svg", "p-1", "graph-edges", "dep-blocks"}},
		{"/p/demo/epics", []string{"Epic", "1/2 done", "50%"}},
		{"/p/demo/health", []string{"1.3.4", "Acceptance Criteria", "Stale issues", "embedded"}},
		{"/p/demo/memories", []string{"key-one", "memory text"}},
	}
	for _, tc := range cases {
		res, body := get(t, e, tc.path)
		if res.StatusCode != 200 {
			t.Errorf("GET %s = %d", tc.path, res.StatusCode)
			continue
		}
		for _, w := range tc.want {
			if !strings.Contains(body, w) {
				t.Errorf("GET %s missing %q", tc.path, w)
			}
		}
	}
	// memories must not leak the numeric schema_version entry.
	_, body := get(t, e, "/p/demo/memories")
	if strings.Contains(body, "schema_version") {
		t.Error("memories leaked schema_version")
	}
}

func TestIssueDetailPanelAndHistory(t *testing.T) {
	e := setup(t)
	res, body := get(t, e, "/p/demo/issues/p-1")
	if res.StatusCode != 200 {
		t.Fatalf("detail status %d", res.StatusCode)
	}
	for _, want := range []string{"First task", "Hello", "a comment", "some design", "a note", "bd show p-1"} {
		if !strings.Contains(body, want) {
			t.Errorf("detail missing %q", want)
		}
	}
	if strings.Contains(body, "<script>alert(1)</script>") {
		t.Error("raw script from issue description reached the page")
	}
	_, panel := get(t, e, "/p/demo/issues/p-1?panel=1")
	if !strings.Contains(panel, `<aside class="panel"`) || strings.Contains(panel, "<html") {
		t.Error("panel should be a fragment")
	}
	_, hist := get(t, e, "/p/demo/issues/p-1?panel=1&tab=history")
	if !strings.Contains(hist, "abc123456") || !strings.Contains(hist, "priority P1 → P2") {
		t.Error("history rows or diff missing")
	}
	_, notFound := get(t, e, "/p/demo/issues/nope")
	if !strings.Contains(notFound, "Issue not found") {
		// fake bd returns an issue for any id, so this checks the page renders at all
		if !strings.Contains(notFound, "Issue nope") {
			t.Error("unexpected detail body")
		}
	}
}

func TestCopyBeadReferenceControls(t *testing.T) {
	e := setup(t)
	_, issues := get(t, e, "/p/demo/issues")
	if !strings.Contains(issues, `data-copy="p-1"`) || !strings.Contains(issues, `aria-label="Copy bead reference p-1"`) {
		t.Error("issues page missing copy button for bead reference")
	}
	_, panel := get(t, e, "/p/demo/issues/p-1?panel=1")
	if !strings.Contains(panel, `data-copy="p-1"`) {
		t.Error("detail panel missing copy button for bead reference")
	}
	_, detail := get(t, e, "/p/demo/issues/p-1")
	if !strings.Contains(detail, `data-copy="p-1"`) {
		t.Error("detail page missing copy button for bead reference")
	}
}

func TestIssueFiltersAndPartial(t *testing.T) {
	e := setup(t)
	res, body := get(t, e, "/p/demo/issues?partial=1")
	if res.StatusCode != 200 || !strings.Contains(body, `id="issues-results"`) || strings.Contains(body, "<html") {
		t.Fatal("partial response is not a fragment")
	}
	if !strings.Contains(body, "First task") || !strings.Contains(body, "Second bug") {
		t.Fatal("partial missing issues")
	}
	_, ready := get(t, e, "/p/demo/issues?ready=1&partial=1")
	if !strings.Contains(ready, "First task") || strings.Contains(ready, "Second bug") {
		t.Fatal("ready filter should include ready and exclude blocked")
	}
	_, bug := get(t, e, "/p/demo/issues?type=bug&partial=1")
	if !strings.Contains(bug, "Second bug") || strings.Contains(bug, "First task") {
		t.Fatal("type filter failed")
	}
	_, search := get(t, e, "/p/demo/issues?q=world&partial=1")
	if !strings.Contains(search, "First task") || strings.Contains(search, "Epic") {
		t.Fatal("search failed")
	}
	_, empty := get(t, e, "/p/demo/issues?q=zzzznotfound&partial=1")
	if !strings.Contains(empty, "No issues match") {
		t.Fatal("empty state missing")
	}
}

func TestGraphScopes(t *testing.T) {
	e := setup(t)
	_, open := get(t, e, "/p/demo/graph")
	if !strings.Contains(open, "p-1") || strings.Contains(open, "p-4") {
		t.Fatal("default graph should hide closed issues")
	}
	_, all := get(t, e, "/p/demo/graph?all=1")
	if !strings.Contains(all, "p-4") {
		t.Fatal("all graph should include closed issues")
	}
	_, epic := get(t, e, "/p/demo/graph?epic=p-0&all=1")
	if !strings.Contains(epic, "p-1") || !strings.Contains(epic, "p-4") || strings.Contains(epic, "p-2") {
		t.Fatal("epic scope failed")
	}
	_, focus := get(t, e, "/p/demo/graph?focus=p-2")
	if !strings.Contains(focus, "p-2") || !strings.Contains(focus, "p-3") {
		t.Fatal("focus scope failed")
	}
}

func TestFormsAndSecurity(t *testing.T) {
	e := setup(t)
	// Cross-origin POST is refused.
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/projects/add", strings.NewReader("path=/tmp"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://evil.example")
	res, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin POST = %d, want 403", res.StatusCode)
	}
	// Same-origin invalid path yields a friendly 400 page.
	form := url.Values{"path": {"/definitely/not/a/project"}}
	req, _ = http.NewRequest(http.MethodPost, e.srv.URL+"/projects/add", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", e.srv.URL)
	res, err = e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "Could not add project") {
		t.Fatalf("invalid add = %d", res.StatusCode)
	}
	// Refresh redirects and does not write.
	req, _ = http.NewRequest(http.MethodPost, e.srv.URL+"/p/demo/refresh", nil)
	req.Header.Set("Origin", e.srv.URL)
	res, err = e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		t.Fatalf("refresh = %d, want 303", res.StatusCode)
	}
	// Proxy-free castle: tools.json order preserved and oriel is marked current.
	if links := loadTools("http://localhost:4139/"); len(links) != 3 {
		t.Fatalf("tools = %+v", links)
	} else if !links[2].Current || links[2].Name != "oriel" {
		t.Fatalf("oriel should be current: %+v", links)
	}
	// Invalid issue ids are a client error, not a 502.
	if res, _ := get(t, e, "/p/demo/issues/-abc"); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid issue id = %d, want 400", res.StatusCode)
	}
	// DNS-rebinding style Host header is refused before routing.
	req, _ = http.NewRequest(http.MethodGet, e.srv.URL+"/", nil)
	req.Host = "evil.example:4139"
	res, err = e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusMisdirectedRequest {
		t.Fatalf("unrecognized Host = %d, want 421", res.StatusCode)
	}
	// Unknown paths.
	if res, _ := get(t, e, "/p/nope"); res.StatusCode != 404 {
		t.Fatalf("unknown project = %d", res.StatusCode)
	}
	if res, _ := get(t, e, "/nope"); res.StatusCode != 404 {
		t.Fatalf("unknown path = %d", res.StatusCode)
	}
}

func TestAddProjectExpandsTildeAndHintsNested(t *testing.T) {
	e := setup(t)
	// A second project under the configured root.
	second := filepath.Join(e.dir, "Projects", "second")
	if err := os.MkdirAll(filepath.Join(second, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	meta := `{"database":"dolt","backend":"dolt","dolt_mode":"embedded","dolt_database":"second"}`
	if err := os.WriteFile(filepath.Join(second, ".beads", "metadata.json"), []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", e.dir)

	form := url.Values{"path": {"~/Projects/second"}}
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL+"/projects/add", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", e.srv.URL)
	res, err := e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/p/second" {
		t.Fatalf("tilde add = %d location %q", res.StatusCode, res.Header.Get("Location"))
	}

	// Adding a parent folder that contains projects explains where they are.
	form = url.Values{"path": {filepath.Join(e.dir, "Projects")}}
	req, _ = http.NewRequest(http.MethodPost, e.srv.URL+"/projects/add", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", e.srv.URL)
	res, err = e.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest || !strings.Contains(string(body), "contains:") || !strings.Contains(string(body), "second") {
		t.Fatalf("nested add = %d body missing nested hint", res.StatusCode)
	}
}

func TestRevision(t *testing.T) {
	e := setup(t)
	// Warm the snapshot.
	if res, _ := get(t, e, "/p/demo"); res.StatusCode != 200 {
		t.Fatal("overview failed")
	}
	_, body := get(t, e, "/api/projects/demo/revision")
	if !strings.Contains(body, `"revision":`) {
		t.Fatalf("revision body: %s", body)
	}
}

func boardCardPresent(body, projectID, issueID string) bool {
	return strings.Contains(body, `href="/p/`+projectID+`/issues/`+issueID+`"`)
}

func TestBoardFilters(t *testing.T) {
	e := setup(t)

	// AC1: epic filter includes the epic and its descendants, excludes others.
	_, epic := get(t, e, "/p/demo/board?epic=p-0")
	for _, want := range []string{"p-0", "p-1"} {
		if !boardCardPresent(epic, "demo", want) {
			t.Errorf("epic filter missing card %q", want)
		}
	}
	for _, notWant := range []string{"p-2", "p-3", "p-4"} {
		if boardCardPresent(epic, "demo", notWant) {
			t.Errorf("epic filter should exclude card %q", notWant)
		}
	}
	if !strings.Contains(epic, "Epic") || !strings.Contains(epic, "First task") {
		t.Error("epic filter missing card titles")
	}
	_, epicClosed := get(t, e, "/p/demo/board?epic=p-0&closed=1")
	if !boardCardPresent(epicClosed, "demo", "p-4") {
		t.Error("epic filter with closed=1 should include closed descendant p-4")
	}

	// AC2: label filter is an exact match.
	_, label := get(t, e, "/p/demo/board?label=launch")
	for _, want := range []string{"p-0", "p-1"} {
		if !boardCardPresent(label, "demo", want) {
			t.Errorf("label filter missing card %q", want)
		}
	}
	for _, notWant := range []string{"p-2", "p-3"} {
		if boardCardPresent(label, "demo", notWant) {
			t.Errorf("label filter should exclude card %q", notWant)
		}
	}

	// AC3: type filter is an exact match.
	_, typ := get(t, e, "/p/demo/board?type=bug")
	if !boardCardPresent(typ, "demo", "p-2") || !strings.Contains(typ, "Second bug") {
		t.Error("type filter missing Second bug card")
	}
	for _, notWant := range []string{"p-0", "p-1", "p-3"} {
		if boardCardPresent(typ, "demo", notWant) {
			t.Errorf("type filter should exclude card %q", notWant)
		}
	}

	// AC4: combined filters intersect and column counts reflect filtered cards.
	_, combined := get(t, e, "/p/demo/board?epic=p-0&type=task&label=launch")
	if !boardCardPresent(combined, "demo", "p-1") || !strings.Contains(combined, "First task") {
		t.Error("combined filter missing First task card")
	}
	for _, notWant := range []string{"p-0", "p-2", "p-3"} {
		if boardCardPresent(combined, "demo", notWant) {
			t.Errorf("combined filter should exclude card %q", notWant)
		}
	}
	if n := strings.Count(combined, `class="board-card"`); n != 1 {
		t.Errorf("combined filter rendered %d cards, want 1", n)
	}

	// AC5: closed toggle links carry active filter params.
	_, filtered := get(t, e, "/p/demo/board?epic=p-0&type=task")
	if !strings.Contains(filtered, `href="/p/demo/board?closed=1&amp;epic=p-0&amp;type=task"`) {
		t.Error("Show closed link missing active filter query params")
	}
	_, filteredClosed := get(t, e, "/p/demo/board?epic=p-0&type=task&closed=1")
	if !strings.Contains(filteredClosed, `href="/p/demo/board?epic=p-0&amp;type=task"`) {
		t.Error("Hide closed link missing active filter query params")
	}
	if !strings.Contains(filteredClosed, `<input type="hidden" name="closed" value="1">`) {
		t.Error("filter form should preserve closed state with a hidden input")
	}

	// AC6: option lists derived from snapshot, with current selection preserved.
	_, form := get(t, e, "/p/demo/board")
	for _, want := range []string{
		`name="epic"`, `value="p-0"`, "Epic",
		`name="label"`, `value="launch"`,
		`name="type"`, `value="bug"`, `value="task"`, ">Apply</button>",
	} {
		if !strings.Contains(form, want) {
			t.Errorf("board form missing %q", want)
		}
	}
	_, selected := get(t, e, "/p/demo/board?type=bug&label=launch&epic=p-0")
	for _, want := range []string{
		`value="bug" selected`,
		`value="launch" selected`,
		`value="p-0" selected`,
	} {
		if !strings.Contains(selected, want) {
			t.Errorf("selected filter option missing %q", want)
		}
	}
}

func TestBoardDefaultAndClosedBehavior(t *testing.T) {
	e := setup(t)
	_, body := get(t, e, "/p/demo/board")
	for _, want := range []string{
		"board-title\">Ready", "board-title\">In progress", "board-title\">Blocked",
		"board-title\">Open", "board-title\">Deferred",
		"Epic", "First task", "Second bug", "Blocker",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("default board missing %q", want)
		}
	}
	if strings.Contains(body, "Third") || strings.Contains(body, `board-title">Closed`) {
		t.Error("default board should hide closed issues and column")
	}
	if !strings.Contains(body, `href="/p/demo/board?closed=1"`) {
		t.Error("default board missing Show closed link")
	}

	_, closed := get(t, e, "/p/demo/board?closed=1")
	if !strings.Contains(closed, "Third") || !strings.Contains(closed, `board-title">Closed`) {
		t.Error("closed=1 board should render closed column and issues")
	}

	// Issues-only params are ignored by board and not carried in closed toggle.
	_, ignored := get(t, e, "/p/demo/board?status=closed&priority=P0&ready=1&q=zzz&assignee=x")
	if !strings.Contains(ignored, "First task") || !strings.Contains(ignored, "Second bug") || strings.Contains(ignored, "Third") {
		t.Error("issues-only params should not filter the board")
	}
	if strings.Contains(ignored, "status=closed") || strings.Contains(ignored, "priority=P0") {
		t.Error("issues-only params leaked into board toggle links")
	}
}
