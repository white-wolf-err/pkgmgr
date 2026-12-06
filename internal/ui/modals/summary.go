package modals

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/backend/arch"
	"github.com/white-wolf-err/pkgmgr/internal/runner"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// TxSummaryInput supplies transaction result and optional pre-flight DryRun metadata
// for rendering a unified completion summary across Progress and Interactive PTY modals.
type TxSummaryInput struct {
	Result              *runner.TxResult
	DryRunPreview       bool
	DryRunDownloadBytes int64
	DryRunDeltaBytes    int64
	DryRunItems         []backend.DryRunItem
	VisibleTail         []string
	MaxWidth            int
	Compact             bool
}

// BuildTxSummaryLines produces crisp, terminal-adaptive completion summary lines
// covering outcome badge, exit code, elapsed duration, package counts, net size deltas,
// applied package summary, and preserved diagnostics on failure.
func BuildTxSummaryLines(th theme.Theme, in TxSummaryInput) []string {
	if in.Result == nil {
		return nil
	}
	resCopy := *in.Result
	if resCopy.Stats.InstalledCount == 0 && resCopy.Stats.UpgradedCount == 0 && resCopy.Stats.RemovedCount == 0 &&
		!resCopy.Stats.HasDownloadBytes && !resCopy.Stats.HasSizeDelta &&
		(len(resCopy.AppliedPackages) > 0 || len(resCopy.Lines) > 0) {
		runner.FinalizeTxStats(&resCopy, nil)
	}
	res := &resCopy
	w := max(24, in.MaxWidth)

	var lines []string

	// 1. Outcome badge, exit code, and exact elapsed duration.
	var badge string
	switch {
	case res.Success && in.DryRunPreview:
		badge = th.BadgeInstall.Render(th.Icons.Check + " Dry-Run Complete")
	case res.Success:
		badge = th.BadgeInstall.Render(th.Icons.Check + " Success")
	case res.UserAborted:
		badge = th.BadgeWarn.Render("! Interrupted")
	default:
		badge = th.BadgeDanger.Render(th.Icons.Cross + " Failed")
	}
	exitBadge := th.Muted.Render(fmt.Sprintf("Exit: %d", res.ExitCode))
	durBadge := th.Subtitle.Render("Elapsed: " + runner.FormatDuration(res.Elapsed))
	lines = append(lines, ansi.Truncate(badge+"   "+exitBadge+"   "+durBadge, w, "…"))

	// 2. Package counts (installed / upgraded / removed / failed).
	stats := res.Stats
	if !res.Success && stats.FailedCount == 0 {
		stats.FailedCount = 1
	}
	var countParts []string
	countParts = append(countParts,
		th.BadgeInstall.Render(fmt.Sprintf("+%d installed", stats.InstalledCount)),
		th.BadgeUpdate.Render(fmt.Sprintf("~%d upgraded", stats.UpgradedCount)),
		th.BadgeRemove.Render(fmt.Sprintf("-%d removed", stats.RemovedCount)),
	)
	if stats.FailedCount > 0 {
		countParts = append(countParts, th.BadgeDanger.Render(fmt.Sprintf("!%d failed", stats.FailedCount)))
	}
	lines = append(lines, ansi.Truncate(th.Muted.Render("Packages: ")+strings.Join(countParts, th.Muted.Render(" · ")), w, "…"))

	// 3. Net download and installed/removed size delta (from live output or DryRun fallback).
	dlBytes := stats.DownloadBytes
	hasDL := stats.HasDownloadBytes
	if !hasDL && in.DryRunDownloadBytes > 0 {
		dlBytes = in.DryRunDownloadBytes
		hasDL = true
	}
	deltaBytes := stats.InstalledDeltaBytes
	hasDelta := stats.HasSizeDelta
	if !hasDelta && in.DryRunDeltaBytes != 0 {
		deltaBytes = in.DryRunDeltaBytes
		hasDelta = true
	}
	if hasDL || hasDelta {
		var szParts []string
		if hasDL {
			szParts = append(szParts, th.BadgeInfo.Render("Download: "+arch.FormatBytes(dlBytes)))
		}
		if hasDelta {
			deltaStr := arch.FormatBytes(deltaBytes)
			if deltaBytes > 0 {
				deltaStr = "+" + deltaStr
			}
			deltaStyle := th.Subtitle
			if deltaBytes < 0 {
				deltaStyle = th.BadgeInstall
			} else if deltaBytes > 0 {
				deltaStyle = th.BadgeInfo
			}
			szParts = append(szParts, deltaStyle.Render("Net Size: "+deltaStr))
		}
		lines = append(lines, ansi.Truncate(th.Muted.Render("Transfer: ")+strings.Join(szParts, th.Muted.Render(" · ")), w, "…"))
	}

	// 4. Applied package summary (or DryRun planned items if dry-run).
	if applied := formatAppliedPackagesSummary(th, res.AppliedPackages, in.DryRunItems, in.DryRunPreview); applied != "" {
		lines = append(lines, ansi.Truncate(applied, w, "…"))
	}

	// 5. Diagnostic error summary / hidden stderr error lines when not successful.
	if !res.Success {
		if res.ErrorSummary != "" {
			errMsg := res.ErrorSummary
			if strings.HasPrefix(strings.ToLower(errMsg), "error:") {
				errMsg = strings.TrimSpace(errMsg[len("error:"):])
			}
			lines = append(lines, ansi.Truncate(th.BadgeDanger.Render("Error: "+errMsg), w, "…"))
		}
		if !in.Compact {
			extra := missingDiagnostics(res.ErrorLines, in.VisibleTail, res.ErrorSummary)
			limit := min(2, len(extra))
			for i := 0; i < limit; i++ {
				lines = append(lines, ansi.Truncate(th.BadgeDanger.Render("Diag:  "+extra[i]), w, "…"))
			}
		}
	}

	return lines
}

func formatAppliedPackagesSummary(th theme.Theme, applied []string, dryItems []backend.DryRunItem, dryRun bool) string {
	var tokens []string
	if len(applied) > 0 {
		for _, entry := range applied {
			act, name, ok := strings.Cut(entry, ":")
			if !ok {
				tokens = append(tokens, th.RowNormal.Render(entry))
				continue
			}
			switch strings.ToLower(act) {
			case "installing":
				tokens = append(tokens, th.BadgeInstall.Render("+"+name))
			case "upgrading", "downgrading", "reinstalling":
				tokens = append(tokens, th.BadgeUpdate.Render("~"+name))
			case "removing", "purging", "deleting", "erasing":
				tokens = append(tokens, th.BadgeRemove.Render("-"+name))
			default:
				tokens = append(tokens, th.RowNormal.Render(name))
			}
		}
		return formatTokenPreview(th, "Applied: ", tokens, 6)
	}
	if dryRun && len(dryItems) > 0 {
		for _, it := range dryItems {
			prefix := "~"
			st := th.BadgeUpdate
			switch strings.ToLower(it.Action) {
			case "install":
				prefix = "+"
				st = th.BadgeInstall
			case "remove":
				prefix = "-"
				st = th.BadgeRemove
			}
			tokens = append(tokens, st.Render(prefix+it.Key.Name))
		}
		return formatTokenPreview(th, "Planned: ", tokens, 6)
	}
	return ""
}

func formatTokenPreview(th theme.Theme, label string, tokens []string, limit int) string {
	if len(tokens) == 0 {
		return ""
	}
	shown := tokens
	extra := 0
	if len(tokens) > limit {
		shown = tokens[:limit]
		extra = len(tokens) - limit
	}
	out := th.Muted.Render(label) + strings.Join(shown, th.Muted.Render(", "))
	if extra > 0 {
		out += th.Muted.Render(fmt.Sprintf(" (+%d more)", extra))
	}
	return out
}

func missingDiagnostics(errLines, visibleTail []string, errSummary string) []string {
	if len(errLines) == 0 {
		return nil
	}
	visible := make(map[string]struct{}, len(visibleTail)+1)
	for _, l := range visibleTail {
		visible[strings.TrimSpace(ansi.Strip(l))] = struct{}{}
	}
	if errSummary != "" {
		visible[strings.TrimSpace(ansi.Strip(errSummary))] = struct{}{}
	}
	var out []string
	for _, e := range errLines {
		clean := strings.TrimSpace(ansi.Strip(e))
		if clean == "" {
			continue
		}
		if _, seen := visible[clean]; !seen {
			out = append(out, clean)
		}
	}
	return out
}
