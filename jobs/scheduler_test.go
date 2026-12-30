package jobs_test

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otuschhoff/okuri/config"
	"github.com/otuschhoff/okuri/db"
	"github.com/otuschhoff/okuri/jobs"
)

func TestSchedulerRunNowPanicRecoveryAndSQLiteJobs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tmpDir := t.TempDir()
	h, err := db.OpenSQLite(ctx, config.SQLiteConfig{
		Path:         filepath.Join(tmpDir, "okuri-jobs.db"),
		MaxReadConns: 1,
		BusyTimeout:  time.Second,
	})
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })

	sched := jobs.NewScheduler(nil, nil)
	var panicOnce atomic.Bool
	if regErr := sched.Register(jobs.Job{
		Name:     "flaky-job",
		Interval: time.Hour,
		Fn: func(_ context.Context) error {
			if panicOnce.CompareAndSwap(false, true) {
				panic("unexpected boom")
			}
			return nil
		},
	}); regErr != nil {
		t.Fatalf("Register flaky-job: %v", regErr)
	}

	backupDir := filepath.Join(tmpDir, "backups")
	if regErr := sched.Register(jobs.NewSQLiteCheckpointJob(h, time.Hour)); regErr != nil {
		t.Fatalf("Register checkpoint: %v", regErr)
	}
	if regErr := sched.Register(jobs.NewSQLiteBackupJob(h, backupDir, time.Hour)); regErr != nil {
		t.Fatalf("Register backup: %v", regErr)
	}

	// First RunNow recovers panic cleanly; second succeeds.
	if runErr := sched.RunNow(ctx, "flaky-job"); runErr == nil {
		t.Fatal("expected error from panicking job")
	}
	if runErr := sched.RunNow(ctx, "flaky-job"); runErr != nil {
		t.Fatalf("second RunNow failed: %v", runErr)
	}

	if cpErr := sched.RunNow(ctx, "sqlite-wal-checkpoint"); cpErr != nil {
		t.Fatalf("checkpoint job: %v", cpErr)
	}
	if bkErr := sched.RunNow(ctx, "sqlite-hot-backup"); bkErr != nil {
		t.Fatalf("backup job: %v", bkErr)
	}
	files, err := os.ReadDir(backupDir)
	if err != nil || len(files) != 1 {
		t.Fatalf("backup dir files = (%d, %v), want 1", len(files), err)
	}

	statuses := sched.Status()
	if len(statuses) != 3 || statuses[0].Name != "flaky-job" || statuses[0].PanicCount != 1 || statuses[0].RunCount != 2 {
		t.Fatalf("unexpected statuses: %+v", statuses)
	}

	// Start and cancel cleanly.
	runCtx, cancel := context.WithCancel(ctx)
	sched.Start(runCtx)
	cancel()
	sched.Wait()
}
