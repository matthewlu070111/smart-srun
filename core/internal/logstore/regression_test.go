package logstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/matthewlu070111/smart-srun/core/internal/domain"
)

// M6 -- A cursor larger than the daemon's current sequence (e.g. after daemon
// restart) must report Dropped=true and return the current startup records.
func TestTailCursorAheadOfSequenceResetsAndReportsDropped(t *testing.T) {
	store, _ := newStore(t)
	store.Emit(noon, domain.LogInfo, EventDaemonStart, "started")
	store.Emit(noon.Add(time.Second), domain.LogInfo, EventActionResult, "ok")

	page := store.Tail(TailQuery{Cursor: 9999})
	if !page.Dropped {
		t.Fatal("Dropped = false, want true on cursor ahead of sequence")
	}
	if page.Cursor != 2 {
		t.Errorf("Cursor = %d, want 2", page.Cursor)
	}
	if len(page.Lines) != 2 {
		t.Fatalf("Lines = %d, want 2", len(page.Lines))
	}
}

// Download must return the tail (newest whole lines) when a log file exceeds
// MaxBytes rather than truncating from byte 0.
func TestDownloadReturnsTailWhenFileExceedsMaxBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plugin.log")
	var b strings.Builder
	for i := 0; i < 6000; i++ {
		b.WriteString("[2026-03-05 12:00:00] [INFO] event=action_result msg=line-")
		b.WriteString(strings.Repeat("a", 100))
		b.WriteByte('\n')
	}
	b.WriteString("[2026-03-05 12:59:59] [INFO] event=action_result msg=FINAL_MARKER\n")
	if err := os.WriteFile(path, []byte(b.String()), FileMode); err != nil {
		t.Fatal(err)
	}
	store := New(path)
	text, err := store.Download(0)
	if err != nil {
		t.Fatalf("Download: %v", err)
	}
	if !strings.Contains(text, "FINAL_MARKER") {
		t.Fatal("Download dropped the newest line when file exceeded MaxBytes")
	}
	firstLine := strings.SplitN(text, "\n", 2)[0]
	if !strings.HasPrefix(firstLine, "[2026-") {
		t.Errorf("Download returned a truncated partial first line: %q", firstLine)
	}
}
