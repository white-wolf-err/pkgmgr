package modals

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/history"
	"github.com/white-wolf-err/rig/internal/runner"
	"github.com/white-wolf-err/rig/internal/ui/theme"
)

func TestRenderProgressCompletionSummaryAndRetryHint(t *testing.T) {
	th := theme.New(config.ThemeTerminal, config.IconUnicode, true)
	sp := spinner.New()

	// 1. Success summary with counts, size delta, applied packages, and exact elapsed.
	okRes := &runner.TxResult{
		Success:         true,
		ExitCode:        0,
		Elapsed:         2340 * time.Millisecond,
		AppliedPackages: []string{"installing:jq", "upgrading:firefox"},
		Lines: []string{
			"Total Download Size:    10.00 MiB",
			"Net Upgrade Size:        2.50 MiB",
			"(1/2) installing jq...",
			"(2/2) upgrading firefox...",
		},
	}
	runner.FinalizeTxStats(okRes, []string{"install:jq", "upgrade:firefox"})

	okOut := ansi.Strip(RenderProgress(th, ProgressState{
		Running:     false,
		Phase:       "upgrading firefox",
		RawLines:    okRes.Lines,
		Spinner:     sp,
		Result:      okRes,
		HistoryPath: "/tmp/tx.jsonl",
	}, 100, 34))

	for _, want := range []string{
		"Transaction Complete",
		"Success",
		"Exit: 0",
		"Elapsed: 2.34s",
		"+1 installed",
		"~1 upgraded",
		"-0 removed",
		"Download: 10.00 MiB",
		"Net Size: +2.50 MiB",
		"+jq",
		"~firefox",
	} {
		if !strings.Contains(okOut, want) {
			t.Fatalf("expected %q in RenderProgress success output:\n%s", want, okOut)
		}
	}

	// 2. Failure summary preserves hidden stderr diagnostics and displays [r] Retry interactively (Y/n prompts).
	failLines := []string{
		"error: unresolvable package conflicts detected",
		":: foo and bar are in conflict. Remove bar? [y/N]",
	}
	for i := 0; i < 16; i++ {
		failLines = append(failLines, "checking package integrity...")
	}
	failLines = append(failLines, "error: failed to prepare transaction (conflicting dependencies)")
	failRes := &runner.TxResult{
		Success:          false,
		RetryInteractive: true,
		ExitCode:         1,
		Elapsed:          840 * time.Millisecond,
		Lines:            failLines,
		ErrorSummary:     "error: failed to prepare transaction (conflicting dependencies)",
	}
	runner.FinalizeTxStats(failRes, []string{"install:foo"})

	failOut := ansi.Strip(RenderProgress(th, ProgressState{
		Running:             false,
		RawLines:            failLines,
		Spinner:             sp,
		Result:              failRes,
		DryRunDownloadBytes: 5 * 1024 * 1024,
		DryRunDeltaBytes:    -1024 * 1024,
	}, 100, 26))

	for _, want := range []string{
		"Transaction Failed",
		"Exit: 1",
		"Elapsed: 840ms",
		"!1 failed",
		"Diag:  error: unresolvable package conflicts detected",
		"Download: 5.00 MiB",
		"Net Size: -1.00 MiB",
		"[r] Retry interactively (Y/n prompts)",
	} {
		if !strings.Contains(failOut, want) {
			t.Fatalf("expected %q in RenderProgress failure output:\n%s", want, failOut)
		}
	}
}

func TestRenderConfirmShowsEstimatedTransactionSpace(t *testing.T) {
	th := theme.New(config.ThemeTerminal, config.IconUnicode, true)
	items := make([]backend.DryRunItem, 8)
	for i := range items {
		items[i] = backend.DryRunItem{
			Key:     backend.PkgKey{Name: "dependency"},
			Version: "1.0",
		}
	}

	out := ansi.Strip(RenderConfirm(th, ConfirmState{
		Actions: []backend.TxAction{{
			Op:  backend.OpInstall,
			Pkg: backend.Package{Key: backend.PkgKey{Name: "app"}, Version: "1.0"},
		}},
		Commands: []backend.CommandSpec{{Name: "apt-get", Args: []string{"install", "app"}}},
		DryRun:   backend.DryRunResult{Items: items, NetDownloadBytes: 12 * 1024 * 1024},
		SizeEstimate: SizeEstimate{
			InstallBytes:    500 * 1024 * 1024,
			RemoveBytes:     200 * 1024 * 1024,
			InstallComplete: true,
			RemoveComplete:  true,
			Available:       true,
		},
	}, 100, 34))

	for _, want := range []string{
		"Download size:",
		"Install size: ~500.00 MiB",
		"Remove size:  ~200.00 MiB",
		"Net disk space change: ~+300.00 MiB",
		"Enter execute",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in confirmation output:\n%s", want, out)
		}
	}
}

func TestTransactionModalsExpandOnWideTerminals(t *testing.T) {
	th := theme.New(config.ThemeTerminal, config.IconUnicode, true)
	progress := RenderProgress(th, ProgressState{
		Running: true,
		Phase:   "installing a package with a long name",
	}, 160, 34)
	progressLines := assertBoxLinesConsistent(t, "wide RenderProgress", progress, 160, 34, true)
	if got := ansi.StringWidth(progressLines[0]); got != 138 {
		t.Fatalf("wide progress modal width = %d, want 138", got)
	}

	confirm := RenderConfirm(th, ConfirmState{
		Actions: []backend.TxAction{{
			Op:  backend.OpInstall,
			Pkg: backend.Package{Key: backend.PkgKey{Name: "package-with-a-long-name"}, Version: "1.0"},
		}},
		Commands: []backend.CommandSpec{{Name: "dnf", Args: []string{"install", "package-with-a-long-name"}}},
	}, 160, 34)
	confirmLines := assertBoxLinesConsistent(t, "wide RenderConfirm", confirm, 160, 34, true)
	if got := ansi.StringWidth(confirmLines[0]); got != 138 {
		t.Fatalf("wide confirmation modal width = %d, want 138", got)
	}
}

func TestRenderInteractivePTYCompletionSummaryFitsBounds(t *testing.T) {
	th := theme.New(config.ThemeTerminal, config.IconUnicode, true)
	res := &runner.TxResult{
		Success:         true,
		ExitCode:        0,
		Elapsed:         1520 * time.Millisecond,
		AppliedPackages: []string{"installing:ripgrep"},
		Lines: []string{
			"Proceed with installation? [Y/n] Y",
			"(1/1) installing ripgrep...",
			"[Transaction complete — press Enter or Esc to return]",
		},
	}
	runner.FinalizeTxStats(res, []string{"install:ripgrep"})

	vpLines := make([]string, 26)
	vpLines[0] = "==> [1/1] sudo pacman -S --needed ripgrep"
	vpLines[1] = "Proceed with installation? [Y/n] Y"
	vpLines[2] = "(1/1) installing ripgrep..."
	vpLines[3] = "[Transaction complete — press Enter or Esc to return]"

	rendered := RenderInteractivePTY(th, InteractiveModalState{
		Viewport: runner.InteractiveViewport{
			Lines: vpLines,
		},
		Running:             false,
		Result:              res,
		StepSummary:         "install",
		DryRunDownloadBytes: 2 * 1024 * 1024,
		DryRunDeltaBytes:    6 * 1024 * 1024,
		DryRunItems: []backend.DryRunItem{
			{Key: backend.PkgKey{Name: "ripgrep"}, Action: "install"},
		},
	}, 110, 30)

	plain := ansi.Strip(rendered)
	for _, want := range []string{
		"Proceed with installation? [Y/n] Y",
		"Transaction Summary",
		"Success",
		"Exit: 0",
		"Elapsed: 1.52s",
		"+1 installed",
		"Download: 2.00 MiB",
		"Net Size: +6.00 MiB",
		"+ripgrep",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected %q in RenderInteractivePTY summary:\n%s", want, plain)
		}
	}

	_, boxH, _, _, _, _ := InteractiveModalDims(110, 30)
	lines := strings.Split(rendered, "\n")
	if len(lines) != boxH {
		t.Fatalf("expected RenderInteractivePTY height %d, got %d", boxH, len(lines))
	}
	for i, ln := range lines {
		if w := lipgloss.Width(ln); w > 110 {
			t.Fatalf("line %d exceeded width 110 (got %d): %q", i, w, ln)
		}
	}
}

func TestModalsWidthBorderAndHeightAcrossViewports(t *testing.T) {
	th := theme.New(config.ThemeTerminal, config.IconUnicode, true)
	sp := spinner.New()

	res := &runner.TxResult{
		Success:          false,
		RetryInteractive: true,
		ExitCode:         1,
		Elapsed:          1230 * time.Millisecond,
		AppliedPackages:  []string{"removing:legacy-jq", "installing:jq"},
		Lines: []string{
			":: Synchronizing package databases...",
			":: jq and legacy-jq are in conflict. Remove legacy-jq? [y/N]",
			"error: failed to prepare transaction (conflicting dependencies)",
		},
		ErrorSummary: "error: failed to prepare transaction (conflicting dependencies)",
	}
	runner.FinalizeTxStats(res, []string{"install:jq"})

	// Verify zero Processed: 0/N during download phase of full update (Updating: N · Downloaded: M/N instead).
	dlProg := RenderProgress(th, ProgressState{
		Running:       true,
		Operation:     "system_upgrade",
		Phase:         "Retrieving packages",
		TotalPackages: 398,
		Downloaded:    17,
		Processed:     0,
		Spinner:       sp,
	}, 100, 26)
	dlPlain := ansi.Strip(dlProg)
	if strings.Contains(dlPlain, "Processed: 0/398") || !strings.Contains(dlPlain, "Updating: 398 packages") || !strings.Contains(dlPlain, "Downloaded: 17/398") {
		t.Fatalf("expected Updating: 398 packages and Downloaded: 17/398 without Processed: 0/398:\n%s", dlPlain)
	}

	histEntries := []history.TxRecord{
		{RunID: "op-1", Event: "tx_done", Timestamp: time.Now(), Status: "success", Operation: "install", Mode: "non_interactive", Command: "sudo pacman -S jq", Packages: []string{"installing:jq"}, Success: true, DurationMs: 420},
		{RunID: "op-1", Event: "tx_start", Timestamp: time.Now(), Status: "started", Operation: "install", Mode: "non_interactive", Command: "sudo pacman -S jq", Targets: []string{"install:jq"}, Success: true},
		{RunID: "sess-1", Event: "session_start", Timestamp: time.Now(), Status: "started", Operation: "session", Mode: "non_interactive", Success: true},
	}
	if txFiltered := FilterHistoryEntries(histEntries, 1); len(txFiltered) != 1 || txFiltered[0].Event != "tx_done" {
		t.Fatalf("expected Transactions filter to exclude session & tx_start duplicates, got %+v", txFiltered)
	}

	for _, sz := range [][2]int{{120, 34}, {100, 26}, {80, 24}, {50, 22}, {40, 14}} {
		w, h := sz[0], sz[1]

		// 1a. Running ModalProgress (including aborting state with long [Ctrl-c] hint)
		progRun := RenderProgress(th, ProgressState{
			Running:       true,
			Aborting:      true,
			Phase:         "Interrupting transaction (SIGINT) — press Ctrl-C again to force-stop",
			TotalPackages: 3,
			Processed:     1,
			RawLines:      res.Lines,
			Spinner:       sp,
		}, w, h)
		assertBoxLinesConsistent(t, "ModalProgress(running)", progRun, w, h, true)

		// 1b. Finished ModalProgress with retry hint and history path
		progDone := RenderProgress(th, ProgressState{
			Running:             false,
			Phase:               "failed to prepare transaction",
			TotalPackages:       1,
			RawLines:            res.Lines,
			Spinner:             sp,
			Result:              res,
			HistoryPath:         "/home/user/.local/state/rig/operations.log",
			DryRunDownloadBytes: 1200 * 1024,
			DryRunDeltaBytes:    4096 * 1024,
		}, w, h)
		assertBoxLinesConsistent(t, "ModalProgress(done)", progDone, w, h, true)
		plainDone := ansi.Strip(progDone)
		if !strings.Contains(plainDone, "[r]") || !strings.Contains(plainDone, "done") {
			t.Fatalf("%dx%d ModalProgress(done) lost footer hints:\n%s", w, h, plainDone)
		}

		// 2. ModalInteractivePTY with long StepSummary and ScrollOffset
		boxW, boxH, _, _, _, _ := InteractiveModalDims(w, h)
		ptyOut := RenderInteractivePTY(th, InteractiveModalState{
			Viewport: runner.InteractiveViewport{
				Lines:     []string{"==> [1/1] sudo pacman -S extra/jq", "Proceed? [Y/n] Y", "(1/1) installing jq..."},
				MaxScroll: 42,
			},
			Running:             false,
			Result:              res,
			ScrollOffset:        5,
			StepSummary:         "very_long_operation_system_upgrade_and_reinstall_summary",
			DryRunDownloadBytes: 2 * 1024 * 1024,
			DryRunDeltaBytes:    5 * 1024 * 1024,
		}, w, h)
		ptyLines := assertBoxLinesConsistent(t, "ModalInteractivePTY", ptyOut, w, h, true)
		if len(ptyLines) != boxH {
			t.Fatalf("%dx%d ModalInteractivePTY: expected exact height %d, got %d", w, h, boxH, len(ptyLines))
		}
		if gotW := ansi.StringWidth(ptyLines[0]); gotW != boxW {
			t.Fatalf("%dx%d ModalInteractivePTY: expected exact width %d, got %d", w, h, boxW, gotW)
		}

		// 3. RenderCleanup & RenderHistory across terminal dimensions fit width/height cleanly.
		clnOut := RenderCleanup(th, CleanupState{
			Scope:       "all",
			OrphanCount: 4,
			NativeCount: 120,
			PrimaryID:   "pacman",
			HasAUR:      true,
			HasFlatpak:  true,
			HasSnap:     true,
			Cursor:      2,
		}, w, h)
		assertBoxLinesConsistent(t, "RenderCleanup", clnOut, w, h, true)

		histOut := RenderHistory(th, histEntries, 0, 0, "/state/history.log", "/state/operations.log", w, h)
		assertBoxLinesConsistent(t, "RenderHistory", histOut, w, h, true)
	}
}

func TestAllRemainingModalsAcrossFiveViewportsAndScrollSmoothness(t *testing.T) {
	th := theme.New(config.ThemeTerminal, config.IconUnicode, true)
	sp := spinner.New()
	protIn := textinput.New()
	protIn.Placeholder = "CONFIRM"
	protIn.SetWidth(14)
	protIn.SetValue("CON")
	sudoIn := textinput.New()
	sudoIn.Placeholder = "sudo password"
	sudoIn.EchoMode = textinput.EchoPassword
	sudoIn.SetWidth(26)

	var backups []backend.BackupEntry
	for i := 0; i < 15; i++ {
		backups = append(backups, backend.BackupEntry{
			ID:        fmt.Sprintf("bk-%02d", i),
			Timestamp: "2026-12-06 12:00:00",
			Summary:   "pacman.conf priority reorder snapshot with long description",
		})
	}
	diff := backend.RepoChangeDiff{
		TargetPath:  "/etc/pacman.conf",
		BackupDir:   "/home/user/.local/state/rig/backups/20261206-120000",
		Validated:   true,
		NewOrder:    []string{"omarchy", "core", "extra", "multilib"},
		UnifiedDiff: "--- a\n+++ b\n@@ -1,6 +1,6 @@\n-[core]\n+[omarchy]\n+Include = /etc/pacman.d/mirrorlist\n-[extra]\n+[core]\n+SigLevel = Required\n+[extra]\n",
	}

	for _, sz := range [][2]int{{40, 14}, {50, 22}, {80, 24}, {100, 26}, {120, 34}} {
		w, h := sz[0], sz[1]

		conf := RenderConfirm(th, ConfirmState{
			Actions: []backend.TxAction{
				{Op: backend.OpRemove, Pkg: backend.Package{Key: backend.PkgKey{Backend: "pacman", Name: "pacman"}, Version: "7.1", Protected: true, ProtectReason: "HoldPkg"}},
			},
			SysUpgrade:     true,
			OmarchyGuard:   true,
			Commands:       []backend.CommandSpec{{Name: "pacman", Args: []string{"-Rns", "pacman", "--noconfirm"}, NeedsRoot: true}},
			DryRun:         backend.DryRunResult{Items: []backend.DryRunItem{{Key: backend.PkgKey{Name: "pacman"}, Version: "7.1"}}, NetDownloadBytes: 5 * 1024 * 1024},
			SizeEstimate:   SizeEstimate{InstallBytes: 1024 * 1024, RemoveBytes: 2 * 1024 * 1024, InstallComplete: true, RemoveComplete: true, Available: true},
			HasProtected:   true,
			ProtectedInput: protIn,
			ProtectedErr:   "Type CONFIRM in uppercase to unlock protected package removal.",
		}, w, h)
		assertBoxLinesConsistent(t, "ModalConfirm(guard+prot)", conf, w, h, true)
		confPlain := ansi.Strip(conf)
		if !strings.Contains(confPlain, "CONFIRM") || !strings.Contains(confPlain, "omarchy update") {
			t.Fatalf("%dx%d ModalConfirm truncated CONFIRM prompt or omarchy guard:\n%s", w, h, confPlain)
		}

		assertBoxLinesConsistent(t, "ModalRepoDiff", RenderRepoDiff(th, diff, w, h), w, h, true)
		assertBoxLinesConsistent(t, "ModalBackups", RenderBackups(th, backups, 7, w, h), w, h, true)
		assertBoxLinesConsistent(t, "ModalSettings", RenderSettings(th, config.Default(), 6, w, h), w, h, true)
		assertBoxLinesConsistent(t, "ModalSudoPrompt", RenderSudoPrompt(th, sudoIn, "Sudo authentication failed — please re-enter password.", w, h), w, h, true)
		assertBoxLinesConsistent(t, "ModalHelp", RenderHelpView(th, HelpMaxScroll(w, h), w, h), w, h, true)
	}

	// Verify ModalProgress at 40x14 omits metaLines when availLines <= 10 instead of shadowing <= 12.
	prog40 := RenderProgress(th, ProgressState{
		Running:       false,
		Operation:     "system_upgrade",
		Phase:         "Retrieving packages",
		TotalPackages: 398,
		Downloaded:    17,
		Spinner:       sp,
		Result:        &runner.TxResult{Success: false, RetryInteractive: true, ExitCode: 1, ErrorSummary: "conflict"},
	}, 40, 14)
	assertBoxLinesConsistent(t, "ModalProgress(40x14)", prog40, 40, 14, true)
	prog40Plain := ansi.Strip(prog40)
	if strings.Contains(prog40Plain, "Phase:") || !strings.Contains(prog40Plain, "Transaction Summary") && !strings.Contains(prog40Plain, "Error: conflict") {
		t.Fatalf("expected 40x14 ModalProgress to drop Phase metaLine and keep error summary:\n%s", prog40Plain)
	}

	// Verify finished ModalInteractivePTY scrolls line-by-line without skipping rows when summary shrinks vtRows.
	vpLines := make([]string, 26)
	for i := range vpLines {
		vpLines[i] = fmt.Sprintf("line-%02d output text", i)
	}
	res := &runner.TxResult{Success: true, ExitCode: 0, Elapsed: time.Second, AppliedPackages: []string{"installing:jq"}}
	st0 := InteractiveModalState{
		Viewport: runner.InteractiveViewport{Lines: vpLines, MaxScroll: 5},
		Running:  false,
		Result:   res,
	}
	maxS := InteractiveModalMaxScroll(th, st0, 100, 30)
	if maxS <= 5 {
		t.Fatalf("expected InteractiveModalMaxScroll > 5 when summary hides top rows, got %d", maxS)
	}
	r0 := ansi.Strip(RenderInteractivePTY(th, st0, 100, 30))
	st1 := st0
	st1.ScrollOffset = 1
	st1.Viewport.Lines = append([]string{"scrollback-last"}, vpLines[:25]...)
	r1 := ansi.Strip(RenderInteractivePTY(th, st1, 100, 30))
	if !strings.Contains(r0, "line-25") || !strings.Contains(r1, "line-24") || strings.Contains(r1, "line-25") {
		t.Fatalf("expected smooth 1-line scrollback from line-25 to line-24:\nr0:\n%s\nr1:\n%s", r0, r1)
	}
}

func assertBoxLinesConsistent(t *testing.T, label, rendered string, maxW, maxH int, checkCorners bool) []string {
	t.Helper()
	lines := strings.Split(rendered, "\n")
	if len(lines) > maxH {
		t.Fatalf("%s (%dx%d): rendered %d lines exceeding height %d:\n%s", label, maxW, maxH, len(lines), maxH, ansi.Strip(rendered))
	}
	expectedW := ansi.StringWidth(lines[0])
	if expectedW > maxW || expectedW == 0 {
		t.Fatalf("%s (%dx%d): top line width %d out of bounds (max %d): %q", label, maxW, maxH, expectedW, maxW, ansi.Strip(lines[0]))
	}
	for i, ln := range lines {
		if got := ansi.StringWidth(ln); got != expectedW {
			t.Fatalf("%s (%dx%d): line %d width %d != top width %d: %q", label, maxW, maxH, i, got, expectedW, ansi.Strip(ln))
		}
	}
	if checkCorners {
		topPlain := ansi.Strip(lines[0])
		botPlain := ansi.Strip(lines[len(lines)-1])
		if !strings.HasPrefix(topPlain, "╭") || !strings.HasSuffix(topPlain, "╮") {
			t.Fatalf("%s (%dx%d): broken top border corners: %q", label, maxW, maxH, topPlain)
		}
		if !strings.HasPrefix(botPlain, "╰") || !strings.HasSuffix(botPlain, "╯") {
			t.Fatalf("%s (%dx%d): broken bottom border corners: %q", label, maxW, maxH, botPlain)
		}
	}
	return lines
}
