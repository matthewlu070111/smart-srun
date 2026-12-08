package observe

import (
	"testing"
	"time"

	"github.com/matthewlu070111/smart-srun/core/internal/domain"
)

// M10 -- ResetConfiguration must clear stale observations even when called
// with the same revision (e.g., after quiet switch or in-place line switch).
func TestResetConfigurationClearsObservationsAtSameRevision(t *testing.T) {
	store := New()
	store.SetRevision(5)
	store.Accept(Observation{
		AccountID:    "c1",
		Revision:     5,
		Generation:   1,
		Sequence:     1,
		Auth:         domain.AuthVerifiedSelf,
		Connectivity: domain.ConnectivityInternetReachable,
	})
	if got := len(store.Read().Accounts); got != 1 {
		t.Fatalf("accounts before reset = %d, want 1", got)
	}
	store.ResetConfiguration(5)
	if got := len(store.Read().Accounts); got != 0 {
		t.Fatalf("accounts after same-revision reset = %d, want 0", got)
	}
}

// M14 -- A late ActionFinished from a superseded action must not overwrite a
// newer action's terminal note after RunningAction has cleared.
func TestLateSupersededActionFinishedDoesNotClobberNewerNote(t *testing.T) {
	store := New()
	now := time.Date(2026, 3, 5, 12, 0, 0, 0, time.UTC)

	store.ActionStarted("c1", "act-1")
	store.ActionStarted("c1", "act-2")
	store.ActionFinished("c1", Note{
		ActionID: "act-2",
		Kind:     "manual_login",
		State:    "succeeded",
		Message:  "newer result",
		At:       now,
	})
	// Late completion for act-1 arrives after act-2 already finished.
	store.ActionFinished("c1", Note{
		ActionID: "act-1",
		Kind:     "maintain",
		State:    "cancelled",
		Message:  "stale result",
		At:       now.Add(-time.Second),
	})

	view, ok := store.Account("c1")
	if !ok || view.Note == nil {
		t.Fatal("missing account view note")
	}
	if view.Note.ActionID != "act-2" || view.Note.Message != "newer result" {
		t.Fatalf("Note = %+v, want act-2 preserved", view.Note)
	}
}
