package logs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeFile(t *testing.T, path, content string, mtime time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

func TestNoRotationWhenSmallAndFresh(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	writeFile(t, filepath.Join(dir, "serve.log"), "small\n", now.Add(-time.Hour))
	writeFile(t, filepath.Join(dir, "serve.err.log"), "", now)
	p := DefaultPolicy()
	rep, err := Prune(dir, p, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rotated) != 0 || len(rep.Deleted) != 0 {
		t.Fatalf("unexpected report: %+v", rep)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "serve.log")); string(data) != "small\n" {
		t.Fatalf("active changed: %q", data)
	}
}

func TestRotateBySizeAndAppendAfterTruncate(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := now.Add(-2 * time.Hour)
	content := strings.Repeat("line\n", 30)
	writeFile(t, filepath.Join(dir, "serve.log"), content, old)
	rep, err := Prune(dir, Policy{MaxBytes: 50}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rotated) != 1 {
		t.Fatalf("rotated = %v", rep.Rotated)
	}
	if info, _ := os.Stat(filepath.Join(dir, "serve.log")); info.Size() != 0 {
		t.Fatalf("active size = %d, want 0", info.Size())
	}
	arch := filepath.Join(dir, "serve.log.1")
	data, err := os.ReadFile(arch)
	if err != nil || string(data) != content {
		t.Fatalf("archive content mismatch: %v %q", err, data)
	}
	info, _ := os.Stat(arch)
	if diff := info.ModTime().Sub(old); diff > time.Second || diff < -time.Second {
		t.Fatalf("archive mtime = %v, want %v", info.ModTime(), old)
	}
	// launchd keeps its descriptor open with O_APPEND; a fresh append to the
	// truncated file must contain only the new bytes.
	f, err := os.OpenFile(filepath.Join(dir, "serve.log"), os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("new\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	data, _ = os.ReadFile(filepath.Join(dir, "serve.log"))
	if string(data) != "new\n" {
		t.Fatalf("active after append = %q", data)
	}
}

func TestRotateByAge(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	writeFile(t, filepath.Join(dir, "serve.err.log"), "old\n", now.Add(-25*time.Hour))
	rep, err := Prune(dir, DefaultPolicy(), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rotated) != 1 {
		t.Fatalf("rotated = %v", rep.Rotated)
	}
	if _, err := os.Stat(filepath.Join(dir, "serve.err.log.1")); err != nil {
		t.Fatal(err)
	}
}

func TestKeepAndRetention(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	// Existing chain: .1 newest of the archives, .2 older, .3 excess for Keep=2.
	writeFile(t, filepath.Join(dir, "serve.log.1"), "one", now.Add(-24*time.Hour))
	writeFile(t, filepath.Join(dir, "serve.log.2"), "two", now.Add(-48*time.Hour))
	writeFile(t, filepath.Join(dir, "serve.log.3"), "three", now.Add(-72*time.Hour))
	writeFile(t, filepath.Join(dir, "serve.log.9"), "nine", now.Add(-time.Hour))
	writeFile(t, filepath.Join(dir, "serve.log.keep"), "not numbered", now.Add(-30*24*time.Hour))
	writeFile(t, filepath.Join(dir, "serve.log"), "active", now)
	writeFile(t, filepath.Join(dir, "serve.log.old"), "not numbered", now.Add(-30*24*time.Hour))

	p := Policy{Keep: 2, MaxBytes: 100, Retention: 7 * 24 * time.Hour}
	rep, err := Prune(dir, p, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rotated) != 0 {
		t.Fatalf("active should not rotate: %+v", rep.Rotated)
	}
	// .3 and .9 are excess (Keep=2); the two non-numbered files stay.
	for _, gone := range []string{"serve.log.3", "serve.log.9"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Errorf("%s should be deleted", gone)
		}
	}
	for _, kept := range []string{"serve.log.1", "serve.log.2", "serve.log.keep", "serve.log.old", "serve.log"} {
		if _, err := os.Stat(filepath.Join(dir, kept)); err != nil {
			t.Errorf("%s should remain: %v", kept, err)
		}
	}

	// Expired archives go even when numbering is within Keep.
	writeFile(t, filepath.Join(dir, "serve.log.1"), "expired", now.Add(-8*24*time.Hour))
	writeFile(t, filepath.Join(dir, "serve.log.2"), "fresh", now.Add(-1*24*time.Hour))
	rep, err = Prune(dir, p, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "serve.log.1")); !os.IsNotExist(err) {
		t.Error("expired .1 should be deleted")
	}
	if _, err := os.Stat(filepath.Join(dir, "serve.log.2")); err != nil {
		t.Error("fresh .2 should remain")
	}
}

func TestRotationShiftsArchives(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	writeFile(t, filepath.Join(dir, "serve.log.1"), "older-archive", now.Add(-24*time.Hour))
	writeFile(t, filepath.Join(dir, "serve.log.2"), "oldest-archive", now.Add(-48*time.Hour))
	writeFile(t, filepath.Join(dir, "serve.log"), "current-run", now.Add(-25*time.Hour))

	p := Policy{Keep: 2, MaxBytes: 100, RotateAge: 24 * time.Hour, Retention: 7 * 24 * time.Hour}
	rep, err := Prune(dir, p, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Rotated) != 1 {
		t.Fatalf("rotated = %v", rep.Rotated)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "serve.log.1")); string(data) != "current-run" {
		t.Fatalf(".1 = %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "serve.log.2")); string(data) != "older-archive" {
		t.Fatalf(".2 = %q", data)
	}
	// .2's prior content fell off the Keep=2 window.
	if _, err := os.Stat(filepath.Join(dir, "serve.log.3")); !os.IsNotExist(err) {
		t.Fatal(".3 should not exist with Keep=2")
	}
}

func TestPolicyFromEnv(t *testing.T) {
	t.Setenv("ORIEL_LOG_MAX_MB", "2")
	t.Setenv("ORIEL_LOG_ROTATE_HOURS", "6")
	t.Setenv("ORIEL_LOG_RETENTION_DAYS", "14")
	t.Setenv("ORIEL_LOG_KEEP", "3")
	t.Setenv("ORIEL_LOG_BOGUS", "x")
	p := PolicyFromEnv()
	if p.MaxBytes != 2<<20 || p.RotateAge != 6*time.Hour || p.Retention != 14*24*time.Hour || p.Keep != 3 {
		t.Fatalf("policy = %+v", p)
	}
	if vars := EnvVars(); len(vars) != 4 {
		t.Fatalf("EnvVars = %v", vars)
	}
}

func TestMissingDirIsNotAnError(t *testing.T) {
	rep, err := Prune(filepath.Join(t.TempDir(), "missing"), DefaultPolicy(), time.Now())
	if err != nil || len(rep.Rotated) != 0 || len(rep.Deleted) != 0 {
		t.Fatalf("missing dir: %+v %v", rep, err)
	}
}
