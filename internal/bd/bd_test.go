package bd

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// writeFakeBD writes a small sh script that logs its argv and delegates to
// case patterns. The body can reference $LOG and $DIR.
func writeFakeBD(t *testing.T, body string) (bin, log string) {
	t.Helper()
	dir := t.TempDir()
	log = filepath.Join(dir, "args.log")
	bin = filepath.Join(dir, "bd")
	script := "#!/bin/sh\necho \"$@\" >> " + shellQuote(log) + "\n" + body + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func TestRunIsReadOnlyAndPassesDirectory(t *testing.T) {
	bin, log := writeFakeBD(t, `echo '[]'`)
	r := &Runner{Bin: bin, Timeout: 5 * time.Second}
	if _, err := r.Run(context.Background(), "/tmp/project", "list", "--json"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.TrimSpace(string(data))
	want := "--readonly --no-color -C /tmp/project list --json"
	if got != want {
		t.Fatalf("argv = %q, want %q", got, want)
	}
}

func TestListAndStatus(t *testing.T) {
	bin, _ := writeFakeBD(t, `
case "$*" in
  *" list "*) cat <<'EOF'
[
  {"id":"p-1","title":"First","description":"desc","status":"open","priority":1,"issue_type":"task","labels":["a","b"],"parent":"p-0","created_at":"2026-12-03T07:34:21Z","updated_at":"2026-12-03T08:00:00Z","comment_count":2,
   "dependencies":[{"issue_id":"p-1","depends_on_id":"p-2","type":"blocks","created_at":"2026-12-03T07:00:00Z"}]},
  {"id":"p-2","title":"Second","status":"closed","priority":0,"issue_type":"epic","closed_at":"2026-12-03T09:00:00Z"}
]
EOF
  ;;
  *" status "*) echo '{"schema_version":1,"summary":{"total_issues":2,"open_issues":1,"closed_issues":1,"ready_issues":1,"blocked_issues":1,"in_progress_issues":0,"deferred_issues":0}}' ;;
esac
`)
	r := &Runner{Bin: bin, Timeout: 5 * time.Second}
	issues, err := r.List(context.Background(), "/p")
	if err != nil {
		t.Fatal(err)
	}
	if len(issues) != 2 || issues[0].ID != "p-1" || issues[0].Type != "task" || len(issues[0].Labels) != 2 {
		t.Fatalf("unexpected issues: %+v", issues)
	}
	if len(issues[0].Dependencies) != 1 || issues[0].Dependencies[0].Type != "blocks" || issues[0].Dependencies[0].DependsOnID != "p-2" {
		t.Fatalf("unexpected deps: %+v", issues[0].Dependencies)
	}
	sum, err := r.Status(context.Background(), "/p")
	if err != nil {
		t.Fatal(err)
	}
	if sum.Total != 2 || sum.Ready != 1 || sum.Closed != 1 || sum.Blocked != 1 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
}

func TestShowHistoryMemories(t *testing.T) {
	bin, _ := writeFakeBD(t, `
case "$*" in
  *" show "*) cat <<'EOF'
[{"id":"p-1","title":"First","status":"open","priority":1,"issue_type":"task","description":"hello",
  "comments":[{"id":"c1","author":"Matthias","text":"a comment","created_at":"2026-12-03T08:00:00Z"}]}]
EOF
  ;;
  *" history "*) cat <<'EOF'
[{"CommitHash":"abc123","Committer":"beads","CommitDate":"2026-12-03T08:00:00+01:00","Issue":{"id":"p-1","title":"First","status":"open","priority":1,"issue_type":"task"}},
 {"CommitHash":"def456","Committer":"beads","CommitDate":"2026-12-03T07:00:00+01:00","Issue":{"id":"p-1","title":"First","status":"open","priority":2,"issue_type":"task"}}]
EOF
  ;;
  *" memories "*) echo '{"key-one":"memory text","schema_version":1}' ;;
esac
`)
	r := &Runner{Bin: bin, Timeout: 5 * time.Second}
	issue, err := r.Show(context.Background(), "/p", "p-1")
	if err != nil {
		t.Fatal(err)
	}
	if issue.Description != "hello" || len(issue.Comments) != 1 || issue.Comments[0].Author != "Matthias" {
		t.Fatalf("unexpected issue: %+v", issue)
	}
	if _, err := r.Show(context.Background(), "/p", "--help"); err == nil {
		t.Fatal("expected flag-like issue id to be rejected")
	}
	hist, err := r.History(context.Background(), "/p", "p-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(hist) != 2 || hist[0].CommitHash != "abc123" || hist[0].Issue.ID != "p-1" {
		t.Fatalf("unexpected history: %+v", hist)
	}
	mem, err := r.Memories(context.Background(), "/p")
	if err != nil {
		t.Fatal(err)
	}
	if len(mem) != 1 || mem[0].Key != "key-one" || mem[0].Text != "memory text" {
		t.Fatalf("unexpected memories: %+v", mem)
	}
}

func TestErrorClassification(t *testing.T) {
	bin, _ := writeFakeBD(t, `case "$*" in
  *" list "*) echo "Error: database is locked by another writer" >&2; exit 1 ;;
  *" status "*) echo "Error: openat LOCK: permission denied" >&2; exit 1 ;;
esac`)
	r := &Runner{Bin: bin, Timeout: 5 * time.Second}
	_, err := r.List(context.Background(), "/p")
	var be *Error
	if !errors.As(err, &be) || be.Kind != KindLocked {
		t.Fatalf("want locked, got %v", err)
	}
	_, err = r.Status(context.Background(), "/p")
	if !errors.As(err, &be) || be.Kind != KindPermission {
		t.Fatalf("want permission, got %v", err)
	}
}

func TestMissingBinary(t *testing.T) {
	r := &Runner{Bin: filepath.Join(t.TempDir(), "does-not-exist"), Timeout: time.Second}
	_, err := r.Version(context.Background())
	var be *Error
	if !errors.As(err, &be) || be.Kind != KindNotFound {
		t.Fatalf("want not_found, got %v", err)
	}
}

func TestVersion(t *testing.T) {
	bin, _ := writeFakeBD(t, `case "$*" in
  *" version --json"*) echo '{"version":"1.3.4","branch":"v1.3.4","build":"test"}' ;;
  *" version"*) echo "bd version 1.2.0" ;;
esac`)
	r := &Runner{Bin: bin, Timeout: 5 * time.Second}
	v, err := r.Version(context.Background())
	if err != nil || v != "1.3.4" {
		t.Fatalf("version = %q, err %v", v, err)
	}
}

func TestRunnerLimitsConcurrentProcesses(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "bd")
	markers := filepath.Join(dir, "markers.log")
	script := "#!/bin/sh\necho start >> " + shellQuote(markers) + "\nsleep 0.15\necho end >> " + shellQuote(markers) + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	r := &Runner{Bin: bin, Timeout: 2 * time.Second, MaxConcurrent: 1}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.Run(context.Background(), "", "list", "--json")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(markers)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(data))
	want := []string{"start", "end", "start", "end"}
	if len(lines) != len(want) {
		t.Fatalf("markers = %v, want %v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("markers = %v, want %v", lines, want)
		}
	}
}
