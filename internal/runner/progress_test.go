package runner

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/history"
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

func TestParseTransactionStatsAcrossDistros(t *testing.T) {
	// Pacman output
	pacRes := TxResult{
		Success:         true,
		AppliedPackages: []string{"installing:jq", "upgrading:firefox"},
		Lines: []string{
			"Total Download Size:    12.50 MiB",
			"Total Installed Size:   48.00 MiB",
			"Net Upgrade Size:       -2.50 MiB",
		},
	}
	FinalizeTxStats(&pacRes, []string{"install:jq", "upgrade:firefox"})
	if pacRes.Stats.InstalledCount != 1 || pacRes.Stats.UpgradedCount != 1 || pacRes.Stats.RemovedCount != 0 {
		t.Fatalf("unexpected pacman counts: %+v", pacRes.Stats)
	}
	if !pacRes.Stats.HasDownloadBytes || pacRes.Stats.DownloadBytes != 12*1024*1024+512*1024 {
		t.Fatalf("unexpected pacman download bytes: %+v", pacRes.Stats)
	}
	if !pacRes.Stats.HasSizeDelta || pacRes.Stats.InstalledDeltaBytes >= 0 {
		t.Fatalf("expected negative net upgrade delta, got %+v", pacRes.Stats)
	}

	// APT output (freed space + E: error)
	aptRes := TxResult{
		Success:         false,
		ExitCode:        100,
		AppliedPackages: []string{"removing:nano"},
		Lines: []string{
			"Need to get 1,024 kB of archives.",
			"After this operation, 2,048 kB disk space will be freed.",
			"E: Unable to locate package missingpkg",
		},
	}
	FinalizeTxStats(&aptRes, []string{"remove:nano", "install:missingpkg"})
	if aptRes.Stats.RemovedCount != 1 || aptRes.Stats.FailedCount != 1 {
		t.Fatalf("unexpected apt counts: %+v", aptRes.Stats)
	}
	if !aptRes.Stats.HasDownloadBytes || !aptRes.Stats.HasSizeDelta || aptRes.Stats.InstalledDeltaBytes >= 0 {
		t.Fatalf("unexpected apt sizes: %+v", aptRes.Stats)
	}
	if len(aptRes.ErrorLines) == 0 || !strings.Contains(aptRes.ErrorLines[0], "E: Unable to locate") {
		t.Fatalf("expected APT E: diagnostic line captured, got %+v", aptRes.ErrorLines)
	}

	// DNF output
	dnfStats, _ := ParseTransactionStats([]string{
		"Total download size: 4 M",
		"Installed size: 16 M",
	})
	if !dnfStats.HasDownloadBytes || dnfStats.DownloadBytes != 4*1024*1024 || dnfStats.InstalledDeltaBytes != 16*1024*1024 {
		t.Fatalf("unexpected DNF stats: %+v", dnfStats)
	}

	// Cache cleanup prose lines must emit EventPhase, not fake package removals.
	for _, line := range []string{
		"removing all files from cache...",
		"removing unused sync repositories...",
		"removing uninstalled packages from cache...",
		"removing old packages from cache...",
		"removing AUR packages from cache...",
		"removing untracked AUR files from cache...",
	} {
		ev := ParsePacmanLine(line)
		if ev.Kind != EventPhase || ev.PkgName != "" {
			t.Fatalf("expected EventPhase without fake PkgName for %q, got %+v", line, ev)
		}
	}

	// Pacman download totals update EventDownload progress cleanly, while pre-commit
	// verification lines become EventPhase instead of fake hook counters.
	dlEv := ParsePacmanLine("Total ( 17/398)   3.2 GiB  11.9 MiB/s 02:47 [-----co] 61%")
	if dlEv.Kind != EventDownload || dlEv.Current != 17 || dlEv.Total != 398 {
		t.Fatalf("expected EventDownload 17/398, got %+v", dlEv)
	}
	chkEv := ParsePacmanLine("(398/398) checking available disk space   [----c] 99%")
	if chkEv.Kind != EventPhase || !strings.Contains(chkEv.Phase, "checking available disk space") {
		t.Fatalf("expected EventPhase for pre-commit check line, got %+v", chkEv)
	}
	if SuggestInteractiveRetry([]string{"This looks like a direct pacman system upgrade. Run omarchy update or sudo env OMARCHY_ALLOW_DIRECT_PACMAN=1 pacman -Syu"}) {
		t.Fatalf("expected SuggestInteractiveRetry false for Omarchy update guard block")
	}

	// Dotted package names must not be truncated before '.'.
	dotCases := []struct {
		line    string
		wantAct string
		wantPkg string
	}{
		{"(1/3) installing python-jaraco.context...", "installing", "python-jaraco.context"},
		{"(2/3) upgrading db5.3...", "upgrading", "db5.3"},
		{"(3/3) removing webkit2gtk-4.1...", "removing", "webkit2gtk-4.1"},
		{"installing pipes.sh...", "installing", "pipes.sh"},
		{"Setting up python3-zope.interface (6.0-1) ...", "installing", "python3-zope.interface"},
		{"Purging configuration files for linux-image-6.1.0-18-amd64 (6.1.76-1) ...", "removing", "linux-image-6.1.0-18-amd64"},
	}
	for _, tc := range dotCases {
		ev := ParsePacmanLine(tc.line)
		if ev.Kind != EventPkgProgress || ev.PkgAction != tc.wantAct || ev.PkgName != tc.wantPkg {
			t.Fatalf("dotted pkg %q: want %s:%s, got %+v", tc.line, tc.wantAct, tc.wantPkg, ev)
		}
	}

	// DNF headers / prose lines must emit EventPhase, not fake EventPkgProgress.
	for _, hdr := range []string{
		"Installing dependencies:",
		"Installing weak dependencies:",
		"Removing unused dependencies:",
		"Removing dependent packages:",
		"Upgrading:",
	} {
		ev := ParsePacmanLine(hdr)
		if ev.Kind == EventPkgProgress || ev.PkgName != "" {
			t.Fatalf("DNF header %q must not emit EventPkgProgress, got %+v", hdr, ev)
		}
	}

	// Multi-step remove + install transactions sum download & delta bytes cleanly.
	multiStats, _ := ParseTransactionStats([]string{
		"Total Removed Size:    50.00 MiB",
		"Total Download Size:   10.00 MiB",
		"Total Installed Size:  20.00 MiB",
		"Total Download Size:   5.00 MiB",
		"Total Installed Size:  4.00 MiB",
	})
	if !multiStats.HasDownloadBytes || multiStats.DownloadBytes != 15*1024*1024 {
		t.Fatalf("expected summed multi-step DownloadBytes 15 MiB, got %+v", multiStats)
	}
	if !multiStats.HasSizeDelta || multiStats.InstalledDeltaBytes != -26*1024*1024 {
		t.Fatalf("expected multi-step InstalledDeltaBytes -26 MiB, got %+v", multiStats)
	}

	// Single APT step with Need to get (cached prefix) + Fetched must not double DownloadBytes.
	aptNoDouble, _ := ParseTransactionStats([]string{
		"Need to get 500 kB/12.50 MiB of archives.",
		"Fetched 12.50 MiB in 1s (12.50 MiB/s)",
		"After this operation, 42.00 MiB of additional disk space will be used.",
	})
	if aptNoDouble.DownloadBytes != 12*1024*1024+512*1024 {
		t.Fatalf("expected non-doubled APT DownloadBytes 12.5 MiB, got %+v", aptNoDouble)
	}
}
