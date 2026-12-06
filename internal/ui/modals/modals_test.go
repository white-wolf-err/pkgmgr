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
