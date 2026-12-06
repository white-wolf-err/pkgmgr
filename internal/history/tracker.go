package history

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

type activeOp struct {
	runID     string
	startedAt time.Time
	operation string
	mode      string
	command   string
	targets   []string
	planned   []string
	applied   []string
	seen      map[string]struct{}
	cancel    context.CancelFunc
}

// RunTracker coordinates crash-safe and signal-safe lifecycle logging across
// an entire application session and any package or repo transactions within it.
type RunTracker struct {
	store         *Store
	mu            sync.Mutex
	seq           atomic.Uint64
	sessionID     string
	sessionStart  time.Time
	sessionArgs   string
	sessionMode   string
	active        *activeOp
	sessionOpen   bool
	sessionEnded  bool
	skipActiveRun bool
}

// NewTracker creates a RunTracker backed by store (safe even when store is nil).
func NewTracker(store *Store) *RunTracker {
	return &RunTracker{store: store}
}

// SetSkipActiveRun disables active_run.json crash-marker writes (used for read-only
// --dry-run sessions so they never overwrite a concurrent live session's crash marker).
func (t *RunTracker) SetSkipActiveRun(skip bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.skipActiveRun = skip
	t.mu.Unlock()
}

func (t *RunTracker) nextID(prefix string) string {
	n := t.seq.Add(1)
	return fmt.Sprintf("%s-%d-%d-%d", prefix, time.Now().UnixNano(), os.Getpid(), n)
}

// BeginSession logs session startup and registers the active-session marker.
func (t *RunTracker) BeginSession(mode, argsSummary string) string {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.sessionOpen {
		return t.sessionID
	}
	t.sessionID = t.nextID("sess")
	t.sessionStart = time.Now()
	t.sessionArgs = argsSummary
	t.sessionMode = mode
	t.sessionOpen = true
	t.sessionEnded = false

	if t.store != nil {
		_ = t.store.AppendTx(TxRecord{
			RunID:     t.sessionID,
			Event:     "session_start",
			Timestamp: t.sessionStart,
			Status:    "started",
			Operation: "session",
			Mode:      mode,
			Command:   argsSummary,
			Success:   true,
		})
		if !t.skipActiveRun {
			_ = t.store.WriteActiveRun(ActiveRunState{
				PID:       os.Getpid(),
				SessionID: t.sessionID,
				Event:     "session_start",
				StartedAt: t.sessionStart,
				Operation: "session",
				Mode:      mode,
				Command:   argsSummary,
			})
		}
	}
	return t.sessionID
}

// BeginOperation records transaction start and writes active_run.json before spawning subprocesses.
func (t *RunTracker) BeginOperation(operation, mode, command string, targets, planned []string, cancel context.CancelFunc) string {
	t.mu.Lock()
	defer t.mu.Unlock()

	runID := t.nextID("op")
	now := time.Now()
	op := &activeOp{
		runID:     runID,
		startedAt: now,
		operation: operation,
		mode:      mode,
		command:   command,
		targets:   append([]string(nil), targets...),
		planned:   append([]string(nil), planned...),
		seen:      make(map[string]struct{}),
		cancel:    cancel,
	}
	t.active = op

	if t.store != nil {
		_ = t.store.AppendTx(TxRecord{
			RunID:     runID,
			Event:     "tx_start",
			Timestamp: now,
			Status:    "started",
			Operation: operation,
			Mode:      mode,
			Command:   command,
			Targets:   op.targets,
			Packages:  op.planned,
			Success:   true,
		})
		if !t.skipActiveRun {
			_ = t.store.WriteActiveRun(ActiveRunState{
				PID:             os.Getpid(),
				SessionID:       t.sessionID,
				RunID:           runID,
				Event:           "tx_start",
				StartedAt:       now,
				Operation:       operation,
				Mode:            mode,
				Command:         command,
				Targets:         op.targets,
				PlannedPackages: op.planned,
			})
		}
	}
	return runID
}

// RecordPackageChange tracks an individual package install/upgrade/remove observed in live output.
func (t *RunTracker) RecordPackageChange(action, pkgName string) {
	if t == nil || pkgName == "" {
		return
	}
	entry := pkgName
	if action != "" {
		entry = action + ":" + pkgName
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.active == nil {
		return
	}
	if _, exists := t.active.seen[entry]; exists {
		return
	}
	t.active.seen[entry] = struct{}{}
	t.active.applied = append(t.active.applied, entry)

	if t.store != nil && !t.skipActiveRun {
		_ = t.store.WriteActiveRun(ActiveRunState{
			PID:             os.Getpid(),
			SessionID:       t.sessionID,
			RunID:           t.active.runID,
			Event:           "tx_start",
			StartedAt:       t.active.startedAt,
			Operation:       t.active.operation,
			Mode:            t.active.mode,
			Command:         t.active.command,
			Targets:         t.active.targets,
			PlannedPackages: t.active.planned,
			AppliedPackages: append([]string(nil), t.active.applied...),
		})
	}
}

// FinishOperation finalizes the active operation record with status, applied packages, and timing.
func (t *RunTracker) FinishOperation(runID, status string, success bool, exitCode int, errDetail, sig string, extraPkgs []string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	op := t.active
	if op == nil || (runID != "" && op.runID != runID) {
		t.mu.Unlock()
		return
	}
	t.active = nil

	pkgs := append([]string(nil), op.applied...)
	for _, p := range extraPkgs {
		if p == "" {
			continue
		}
		if _, ok := op.seen[p]; !ok {
			op.seen[p] = struct{}{}
			pkgs = append(pkgs, p)
		}
	}
	if len(pkgs) == 0 && success {
		pkgs = append([]string(nil), op.planned...)
	}
	dur := time.Since(op.startedAt).Milliseconds()
	sessionID := t.sessionID
	sessionOpen := t.sessionOpen
	sessionStart := t.sessionStart
	sessionMode := t.sessionMode
	sessionArgs := t.sessionArgs
	t.mu.Unlock()

	if status == "" {
		if success {
			status = "success"
		} else {
			status = "failed"
		}
	}

	if t.store != nil {
		_ = t.store.AppendTx(TxRecord{
			RunID:       op.runID,
			Event:       "tx_done",
			Timestamp:   time.Now(),
			Status:      status,
			Operation:   op.operation,
			Mode:        op.mode,
			Command:     op.command,
			Targets:     op.targets,
			Packages:    pkgs,
			Success:     success,
			ExitCode:    exitCode,
			DurationMs:  dur,
			Signal:      sig,
			ErrorDetail: errDetail,
		})
		t.mu.Lock()
		if !t.sessionEnded && !t.skipActiveRun {
			if sessionOpen {
				_ = t.store.WriteActiveRun(ActiveRunState{
					PID:       os.Getpid(),
					SessionID: sessionID,
					Event:     "session_start",
					StartedAt: sessionStart,
					Operation: "session",
					Mode:      sessionMode,
					Command:   sessionArgs,
				})
			} else {
				_ = t.store.ClearActiveRun()
			}
		}
		t.mu.Unlock()
	}
}

// RecordInstant logs a single-step non-subprocess operation (e.g. dry-run, repo reorder, rollback).
func (t *RunTracker) RecordInstant(event, operation, mode, status, command string, targets, packages []string, success bool, errDetail string) {
	if t == nil || t.store == nil {
		return
	}
	_ = t.store.AppendTx(TxRecord{
		RunID:       t.nextID("op"),
		Event:       event,
		Timestamp:   time.Now(),
		Status:      status,
		Operation:   operation,
		Mode:        mode,
		Command:     command,
		Targets:     targets,
		Packages:    packages,
		Success:     success,
		ErrorDetail: errDetail,
	})
}

// CancelActive cancels any in-flight tracked operation context and reports whether one was active.
func (t *RunTracker) CancelActive() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	op := t.active
	var cancel context.CancelFunc
	if op != nil {
		cancel = op.cancel
	}
	t.mu.Unlock()
	if cancel != nil {
		cancel()
		return true
	}
	return false
}

// EndSession is idempotent and guarantees both any still-active operation AND
// the session itself are flushed synchronously on clean exit, Ctrl+C, SIGHUP, SIGTERM, or panic.
func (t *RunTracker) EndSession(status, sig, errDetail string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.sessionEnded {
		t.mu.Unlock()
		return
	}
	t.sessionEnded = true
	op := t.active
	t.active = nil
	sessionID := t.sessionID
	sessionOpen := t.sessionOpen
	sessionStart := t.sessionStart
	sessionMode := t.sessionMode
	sessionArgs := t.sessionArgs
	t.mu.Unlock()

	if op != nil {
		if op.cancel != nil {
			op.cancel()
		}
		if t.store != nil {
			opStatus := status
			if opStatus == "" || opStatus == "closed" {
				opStatus = "interrupted"
			}
			opErr := errDetail
			if opErr == "" {
				opErr = "process terminated during active operation"
			}
			_ = t.store.AppendTx(TxRecord{
				RunID:       op.runID,
				Event:       "tx_done",
				Timestamp:   time.Now(),
				Status:      opStatus,
				Operation:   op.operation,
				Mode:        op.mode,
				Command:     op.command,
				Targets:     op.targets,
				Packages:    append([]string(nil), op.applied...),
				Success:     false,
				ExitCode:    -1,
				DurationMs:  time.Since(op.startedAt).Milliseconds(),
				Signal:      sig,
				ErrorDetail: opErr,
			})
		}
	}

	if sessionOpen && t.store != nil {
		if status == "" {
			status = "closed"
		}
		_ = t.store.AppendTx(TxRecord{
			RunID:       sessionID,
			Event:       "session_end",
			Timestamp:   time.Now(),
			Status:      status,
			Operation:   "session",
			Mode:        sessionMode,
			Command:     sessionArgs,
			Success:     status == "closed",
			Signal:      sig,
			DurationMs:  time.Since(sessionStart).Milliseconds(),
			ErrorDetail: errDetail,
		})
	}
	if t.store != nil {
		t.mu.Lock()
		if !t.skipActiveRun {
			_ = t.store.ClearActiveRun()
		}
		t.mu.Unlock()
	}
}
