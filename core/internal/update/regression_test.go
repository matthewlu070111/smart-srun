//go:build unix

package update

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/matthewlu070111/smart-srun/core/internal/domain"
)

// H15 -- ReadStatus must preserve a terminal failure's real code and message
// even more than 10 seconds after task.CreatedAt, while still turning a dead
// mid-run task (Running==true) into recovery_required.
func TestReadStatusPreservesTerminalFailureAfterTenSeconds(t *testing.T) {
	w, task, _, _, _ := workerFixture(t, "core", true)
	w.Source = &fixtureSource{fail: domain.Errorf(domain.CodeChecksumMismatch, "安装包校验和不一致")}
	if err := w.Run(context.Background()); err == nil {
		t.Fatal("expected checksum failure")
	}

	// Age the journal beyond the 10-second crash-detection window.
	aged, err := ReadTask(w.Paths)
	if err != nil {
		t.Fatalf("ReadTask: %v", err)
	}
	aged.CreatedAt = time.Now().UTC().Add(-60 * time.Second)
	if err := writeState(w.Paths.Journal(), aged); err != nil {
		t.Fatalf("write aged journal: %v", err)
	}

	status, err := ReadStatus(w.Paths)
	if err != nil {
		t.Fatalf("ReadStatus: %v", err)
	}
	if status.JobID != task.JobID || status.Running || status.OK {
		t.Fatalf("unexpected status flags: %+v", status)
	}
	if status.Code != domain.CodeChecksumMismatch {
		t.Errorf("Code = %s, want ChecksumMismatch", status.Code)
	}
	if !strings.Contains(status.Message, "校验和") {
		t.Errorf("Message = %q, lost original failure reason", status.Message)
	}

	// Contrast: if the snapshot still claims Running==true with no worker lock
	// held after 10s, ReadStatus must report crash recovery_required.
	crashed := taskStatus(aged, "installing", "正在安装")
	if err := writeState(w.Paths.Status(), crashed); err != nil {
		t.Fatalf("write crashed status: %v", err)
	}
	status, err = ReadStatus(w.Paths)
	if err != nil {
		t.Fatalf("ReadStatus crashed: %v", err)
	}
	if status.Running || status.Code != domain.CodeRecoveryRequired || status.Phase != "recovery_required" {
		t.Fatalf("crashed task not flagged for recovery: %+v", status)
	}
}

func TestSuccessSnapshotDoesNotOutrunTheUpdateJournal(t *testing.T) {
	w, task, _, _, _ := workerFixture(t, "bundle", true)
	task.CreatedAt = time.Now().UTC().Add(-time.Minute)
	task.Phase = "verifying"
	if err := writeState(w.Paths.Journal(), task); err != nil {
		t.Fatal(err)
	}
	// finish writes the snapshot before the recovery receipt and journal removal.
	done := taskStatus(task, "completed", "更新完成")
	done.Running, done.OK = false, true
	if err := writeState(w.Paths.Status(), done); err != nil {
		t.Fatal(err)
	}
	lock, err := acquireLock(w.Paths.WorkerLock())
	if err != nil {
		t.Fatal(err)
	}
	status, err := ReadStatus(w.Paths)
	lock.Close()
	if err != nil || !status.Running || status.OK || status.Phase != "verifying" {
		t.Errorf("reported success while still finalizing: %+v %v", status, err)
	}
	status, err = ReadStatus(w.Paths)
	if err != nil || status.Running || status.OK || status.Code != domain.CodeRecoveryRequired {
		t.Errorf("lost interrupted finalization: %+v %v", status, err)
	}
	if err := os.Remove(w.Paths.Journal()); err != nil {
		t.Fatal(err)
	}
	if status, err := ReadStatus(w.Paths); err != nil || status.Running || !status.OK || status.Phase != "completed" {
		t.Errorf("completed task was not readable after journal removal: %+v %v", status, err)
	}
}

// H16 -- Concurrent ReadStatus probes use LOCK_SH and must never report false
// WorkerActive to one another or block a starting Worker.
func TestConcurrentLockHeldProbesDoNotContend(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "worker.lock")
	if err := os.WriteFile(lockPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			for j := 0; j < 25; j++ {
				held, err := lockHeld(lockPath)
				if err != nil {
					errs <- err
					return
				}
				if held {
					errs <- domain.Errorf(domain.CodeBusy, "shared probe saw false contention")
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

// M18 -- QueueRecovery preserves an intact private worker binary already on
// tmpfs instead of overwriting it with executable; pre-install cancellation
// cleans up its empty backup directory without evicting older valid backups.
func TestQueueRecoveryPreservesValidWorkerAndPreInstallCancelPreservesRetention(t *testing.T) {
	w, task, _, _, executable := workerFixture(t, "bundle", true)
	// Seed two older completed valid backups.
	olderIDs := []string{newID(), newID()}
	for i, id := range olderIDs {
		dir := w.Paths.Backup(id)
		if err := privateDir(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"v":1}`), 0o600); err != nil {
			t.Fatal(err)
		}
		receipt := backupReceipt{
			SchemaVersion: 1,
			JobID:         id,
			CompletedAt:   time.Now().UTC().Add(-time.Duration(2-i) * time.Hour),
			BackupFiles:   []string{"config.json"},
		}
		if err := writeState(filepath.Join(dir, "result.json"), receipt); err != nil {
			t.Fatal(err)
		}
	}

	// Fail during prepare (before install boundary).
	w.Source = &fixtureSource{fail: domain.Errorf(domain.CodeTransportFailure, "offline")}
	if err := w.Run(context.Background()); err == nil {
		t.Fatal("expected prepare failure")
	}

	// Replace the host executable with a distinct marker; QueueRecovery must keep
	// the intact staged paths.Worker() instead of overwriting it.
	stagedBefore, err := os.ReadFile(w.Paths.Worker())
	if err != nil {
		t.Fatalf("read staged worker: %v", err)
	}
	if err := os.WriteFile(executable, []byte("broken-upgraded-binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := QueueRecovery(w.Paths, executable, func() error { return nil }); err != nil {
		t.Fatalf("QueueRecovery: %v", err)
	}
	stagedAfter, err := os.ReadFile(w.Paths.Worker())
	if err != nil || string(stagedAfter) != string(stagedBefore) {
		t.Fatal("QueueRecovery overwrote the intact staged private worker")
	}

	// Run recovery for the pre-install failure -> cancelled, older 2 backups preserved!
	if err := w.Run(context.Background()); err != nil {
		t.Fatalf("recover run: %v", err)
	}
	for _, id := range olderIDs {
		if _, err := os.Stat(filepath.Join(w.Paths.Backup(id), "result.json")); err != nil {
			t.Errorf("older retained backup %s was evicted by pre-install cancel: %v", id, err)
		}
	}
	if _, err := os.Lstat(w.Paths.Backup(task.JobID)); !os.IsNotExist(err) {
		t.Errorf("empty cancelled backup dir %s was left behind: %v", task.JobID, err)
	}
}
