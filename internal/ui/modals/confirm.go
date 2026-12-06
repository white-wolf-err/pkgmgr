// Package modals implements clean focused overlays for confirmation, execution
// progress, repository diff review, settings, cleanup, sudo prompt, and help.
package modals

import (
	"fmt"

	"charm.land/bubbles/v2/textinput"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/backend/arch"
	"github.com/white-wolf-err/rig/internal/ui/theme"
)

// ConfirmState holds pre-flight summary data for the transaction confirmation dialog.
type ConfirmState struct {
	Actions            []backend.TxAction
	SysUpgrade         bool
	OmarchyGuard       bool
	BypassOmarchyGuard bool
	Commands           []backend.CommandSpec
	DryRun             backend.DryRunResult
	SizeEstimate       SizeEstimate
	DryRunLoading      bool
	Interactive        bool
	DryRunFlag         bool
	HasProtected       bool
	ProtectedInput     textinput.Model
	ProtectedErr       string
}

// SizeEstimate summarizes package footprint changes from available metadata.
type SizeEstimate struct {
	InstallBytes    int64
	RemoveBytes     int64
	InstallComplete bool
	RemoveComplete  bool
	Available       bool
}

// RenderConfirm renders the transaction review dialog before execution, bounded
// strictly within width x height while keeping protected input and action hints visible.
func RenderConfirm(th theme.Theme, st ConfirmState, width, height int) string {
	boxW, innerW, availH := modalBoxDims(width, height, 48, 138)

	title := "Confirm Transaction"
	if st.DryRunFlag {
		title = "Confirm Transaction [DRY-RUN]"
	}
	header := []string{ansi.Truncate(th.Title.Render(title), innerW, "…")}
	if availH >= 15 {
		header = append(header, "")
	}

	// Build pinned bottom lines (Protected CONFIRM input + optional mode + key hints)
	// so small viewports never chop off the unlock prompt or action footer.
	var pinned []string
	if st.HasProtected {
		if availH >= 13 {
			pinned = append(pinned, wrapModalLines([]string{th.BadgeDanger.Render("Protected package removal detected!")}, innerW)...)
		}
		promptPrefix := "Type CONFIRM to unlock removal: "
		if innerW < 48 {
			promptPrefix = "Type CONFIRM: "
		}
		pinned = append(pinned, ansi.Truncate(promptPrefix+st.ProtectedInput.View(), innerW, ""))
		if st.ProtectedErr != "" {
			pinned = append(pinned, wrapModalLines([]string{th.BadgeDanger.Render(st.ProtectedErr)}, innerW)...)
		}
	}

	if availH >= 14 {
		modeLabel := "Non-Interactive (clean output)"
		if st.Interactive {
			modeLabel = "Interactive PTY (in-app terminal)"
		}
		if len(pinned) > 0 || availH >= 16 {
			pinned = append(pinned, "")
		}
		pinned = append(pinned, ansi.Truncate(th.Muted.Render("Mode: ")+th.BadgeInfo.Render(modeLabel), innerW, "…"))
	}
	if availH >= 15 && len(pinned) > 0 {
		pinned = append(pinned, "")
	}

	var footerRaw string
	tabHint := ""
	if st.HasProtected {
		tabHint = "  " + th.KeyName.Render("Tab") + th.Muted.Render(" focus")
	}
	switch {
	case st.OmarchyGuard && !st.BypassOmarchyGuard:
		if innerW < 48 {
			footerRaw = th.KeyName.Render("b") + th.Muted.Render(" bypass ") +
				th.KeyName.Render("i") + th.Muted.Render(" PTY ") +
				th.KeyName.Render("Enter/Esc") + th.Muted.Render(" cancel")
		} else {
			footerRaw = th.KeyName.Render("b") + th.Muted.Render(" bypass Omarchy hook   ") +
				th.KeyName.Render("i") + th.Muted.Render(" toggle PTY   ") +
				th.KeyName.Render("Enter / Esc") + th.Muted.Render(" cancel (use omarchy update)") + tabHint
		}
	case st.OmarchyGuard && st.BypassOmarchyGuard:
		if innerW < 48 {
			footerRaw = th.KeyName.Render("b") + th.Muted.Render(" lock ") +
				th.KeyName.Render("i") + th.Muted.Render(" PTY ") +
				th.KeyName.Render("Enter") + th.Muted.Render(" run ") +
				th.KeyName.Render("Esc") + th.Muted.Render(" back")
		} else {
			footerRaw = th.KeyName.Render("b") + th.Muted.Render(" disable bypass   ") +
				th.KeyName.Render("i") + th.Muted.Render(" toggle PTY   ") +
				th.KeyName.Render("Enter") + th.Muted.Render(" execute (bypassing hook)   ") +
				th.KeyName.Render("Esc") + th.Muted.Render(" back") + tabHint
		}
	case len(st.DryRun.BlockingErrors) > 0:
		footerRaw = th.KeyName.Render("i") + th.Muted.Render(" toggle Interactive PTY   ") +
			th.KeyName.Render("Enter") + th.Muted.Render(" attempt anyway   ") +
			th.KeyName.Render("Esc") + th.Muted.Render(" cancel") + tabHint
	default:
		if innerW < 40 {
			footerRaw = th.KeyName.Render("Enter") + th.Muted.Render(" run ") +
				th.KeyName.Render("i") + th.Muted.Render(" PTY ") +
				th.KeyName.Render("Esc") + th.Muted.Render(" back")
		} else {
			footerRaw = th.KeyName.Render("Enter") + th.Muted.Render(" execute   ") +
				th.KeyName.Render("i") + th.Muted.Render(" toggle PTY   ") +
				th.KeyName.Render("Esc") + th.Muted.Render(" back") + tabHint
		}
	}
	pinned = append(pinned, wrapModalLines([]string{footerRaw}, innerW)...)

	// High-priority Omarchy guard block (always kept visible when active).
	var guard []string
	if st.OmarchyGuard {
		if availH < 14 {
			if st.BypassOmarchyGuard {
				guard = append(guard,
					ansi.Truncate(th.BadgeWarn.Render("! Omarchy Bypass Enabled"), innerW, "…"),
					ansi.Truncate(th.Muted.Render("Runs direct pacman/AUR upgrade"), innerW, "…"),
				)
			} else {
				guard = append(guard,
					ansi.Truncate(th.BadgeDanger.Render("! Omarchy Update Hook Active"), innerW, "…"),
					ansi.Truncate(th.RowNormal.Render("Run: ")+th.KeyName.Render("omarchy update")+th.Muted.Render(" ([b] bypass)"), innerW, "…"),
				)
			}
		} else if st.BypassOmarchyGuard {
			guard = wrapModalLines([]string{
				th.BadgeWarn.Render("  ! Omarchy Guard Bypass Enabled (OMARCHY_ALLOW_DIRECT_PACMAN=1)"),
				"  " + th.Muted.Render("Runs Arch/pacman upgrade directly; Omarchy migrations, plugins & mise will NOT run."),
			}, innerW)
		} else {
			guard = wrapModalLines([]string{
				th.BadgeDanger.Render("  ! Omarchy Update Hook Active (00-omarchy-update-guard.hook)"),
				"  " + th.Muted.Render("Direct pacman/yay -Syu upgrades abort during pre-transaction hooks on Omarchy."),
				"  " + th.RowNormal.Render("Run: ") + th.KeyName.Render("omarchy update") + th.Muted.Render(" (updates packages, keyrings, migrations, plugins & mise)"),
				"  " + th.Muted.Render("Default is safe stop. Press [b] to opt into bypassing the guard."),
			}, innerW)
		}
	}

	var middle []string
	if st.SysUpgrade {
		middle = append(middle, ansi.Truncate(th.BadgeUpdate.Render("  ~ Full System Update"), innerW, "…"))
	}
	for _, a := range st.Actions {
		switch a.Op {
		case backend.OpInstall:
			middle = append(middle, ansi.Truncate(th.BadgeInstall.Render("  + "+a.Pkg.Key.Target(true))+" "+th.Muted.Render(a.Pkg.Version), innerW, "…"))
		case backend.OpRemove:
			line := th.BadgeRemove.Render("  - "+a.Pkg.Key.Name) + " " + th.Muted.Render(a.Pkg.Version)
			if a.Pkg.Protected {
				line += " " + th.BadgeDanger.Render(th.Icons.Protected+" "+a.Pkg.ProtectReason)
			}
			middle = append(middle, ansi.Truncate(line, innerW, "…"))
		case backend.OpUpgrade:
			line := th.BadgeUpdate.Render("  ~ " + a.Pkg.Key.Target(true))
			if a.Pkg.InstalledVersion != "" && a.Pkg.Version != "" {
				line += " " + th.Muted.Render(a.Pkg.InstalledVersion+" -> "+a.Pkg.Version)
			}
			middle = append(middle, ansi.Truncate(line, innerW, "…"))
		}
	}

	if availH >= 15 {
		middle = append(middle, "")
	}
	if st.DryRunLoading {
		middle = append(middle, ansi.Truncate(th.Muted.Render("Checking dependency resolution & sizes..."), innerW, "…"))
	} else {
		if len(st.DryRun.Items) > 0 {
			middle = append(middle, ansi.Truncate(th.Muted.Render(fmt.Sprintf("Resolved targets (%d):", len(st.DryRun.Items))), innerW, "…"))
			limit := min(8, len(st.DryRun.Items))
			if st.SizeEstimate.Available || st.OmarchyGuard {
				limit = min(4, len(st.DryRun.Items))
			}
			for i := 0; i < limit; i++ {
				it := st.DryRun.Items[i]
				label := it.Key.Name
				if it.Key.Repo != "" {
					label = it.Key.Repo + "/" + it.Key.Name
				}
				middle = append(middle, ansi.Truncate(fmt.Sprintf("  %s %-26s %s", th.Icons.Bullet, label, th.Muted.Render(it.Version)), innerW, "…"))
			}
			if len(st.DryRun.Items) > limit {
				middle = append(middle, ansi.Truncate(th.Muted.Render(fmt.Sprintf("  ... +%d more", len(st.DryRun.Items)-limit)), innerW, "…"))
			}
		}
		if st.DryRun.NetDownloadBytes > 0 {
			middle = append(middle, ansi.Truncate(th.BadgeInfo.Render("Download size: ")+arch.FormatBytes(st.DryRun.NetDownloadBytes), innerW, "…"))
		}
		if st.SizeEstimate.Available {
			middle = append(middle, ansi.Truncate(th.BadgeInfo.Render("Install size: ")+formatEstimatedSize(st.SizeEstimate.InstallBytes, st.SizeEstimate.InstallComplete), innerW, "…"))
			middle = append(middle, ansi.Truncate(th.BadgeInfo.Render("Remove size:  ")+formatEstimatedSize(st.SizeEstimate.RemoveBytes, st.SizeEstimate.RemoveComplete), innerW, "…"))
			final := "incomplete estimate"
			if st.SizeEstimate.InstallComplete && st.SizeEstimate.RemoveComplete {
				delta := st.SizeEstimate.InstallBytes - st.SizeEstimate.RemoveBytes
				sign := "+"
				if delta < 0 {
					sign = "-"
					delta = -delta
				}
				final = "~" + sign + arch.FormatBytes(delta)
			}
			middle = append(middle, ansi.Truncate(th.BadgeInfo.Render("Net disk space change: ")+final, innerW, "…"))
		}
		for _, w := range st.DryRun.Warnings {
			if w != "" {
				middle = append(middle, wrapModalLines([]string{th.BadgeWarn.Render("Warning: " + w)}, innerW)...)
			}
		}
		for _, e := range st.DryRun.BlockingErrors {
			if e != "" {
				middle = append(middle, wrapModalLines([]string{th.BadgeDanger.Render("Blocker: " + e)}, innerW)...)
			}
		}
	}

	if len(st.Commands) > 0 {
		if availH >= 16 {
			middle = append(middle, "")
		}
		middle = append(middle, ansi.Truncate(th.Muted.Render("Commands:"), innerW, "…"))
		for _, c := range st.Commands {
			middle = append(middle, ansi.Truncate("  "+th.Muted.Render("$ "+c.CommandLine()), innerW, "…"))
		}
	}

	guardBudget := max(0, availH-len(header)-len(pinned))
	if len(guard) > guardBudget {
		guard = guard[:guardBudget]
	}
	midBudget := max(0, availH-len(header)-len(guard)-len(pinned))
	if len(middle) > midBudget {
		if midBudget >= 2 {
			hidden := len(middle) - (midBudget - 1)
			middle = append(middle[:midBudget-1], ansi.Truncate(th.Muted.Render(fmt.Sprintf("  ... +%d more detail line(s)", hidden)), innerW, "…"))
		} else {
			middle = middle[:midBudget]
		}
	}

	all := make([]string, 0, len(header)+len(guard)+len(middle)+len(pinned))
	all = append(all, header...)
	all = append(all, middle...)
	if len(guard) > 0 && len(middle) > 0 && len(all)+len(guard)+len(pinned)+1 <= availH {
		all = append(all, "")
	}
	all = append(all, guard...)
	all = append(all, pinned...)
	return renderModalLines(th, boxW, availH, all)
}

func formatEstimatedSize(size int64, complete bool) string {
	if !complete {
		if size > 0 {
			return "at least " + arch.FormatBytes(size)
		}
		return "unavailable"
	}
	return "~" + arch.FormatBytes(size)
}
