// Package jobs provides a context-controlled, panic-safe in-process background
// job scheduler for SQLite WAL checkpoints, hot backups, and temp-file cleanup.
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/otuschhoff/okuri/db"
)

const (
	defaultJobTimeout = 5 * time.Minute
	backupTimeLayout  = "20060102-150405"
)

// Job defines a periodic background maintenance task.
type Job struct {
	Name     string
	Interval time.Duration
	Timeout  time.Duration
	Fn       func(ctx context.Context) error
}

// JobStatus snapshots the execution telemetry of a registered [Job].
type JobStatus struct {
	Name         string        `json:"name"`
	Interval     time.Duration `json:"interval"`
	LastRun      time.Time     `json:"last_run,omitzero"`
	LastDuration time.Duration `json:"last_duration"`
	LastError    string        `json:"last_error,omitempty"`
	RunCount     int64         `json:"run_count"`
	PanicCount   int64         `json:"panic_count"`
}

type jobEntry struct {
	job    Job
	status JobStatus
}

// Scheduler runs registered [Job] instances on independent tickers with panic recovery.
type Scheduler struct {
	logger *slog.Logger
	now    func() time.Time

	mu      sync.Mutex
	entries map[string]*jobEntry
	wg      sync.WaitGroup
}

// NewScheduler constructs a [Scheduler].
func NewScheduler(logger *slog.Logger, now func() time.Time) *Scheduler {
	if logger == nil {
		logger = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &Scheduler{
		logger:  logger,
		now:     now,
		entries: make(map[string]*jobEntry),
	}
}

// Register adds job to s. Duplicate or invalid jobs return an error.
func (s *Scheduler) Register(job Job) error {
	name := strings.TrimSpace(job.Name)
	if name == "" || job.Interval <= 0 || job.Fn == nil {
		return fmt.Errorf("invalid job definition %q: name, positive interval, and Fn are required", job.Name)
	}
	if job.Timeout <= 0 {
		job.Timeout = defaultJobTimeout
	}
	job.Name = name

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.entries[name]; exists {
		return fmt.Errorf("job %q already registered", name)
	}
	s.entries[name] = &jobEntry{
		job:    job,
		status: JobStatus{Name: name, Interval: job.Interval},
	}
	return nil
}

// Start launches ticker goroutines for all registered jobs until ctx is canceled.
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	list := make([]*jobEntry, 0, len(s.entries))
	for _, e := range s.entries {
		list = append(list, e)
	}
	s.mu.Unlock()

	for _, entry := range list {
		s.wg.Go(func() {
			ticker := time.NewTicker(entry.job.Interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					_ = s.executeEntry(ctx, entry)
				}
			}
		})
	}
}

// Wait blocks until all goroutines started by [Start] have exited.
func (s *Scheduler) Wait() {
	s.wg.Wait()
}

// RunNow triggers a registered job immediately and returns its error (if any).
func (s *Scheduler) RunNow(ctx context.Context, name string) error {
	s.mu.Lock()
	entry, ok := s.entries[strings.TrimSpace(name)]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("job %q not found", name)
	}
	return s.executeEntry(ctx, entry)
}

// Status returns a deterministic, name-sorted snapshot of all registered jobs.
func (s *Scheduler) Status() []JobStatus {
	s.mu.Lock()
	out := make([]JobStatus, 0, len(s.entries))
	for _, e := range s.entries {
		out = append(out, e.status)
	}
	s.mu.Unlock()
	slices.SortFunc(out, func(a, b JobStatus) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (s *Scheduler) executeEntry(parentCtx context.Context, entry *jobEntry) error {
	runCtx, cancel := context.WithTimeout(parentCtx, entry.job.Timeout)
	defer cancel()

	start := s.now().UTC()
	var runErr error
	panicked := false
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				panicked = true
				s.logger.ErrorContext(
					runCtx,
					"scheduled job panic recovered",
					"job", entry.job.Name,
					"panic", rec,
					"stack", string(debug.Stack()),
				)
				runErr = fmt.Errorf("job %q panicked: %v", entry.job.Name, rec)
			}
		}()
		runErr = entry.job.Fn(runCtx)
	}()
	dur := s.now().UTC().Sub(start)

	s.mu.Lock()
	entry.status.LastRun = start
	entry.status.LastDuration = dur
	entry.status.RunCount++
	if panicked {
		entry.status.PanicCount++
	}
	if runErr != nil {
		entry.status.LastError = runErr.Error()
	} else {
		entry.status.LastError = ""
	}
	s.mu.Unlock()

	if runErr != nil {
		s.logger.WarnContext(runCtx, "scheduled job failed", "job", entry.job.Name, "error", runErr.Error())
	}
	return runErr
}

// NewSQLiteCheckpointJob returns a [Job] that flushes and truncates the SQLite WAL file.
func NewSQLiteCheckpointJob(h *db.Handle, interval time.Duration) Job {
	return Job{
		Name:     "sqlite-wal-checkpoint",
		Interval: interval,
		Timeout:  defaultJobTimeout,
		Fn: func(ctx context.Context) error {
			if err := db.Checkpoint(ctx, h); err != nil {
				return fmt.Errorf("sqlite checkpoint job: %w", err)
			}
			return nil
		},
	}
}

// NewSQLiteBackupJob returns a [Job] that creates a timestamped VACUUM INTO hot backup in backupDir.
func NewSQLiteBackupJob(h *db.Handle, backupDir string, interval time.Duration) Job {
	return Job{
		Name:     "sqlite-hot-backup",
		Interval: interval,
		Timeout:  defaultJobTimeout,
		Fn: func(ctx context.Context) error {
			name := "okuri-" + time.Now().UTC().Format(backupTimeLayout) + ".db"
			dest := filepath.Join(backupDir, name)
			if err := db.HotBackup(ctx, h, dest); err != nil {
				return fmt.Errorf("sqlite backup job: %w", err)
			}
			return nil
		},
	}
}

// NewTempCleanupJob returns a [Job] that removes files older than maxAge from dir.
func NewTempCleanupJob(dir string, maxAge, interval time.Duration) Job {
	return Job{
		Name:     "temp-file-cleanup",
		Interval: interval,
		Timeout:  defaultJobTimeout,
		Fn: func(ctx context.Context) error {
			entries, err := os.ReadDir(dir)
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return fmt.Errorf("read temp dir %q: %w", dir, err)
			}
			cutoff := time.Now().UTC().Add(-maxAge)
			for _, ent := range entries {
				if ctx.Err() != nil {
					return fmt.Errorf("temp cleanup cancelled: %w", ctx.Err())
				}
				if ent.IsDir() {
					continue
				}
				info, statErr := ent.Info()
				if statErr != nil || info.ModTime().After(cutoff) {
					continue
				}
				_ = os.Remove(filepath.Join(dir, ent.Name()))
			}
			return nil
		},
	}
}
