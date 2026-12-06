package modals

import (
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/config"
	"github.com/white-wolf-err/pkgmgr/internal/runner"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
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
			HistoryPath:         "/home/user/.local/state/pkgmgr/history.jsonl",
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
