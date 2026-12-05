package runner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/history"
)

func TestParsePacmanLine(t *testing.T) {
	tests := []struct {
		line      string
		wantKind  EventKind
		wantPkg   string
		wantCur   int
		wantTot   int
		wantPhase string
	}{
		{"\x1b[?25l:: Synchronizing package databases...", EventPhase, "", 0, 0, "Synchronizing package databases"},
		{"Package (5)   New Version   Net Change", EventPackageTotal, "", 0, 5, ""},
		{"jq-1.8.2-1-x86_64 downloading...", EventDownload, "jq-1.8.2-1-x86_64", 0, 0, ""},
		{"resolving dependencies...", EventPhase, "", 0, 0, "resolving dependencies"},
		{"(1/3) installing jq...", EventPkgProgress, "jq", 1, 3, ""},
		{"installing oniguruma...", EventPkgProgress, "oniguruma", 0, 0, ""},
		{"(2/3) upgrading firefox...", EventPkgProgress, "firefox", 2, 3, ""},
		{"(1/2) Arming ConditionNeedsUpdate...", EventHookProgress, "", 1, 2, "Arming ConditionNeedsUpdate"},
		{"warning: directory permissions differ on /boot/", EventWarning, "", 0, 0, ""},
		{"error: failed to prepare transaction (could not satisfy dependencies)", EventError, "", 0, 0, ""},
	}
	for _, tc := range tests {
		ev := ParsePacmanLine(tc.line)
		if ev.Kind != tc.wantKind {
			t.Fatalf("line %q: want kind %v, got %v", tc.line, tc.wantKind, ev.Kind)
		}
		if ev.PkgName != tc.wantPkg || ev.Current != tc.wantCur || ev.Total != tc.wantTot {
			t.Fatalf("line %q: got pkg=%q %d/%d", tc.line, ev.PkgName, ev.Current, ev.Total)
		}
		if tc.wantPhase != "" && ev.Phase != tc.wantPhase {
			t.Fatalf("line %q: want phase %q, got %q", tc.line, tc.wantPhase, ev.Phase)
		}
	}
}

func TestRunNonInteractiveLivePTYStreaming(t *testing.T) {
	specs := []backend.CommandSpec{{
		Name: "sh",
		Args: []string{"-c", "printf 'Package (2)\\nfoo downloading...\\ninstalling foo...\\ninstalling bar...\\n'"},
	}}

	var events []ProgressEvent
	res := RunNonInteractive(context.Background(), specs, nil, []string{"install:foo"}, func(ev ProgressEvent) {
		events = append(events, ev)
	})
	if !res.Success {
		t.Fatalf("expected PTY command to succeed, err=%s lines=%v", res.ErrorSummary, res.Lines)
	}
	var sawTotal, sawDL, sawInst int
	for _, ev := range events {
		switch ev.Kind {
		case EventPackageTotal:
			sawTotal = ev.Total
		case EventDownload:
			sawDL++
		case EventPkgProgress:
			sawInst++
		}
	}
	if sawTotal != 2 || sawDL != 1 || sawInst != 2 {
		t.Fatalf("unexpected PTY events: total=%d dl=%d inst=%d events=%+v", sawTotal, sawDL, sawInst, events)
	}
}

func TestSuggestInteractiveRetry(t *testing.T) {
	if !SuggestInteractiveRetry([]string{":: foo and bar are in conflict. Remove bar? [y/N]"}) {
		t.Fatalf("expected conflict suggestion")
	}
	if SuggestInteractiveRetry([]string{"error: target not found: nonexistentpkg"}) {
		t.Fatalf("did not expect interactive retry suggestion for missing package")
	}
}

func TestRunNonInteractiveTrackedCancellationAndFailure(t *testing.T) {
	store, err := history.NewStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}
	tracker := history.NewTracker(store)

	// 1. Test SIGINT / context cancellation mid-transaction logs partial installed packages + interrupted.
	ctx, cancel := context.WithCancel(context.Background())
	specs := []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "printf '(1/2) installing foo...\\n'; sleep 5"},
		Description: "Install foo",
	}}
	res := RunNonInteractiveTracked(ctx, specs, store, tracker, "", "install", []string{"install:foo"}, []string{"foo"}, cancel, func(ev ProgressEvent) {
		if ev.Kind == EventPkgProgress && ev.PkgName == "foo" {
			cancel()
		}
	})
	if res.Success || !res.UserAborted {
		t.Fatalf("expected cancelled run to report UserAborted=true, Success=false; got %+v", res)
	}

	// 2. Test command failure logs failed status and exit code.
	failSpecs := []backend.CommandSpec{{
		Name:        "sh",
		Args:        []string{"-c", "printf 'error: target not found: bar\\n' >&2; exit 2"},
		Description: "Install bar",
	}}
	failRes := RunNonInteractiveTracked(context.Background(), failSpecs, store, tracker, "", "install", []string{"install:bar"}, []string{"bar"}, nil, nil)
	if failRes.Success || failRes.ExitCode != 2 || !strings.Contains(failRes.ErrorSummary, "bar") {
		t.Fatalf("expected exit code 2 failure summary for bar, got %+v", failRes)
	}

	recs, err := store.ReadRecent(10)
	if err != nil || len(recs) < 4 {
		t.Fatalf("expected >=4 history records (starts+dones), got %d err=%v", len(recs), err)
	}
	if recs[0].Status != "failed" || recs[0].ExitCode != 2 {
		t.Fatalf("expected newest record failed exit 2, got %+v", recs[0])
	}
	if recs[2].Status != "interrupted" || recs[2].Signal != "SIGINT" || len(recs[2].Packages) != 1 || recs[2].Packages[0] != "installing:foo" {
		t.Fatalf("expected interrupted record with installing:foo and SIGINT, got %+v", recs[2])
	}
	_ = time.Millisecond
}
