// Package logs keeps oriel's launchd log files bounded.
//
// launchd opens StandardOutPath/StandardErrorPath once and keeps appending;
// it has no rotation of its own. oriel therefore prunes the files it is
// pointed at (ORIEL_LOG_DIR) with copy-truncate rotation: the live file is
// copied to serve.log.1 and truncated in place so launchd's open descriptor
// keeps working. Defaults: rotate daily or at 5 MiB, keep 7 archives, delete
// archives older than 7 days, checked hourly.
package logs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultMaxBytes      = 5 << 20
	DefaultRotateAge     = 24 * time.Hour
	DefaultRetention     = 7 * 24 * time.Hour
	DefaultKeep          = 7
	DefaultCheckInterval = time.Hour
)

// Policy controls rotation and deletion of one log directory.
type Policy struct {
	// Files are the active log base names in Dir (default serve.log, serve.err.log).
	Files []string
	// MaxBytes rotates an active file once it reaches this size.
	MaxBytes int64
	// RotateAge also rotates a non-empty active file once it is this old.
	RotateAge time.Duration
	// Retention deletes archived files older than this.
	Retention time.Duration
	// Keep is the maximum number of numbered archives kept per file.
	Keep int
}

// DefaultPolicy is the built-in policy: 5 MiB or 24h rotation, 7 archives,
// 7-day retention.
func DefaultPolicy() Policy {
	return Policy{
		Files:     []string{"serve.log", "serve.err.log"},
		MaxBytes:  DefaultMaxBytes,
		RotateAge: DefaultRotateAge,
		Retention: DefaultRetention,
		Keep:      DefaultKeep,
	}
}

// PolicyFromEnv overlays ORIEL_LOG_MAX_MB, ORIEL_LOG_ROTATE_HOURS,
// ORIEL_LOG_RETENTION_DAYS and ORIEL_LOG_KEEP onto the defaults. Invalid
// values are ignored.
func PolicyFromEnv() Policy {
	p := DefaultPolicy()
	if n := envInt("ORIEL_LOG_MAX_MB"); n > 0 {
		p.MaxBytes = int64(n) << 20
	}
	if n := envInt("ORIEL_LOG_ROTATE_HOURS"); n > 0 {
		p.RotateAge = time.Duration(n) * time.Hour
	}
	if n := envInt("ORIEL_LOG_RETENTION_DAYS"); n > 0 {
		p.Retention = time.Duration(n) * 24 * time.Hour
	}
	if n := envInt("ORIEL_LOG_KEEP"); n > 0 {
		p.Keep = n
	}
	return p
}

func envInt(name string) int {
	n, err := strconv.Atoi(strings.TrimSpace(os.Getenv(name)))
	if err != nil {
		return 0
	}
	return n
}

// EnvVars returns the non-empty ORIEL_LOG_* overrides for a plist.
func EnvVars() map[string]string {
	out := map[string]string{}
	for _, k := range []string{"ORIEL_LOG_MAX_MB", "ORIEL_LOG_ROTATE_HOURS", "ORIEL_LOG_RETENTION_DAYS", "ORIEL_LOG_KEEP"} {
		if v := strings.TrimSpace(os.Getenv(k)); v != "" {
			out[k] = v
		}
	}
	return out
}

func (p Policy) normalized() Policy {
	d := DefaultPolicy()
	if len(p.Files) == 0 {
		p.Files = d.Files
	}
	if p.MaxBytes <= 0 {
		p.MaxBytes = d.MaxBytes
	}
	if p.RotateAge <= 0 {
		p.RotateAge = d.RotateAge
	}
	if p.Retention <= 0 {
		p.Retention = d.Retention
	}
	if p.Keep <= 0 {
		p.Keep = d.Keep
	}
	return p
}

// Report describes what one prune pass did.
type Report struct {
	Rotated []string
	Deleted []string
}

// Prune enforces the policy in dir. now is injectable for tests. It returns
// the first error encountered after best-effort processing of every file.
func Prune(dir string, p Policy, now time.Time) (Report, error) {
	p = p.normalized()
	var rep Report
	var errs []error
	for _, name := range p.Files {
		if name == "" || filepath.Base(name) != name {
			errs = append(errs, fmt.Errorf("invalid log file name %q", name))
			continue
		}
		active := filepath.Join(dir, name)

		// Always purge archives by age and excess index, even if the active
		// file does not need rotating right now.
		deleted, err := purgeArchives(dir, name, p, now)
		rep.Deleted = append(rep.Deleted, deleted...)
		if err != nil {
			errs = append(errs, err)
		}

		info, err := os.Stat(active)
		if err != nil {
			if !os.IsNotExist(err) {
				errs = append(errs, fmt.Errorf("stat %s: %w", active, err))
			}
			continue
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		tooBig := info.Size() >= p.MaxBytes
		tooOld := p.RotateAge > 0 && now.Sub(info.ModTime()) >= p.RotateAge
		if !tooBig && !tooOld {
			continue
		}
		if err := rotate(active, name, p, info); err != nil {
			errs = append(errs, err)
			continue
		}
		rep.Rotated = append(rep.Rotated, active)
	}
	return rep, errors.Join(errs...)
}

func purgeArchives(dir, name string, p Policy, now time.Time) ([]string, error) {
	var deleted []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	prefix := name + "."
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		idx, convErr := strconv.Atoi(strings.TrimPrefix(e.Name(), prefix))
		if convErr != nil || idx < 1 {
			continue // not one of our numbered archives
		}
		path := filepath.Join(dir, e.Name())
		info, statErr := e.Info()
		if statErr != nil {
			if os.IsNotExist(statErr) {
				continue
			}
			return deleted, fmt.Errorf("stat %s: %w", path, statErr)
		}
		expired := now.Sub(info.ModTime()) >= p.Retention
		excess := idx > p.Keep
		if expired || excess {
			if rmErr := os.Remove(path); rmErr != nil && !os.IsNotExist(rmErr) {
				return deleted, fmt.Errorf("remove %s: %w", path, rmErr)
			}
			deleted = append(deleted, path)
		}
	}
	return deleted, nil
}

func archivePath(dir, name string, n int) string {
	return filepath.Join(dir, name+"."+strconv.Itoa(n))
}

// rotate copies the active file to name.1 (so launchd's open descriptor keeps
// pointing at the live file) and truncates the active file in place. Older
// archives shift up by one; the archive's mtime is the original log's mtime so
// retention stays meaningful.
func rotate(active, name string, p Policy, info os.FileInfo) error {
	dir := filepath.Dir(active)
	// Shift .(Keep-1) .. .1 upward, dropping anything at Keep.
	for i := p.Keep - 1; i >= 1; i-- {
		src := archivePath(dir, name, i)
		if _, err := os.Stat(src); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("stat %s: %w", src, err)
		}
		dst := archivePath(dir, name, i+1)
		_ = os.Remove(dst)
		if err := os.Rename(src, dst); err != nil {
			return fmt.Errorf("rotate %s: %w", src, err)
		}
	}

	src, err := os.Open(active)
	if err != nil {
		return fmt.Errorf("open %s: %w", active, err)
	}
	defer src.Close()
	tmp, err := os.CreateTemp(dir, "."+name+".rotate-*")
	if err != nil {
		return fmt.Errorf("create archive temp: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := io.Copy(tmp, src); err != nil {
		tmp.Close()
		return fmt.Errorf("copy %s: %w", active, err)
	}
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		tmp.Close()
		return fmt.Errorf("chmod archive: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("sync archive: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close archive: %w", err)
	}
	if err := os.Chtimes(tmpName, info.ModTime(), info.ModTime()); err != nil {
		return fmt.Errorf("timestamp archive: %w", err)
	}
	final := archivePath(dir, name, 1)
	if err := os.Rename(tmpName, final); err != nil {
		return fmt.Errorf("install archive %s: %w", final, err)
	}

	// Copy-truncate: launchd opened the live path once; truncating in place
	// keeps that descriptor valid and O_APPEND writes resume at offset 0.
	if err := os.Truncate(active, 0); err != nil {
		return fmt.Errorf("truncate %s: %w", active, err)
	}
	return nil
}

// Run prunes dir immediately and then on every interval tick until ctx is
// cancelled. A non-positive interval uses DefaultCheckInterval.
func Run(ctx context.Context, dir string, p Policy, interval time.Duration) {
	if interval <= 0 {
		interval = DefaultCheckInterval
	}
	prune := func() {
		if _, err := Prune(dir, p, time.Now()); err != nil {
			log.Printf("oriel log prune: %v", err)
		}
	}
	prune()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			prune()
		}
	}
}
