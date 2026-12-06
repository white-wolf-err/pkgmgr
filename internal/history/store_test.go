package history

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBackupSaveListVerify(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	target := filepath.Join(dir, "pacman.conf")
	orig := []byte("[core]\nInclude = /etc/pacman.d/mirrorlist\n")
	if err := os.WriteFile(target, orig, 0o644); err != nil {
		t.Fatalf("write target: %v", err)
	}

	manifest, _, err := store.SaveBackup(target, "reorder repos", 5)
	if err != nil {
		t.Fatalf("SaveBackup failed: %v", err)
	}

	list, err := store.ListBackups()
	if err != nil || len(list) != 1 || list[0].ID != manifest.ID {
		t.Fatalf("unexpected backup list: %#v err=%v", list, err)
	}

	_, data, err := store.LoadBackup(manifest.ID)
	if err != nil || string(data) != string(orig) {
		t.Fatalf("LoadBackup failed: err=%v data=%q", err, string(data))
	}
}

func TestTrackerLogsOperationsInterruptsAndCrashRecovery(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	// 1. Simulate stale crash left by a dead PID.
	err = store.WriteActiveRun(ActiveRunState{
		PID:             999999,
		SessionID:       "sess-dead",
		RunID:           "op-dead",
		Event:           "tx_start",
		StartedAt:       time.Now().Add(-2 * time.Minute),
		Operation:       "install",
		Mode:            "non_interactive",
		Command:         "sudo pacman -S --needed jq",
		Targets:         []string{"install:extra/jq"},
		AppliedPackages: []string{"installing:oniguruma"},
	})
	if err != nil {
		t.Fatalf("WriteActiveRun failed: %v", err)
	}
	if err := store.ReconcileStaleRuns(); err != nil {
		t.Fatalf("ReconcileStaleRuns failed: %v", err)
	}

	// 2. Run a tracked session with an interrupted in-flight operation (simulating SIGHUP / terminal close).
	tr := NewTracker(store)
	tr.BeginSession("non_interactive", "--tab install")
	cancelled := false
	_ = tr.BeginOperation("install", "non_interactive", "sudo pacman -S jq", []string{"install:extra/jq"}, []string{"extra/jq"}, func() {
		cancelled = true
	})
	tr.RecordPackageChange("installing", "oniguruma")
	tr.RecordPackageChange("installing", "jq")
	tr.EndSession("terminated", "SIGHUP", "terminal closed unexpectedly")

	if !cancelled {
		t.Fatalf("expected EndSession to cancel active operation")
	}
	// Idempotent second call must not duplicate records.
	tr.EndSession("closed", "", "")

	recs, err := store.ReadRecent(20)
	if err != nil {
		t.Fatalf("ReadRecent failed: %v", err)
	}
	if len(recs) != 5 {
		t.Fatalf("expected 5 records (crashed, session_start, tx_start, tx_done, session_end), got %d: %+v", len(recs), recs)
	}
	if recs[0].Event != "session_end" || recs[0].Signal != "SIGHUP" {
		t.Fatalf("expected newest record session_end SIGHUP, got %+v", recs[0])
	}
	if recs[1].Event != "tx_done" || recs[1].Status != "terminated" || len(recs[1].Packages) != 2 {
		t.Fatalf("expected interrupted tx_done with 2 applied packages, got %+v", recs[1])
	}
	if recs[4].Status != "crashed" || recs[4].Signal != "SIGKILL/CRASH" {
		t.Fatalf("expected oldest record crashed recovery, got %+v", recs[4])
	}

	humanBytes, err := os.ReadFile(store.HumanLogPath())
	if err != nil {
		t.Fatalf("ReadFile operations.log failed: %v", err)
	}
	human := string(humanBytes)
	if !strings.Contains(human, "[TERMINATED]") || !strings.Contains(human, "installing:jq") || !strings.Contains(human, "SIGHUP") {
		t.Fatalf("unexpected operations.log content:\n%s", human)
	}

	// 3. Verify SetSkipActiveRun(true) preserves an existing live session's active_run.json
	// while still logging dry-run session_start/session_end records.
	liveMarker := ActiveRunState{
		PID:       os.Getpid(),
		SessionID: "sess-live",
		Event:     "session_start",
		Operation: "session",
		Mode:      "non_interactive",
	}
	if err := store.WriteActiveRun(liveMarker); err != nil {
		t.Fatal(err)
	}
	dryTracker := NewTracker(store)
	dryTracker.SetSkipActiveRun(true)
	dryTracker.BeginSession("non_interactive+dry-run", "--dry-run")
	dryTracker.EndSession("closed", "", "")
	if _, err := os.Stat(store.ActiveRunPath()); err != nil {
		t.Fatalf("dry-run session must not remove live active_run.json: %v", err)
	}
	_ = store.ClearActiveRun()

	// 4. Verify concurrent FinishOperation + EndSession never leaves a stale active_run.json.
	for i := 0; i < 20; i++ {
		ct := NewTracker(store)
		ct.BeginSession("non_interactive", "race-test")
		rid := ct.BeginOperation("install", "non_interactive", "pacman -S jq", nil, nil, nil)
		done := make(chan struct{})
		go func() {
			ct.FinishOperation(rid, "success", true, 0, "", "", nil)
			close(done)
		}()
		ct.EndSession("terminated", "SIGHUP", "closed")
		<-done
		if _, err := os.Stat(store.ActiveRunPath()); !os.IsNotExist(err) {
			t.Fatalf("expected active_run.json cleared after EndSession, stat err=%v", err)
		}
	}
}
