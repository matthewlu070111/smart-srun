package wireless

import (
	"os"
	"testing"
	"time"

	"github.com/matthewlu070111/smart-srun/core/internal/domain"
)

// H17 -- Corrupt journal must report present=true; corrupt backup or hash
// mismatch during rollback must transition the journal to PhaseRecoveryRequired
// instead of leaving it stuck in PhaseRollingBack forever.
func TestCorruptJournalReportsPresentAndCorruptBackupTransitionsToRecoveryRequired(t *testing.T) {
	t.Run("corrupt journal present", func(t *testing.T) {
		where := Paths{Dir: t.TempDir()}
		if err := os.WriteFile(where.journal(), []byte("{broken"), FileMode); err != nil {
			t.Fatal(err)
		}
		_, present, err := where.LoadJournal()
		if err == nil {
			t.Fatal("accepted corrupt journal")
		}
		if !present {
			t.Fatal("present = false for corrupt journal on disk, want true")
		}
	})

	t.Run("corrupt backup transitions to recovery_required", func(t *testing.T) {
		store := homeStore()
		where := Paths{Dir: t.TempDir()}
		tx, err := Begin(t.Context(), store, where, campusPlan(), fixedClock(epoch))
		if err != nil {
			t.Fatalf("Begin: %v", err)
		}
		if err := tx.Apply(t.Context(), campusPlan().Changes); err != nil {
			t.Fatalf("Apply: %v", err)
		}
		// Corrupt the backup file on disk.
		if err := os.WriteFile(where.backup(), []byte("{broken"), FileMode); err != nil {
			t.Fatal(err)
		}
		outcome, err := tx.Rollback(t.Context())
		if err == nil {
			t.Fatal("rollback succeeded with corrupt backup")
		}
		if outcome.Phase != PhaseRecoveryRequired {
			t.Errorf("outcome.Phase = %s, want recovery_required", outcome.Phase)
		}
		if code, _ := domain.CodeOf(err); code != domain.CodeRecoveryRequired {
			t.Errorf("code = %s, want RecoveryRequired", code)
		}
		j, present, loadErr := where.LoadJournal()
		if loadErr != nil || !present || j.Phase != PhaseRecoveryRequired {
			t.Fatalf("persisted journal = %+v present=%v err=%v, want recovery_required", j, present, loadErr)
		}
	})
}

// H17 -- Group.Recover cleans up PhaseBackedUp even after config revision
// changes, and BeginGroup cleans up a stale terminal PhaseRolledBack group file.
func TestGroupRecoverCleansBackedUpAcrossRevisionAndBeginGroupClearsStaleTerminal(t *testing.T) {
	g, s, p := groupFixture(t)
	// Crash before Apply (still PhaseBackedUp), then config revision bumps 7 -> 9.
	if err := g.Recover(t.Context(), 9, nil); err != nil {
		t.Fatalf("Group.Recover on PhaseBackedUp after revision bump: %v", err)
	}
	if _, found, err := LoadGroup(s, p, nil); err != nil || found {
		t.Fatalf("PhaseBackedUp group survived Recover: found=%v err=%v", found, err)
	}

	// Simulate a stale terminal PhaseRolledBack group.json left by a failed clear.
	stale := &Group{
		store: s,
		paths: p,
		now:   fixedClock(epoch),
		record: groupRecord{
			Version:        1,
			TaskID:         "old",
			Phase:          PhaseRolledBack,
			Packages:       []string{"network"},
			ConfigRevision: 9,
			ExpiresAt:      epoch.Add(time.Minute),
			Salt:           "0123456789abcdef0123456789abcdef",
		},
	}
	if err := stale.save(); err != nil {
		t.Fatal(err)
	}
	next, err := BeginGroup(t.Context(), s, p, GroupPlan{
		TaskID:         "wizard-2",
		ConfigRevision: 9,
		ConfirmWithin:  15 * time.Minute,
		Packages: []PackagePlan{
			{Package: "network", Changes: []Change{{Key: ssid, Text: "new-iface"}}},
		},
	}, fixedClock(epoch))
	if err != nil {
		t.Fatalf("BeginGroup refused to replace stale PhaseRolledBack group: %v", err)
	}
	if next.TaskID() != "wizard-2" {
		t.Errorf("TaskID = %q, want wizard-2", next.TaskID())
	}
}
