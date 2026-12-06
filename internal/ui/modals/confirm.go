// Package modals implements clean focused overlays for confirmation, execution
// progress, repository diff review, settings, cleanup, sudo prompt, and help.
package modals

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/backend/arch"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
)

// ConfirmState holds pre-flight summary data for the transaction confirmation dialog.
type ConfirmState struct {
	Actions        []backend.TxAction
	SysUpgrade     bool
	Commands       []backend.CommandSpec
	DryRun         backend.DryRunResult
	SizeEstimate   SizeEstimate
	DryRunLoading  bool
	Interactive    bool
	DryRunFlag     bool
	HasProtected   bool
	ProtectedInput textinput.Model
	ProtectedErr   string
}

// SizeEstimate summarizes package footprint changes from available metadata.
type SizeEstimate struct {
	InstallBytes    int64
	RemoveBytes     int64
	InstallComplete bool
	RemoveComplete  bool
	Available       bool
}

// RenderConfirm renders the transaction review dialog before execution.
func RenderConfirm(th theme.Theme, st ConfirmState, width, height int) string {
	maxW := min(max(48, width-6), 138)
	var b strings.Builder

	title := "Confirm Transaction"
	if st.DryRunFlag {
		title = "Confirm Transaction [DRY-RUN]"
	}
	b.WriteString(th.Title.Render(title) + "\n\n")

	if st.SysUpgrade {
		b.WriteString(th.BadgeUpdate.Render("  ~ Full System Update") + "\n")
	}

	for _, a := range st.Actions {
		switch a.Op {
		case backend.OpInstall:
			b.WriteString(th.BadgeInstall.Render("  + "+a.Pkg.Key.Target(true)) + " " + th.Muted.Render(a.Pkg.Version) + "\n")
		case backend.OpRemove:
			line := th.BadgeRemove.Render("  - "+a.Pkg.Key.Name) + " " + th.Muted.Render(a.Pkg.Version)
			if a.Pkg.Protected {
				line += " " + th.BadgeDanger.Render(th.Icons.Protected+" "+a.Pkg.ProtectReason)
			}
			b.WriteString(line + "\n")
		case backend.OpUpgrade:
			line := th.BadgeUpdate.Render("  ~ " + a.Pkg.Key.Target(true))
			if a.Pkg.InstalledVersion != "" && a.Pkg.Version != "" {
				line += " " + th.Muted.Render(a.Pkg.InstalledVersion+" -> "+a.Pkg.Version)
			}
			b.WriteString(line + "\n")
		}
	}

	b.WriteByte('\n')
	if st.DryRunLoading {
		b.WriteString(th.Muted.Render("Checking dependency resolution & sizes...") + "\n")
	} else {
		if len(st.DryRun.Items) > 0 {
			b.WriteString(th.Muted.Render(fmt.Sprintf("Resolved targets (%d):", len(st.DryRun.Items))) + "\n")
			limit := min(8, len(st.DryRun.Items))
			if st.SizeEstimate.Available {
				limit = min(5, len(st.DryRun.Items))
			}
			for i := 0; i < limit; i++ {
				it := st.DryRun.Items[i]
				label := it.Key.Name
				if it.Key.Repo != "" {
					label = it.Key.Repo + "/" + it.Key.Name
				}
				b.WriteString(fmt.Sprintf("  %s %-26s %s\n", th.Icons.Bullet, label, th.Muted.Render(it.Version)))
			}
			if len(st.DryRun.Items) > limit {
				b.WriteString(th.Muted.Render(fmt.Sprintf("  ... +%d more", len(st.DryRun.Items)-limit)) + "\n")
			}
		}
		if st.DryRun.NetDownloadBytes > 0 {
			b.WriteString(th.BadgeInfo.Render("Download size: ") + arch.FormatBytes(st.DryRun.NetDownloadBytes) + "\n")
		}
		if st.SizeEstimate.Available {
			b.WriteString(th.BadgeInfo.Render("Install size: ") + formatEstimatedSize(st.SizeEstimate.InstallBytes, st.SizeEstimate.InstallComplete) + "\n")
			b.WriteString(th.BadgeInfo.Render("Remove size:  ") + formatEstimatedSize(st.SizeEstimate.RemoveBytes, st.SizeEstimate.RemoveComplete) + "\n")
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
			b.WriteString(th.BadgeInfo.Render("Net disk space change: ") + final + "\n")
		}
		for _, w := range st.DryRun.Warnings {
			if w != "" {
				b.WriteString(th.BadgeWarn.Render("Warning: "+w) + "\n")
			}
		}
		for _, e := range st.DryRun.BlockingErrors {
			b.WriteString(th.BadgeDanger.Render("Blocker: "+e) + "\n")
		}
	}

	if len(st.Commands) > 0 {
		b.WriteString("\n" + th.Muted.Render("Commands:") + "\n")
		for _, c := range st.Commands {
			b.WriteString("  " + th.Muted.Render("$ "+c.CommandLine()) + "\n")
		}
	}

	if st.HasProtected {
		b.WriteString("\n" + th.BadgeDanger.Render("Protected package removal detected!") + "\n")
		b.WriteString("Type CONFIRM to unlock removal: " + st.ProtectedInput.View() + "\n")
		if st.ProtectedErr != "" {
			b.WriteString(th.BadgeDanger.Render(st.ProtectedErr) + "\n")
		}
	}

	modeLabel := "Non-Interactive (clean output)"
	if st.Interactive {
		modeLabel = "Interactive PTY (in-app terminal)"
	}
	b.WriteString("\n" + th.Muted.Render("Mode: ") + th.BadgeInfo.Render(modeLabel) + "\n\n")

	if len(st.DryRun.BlockingErrors) > 0 {
		b.WriteString(th.KeyName.Render("i") + th.Muted.Render(" toggle Interactive PTY   ") +
			th.KeyName.Render("Enter") + th.Muted.Render(" attempt anyway   ") +
			th.KeyName.Render("Esc") + th.Muted.Render(" cancel"))
	} else {
		b.WriteString(th.KeyName.Render("Enter") + th.Muted.Render(" execute   ") +
			th.KeyName.Render("i") + th.Muted.Render(" toggle PTY   ") +
			th.KeyName.Render("Esc") + th.Muted.Render(" back"))
	}

	content := b.String()
	lines := strings.Split(content, "\n")
	if maxLines := max(10, height-6); len(lines) > maxLines {
		lines = lines[:maxLines]
		content = strings.Join(lines, "\n")
	}
	return th.ModalBox.Width(maxW).Render(content)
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
