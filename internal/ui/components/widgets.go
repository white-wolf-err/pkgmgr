// Package components implements reusable Bubble Tea rendering primitives.
package components

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/rig/internal/appmeta"
	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/backend/arch"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/netstatus"
	"github.com/white-wolf-err/rig/internal/ui/theme"
)

// TabID identifies one of the 4 primary screens.
type TabID int

const (
	TabInstall TabID = iota
	TabRemove
	TabUpdates
	TabRepos
)

// HeaderState holds summary values rendered in the top navigation bar.
type HeaderState struct {
	DistroLabel string
	Variant     config.UIVariant
	ActiveTab   TabID
	UpdateCount int
	Network     netstatus.Snapshot
	TermColors  HeaderTerminalColors
	Interactive bool
	DryRun      bool
	Syncing     bool
	SyncSpinner string
	StatusNote  string
	TotalShown  int
}

// RenderHeader renders the top navigation bar adapted to the active UIVariant.
func RenderHeader(th theme.Theme, width int, st HeaderState) string {
	leftBrand := th.Title.Render(appmeta.Name)
	if st.DistroLabel != "" {
		leftBrand += th.Muted.Render(" · ") + th.Subtitle.Render(st.DistroLabel)
	}

	updatesTitle := "3 Updates"
	if st.UpdateCount > 0 {
		updatesTitle = fmt.Sprintf("3 Updates (%d)", st.UpdateCount)
	}
	tabs := []struct {
		id    TabID
		label string
	}{
		{TabInstall, "1 Install"},
		{TabRemove, "2 Remove"},
		{TabUpdates, updatesTitle},
		{TabRepos, "4 Repos"},
	}

	var rightBadges []string
	if width >= 72 {
		if st.DryRun {
			rightBadges = append(rightBadges, th.BadgeWarn.Render("[DRY-RUN]"))
		}
		if st.Variant != "" {
			rightBadges = append(rightBadges, th.BadgeInfo.Render("["+string(st.Variant)+"]"))
		}
		if st.Interactive {
			rightBadges = append(rightBadges, th.BadgeWarn.Render("[PTY]"))
		} else if width < 92 || (st.Variant == config.VariantCompact && width < 132) {
			rightBadges = append(rightBadges, th.Muted.Render("[Auto]"))
		} else {
			rightBadges = append(rightBadges, th.Muted.Render("[Non-Interactive]"))
		}
	} else {
		if st.DryRun {
			rightBadges = append(rightBadges, th.BadgeWarn.Render("[DRY]"))
		}
		if st.Interactive {
			rightBadges = append(rightBadges, th.BadgeWarn.Render("[PTY]"))
		}
	}
	if st.Syncing {
		rightBadges = append(rightBadges, th.BadgeInfo.Render(st.SyncSpinner+" Syncing"))
	} else if st.StatusNote != "" {
		rightBadges = append(rightBadges, th.BadgeInfo.Render(st.StatusNote))
	} else if st.TotalShown > 0 {
		unit := "pkgs"
		if st.TotalShown == 1 {
			unit = "pkg"
		}
		rightBadges = append(rightBadges, th.Subtitle.Render(fmt.Sprintf("%d %s", st.TotalShown, unit)))
	}
	rightStr := strings.Join(rightBadges, "  ")
	if width < 72 {
		rightStr = strings.Join(rightBadges, " ")
	}

	var tabParts []string
	for _, tab := range tabs {
		lbl := tab.label
		if width < 58 {
			switch tab.id {
			case TabInstall:
				lbl = "1 Inst"
			case TabRemove:
				lbl = "2 Rem"
			case TabUpdates:
				if st.UpdateCount > 0 {
					lbl = fmt.Sprintf("3 Upd(%d)", st.UpdateCount)
				} else {
					lbl = "3 Upd"
				}
			case TabRepos:
				lbl = "4 Repo"
			}
		}
		switch st.Variant {
		case config.VariantMinimal:
			if tab.id == st.ActiveTab {
				tabParts = append(tabParts, th.TabActive.Render(lbl))
			} else {
				tabParts = append(tabParts, th.TabInactive.Render(lbl))
			}
		case config.VariantCompact:
			if tab.id == st.ActiveTab {
				tabParts = append(tabParts, th.TabPillActive.Render(lbl))
			} else {
				tabParts = append(tabParts, th.TabInactive.Render(lbl))
			}
		default: // modern & workbench
			if tab.id == st.ActiveTab {
				tabParts = append(tabParts, th.TabPillActive.Render(lbl))
			} else {
				tabParts = append(tabParts, th.TabPillInactive.Render(lbl))
			}
		}
	}

	if st.Variant == config.VariantCompact && width >= 100 {
		tabRow := strings.Join(tabParts, "  ")
		compact := leftBrand + "  " + th.Rule.Render("│") + "  " + tabRow
		if lipgloss.Width(compact)+lipgloss.Width(rightStr)+2 <= width {
			return composeHeaderWithNetwork(th, width, compact, rightStr, "", false, st.Network, st.TermColors)
		}
	}

	tabSep := "  "
	if width < 64 {
		tabSep = " "
	}
	if st.Variant == config.VariantMinimal {
		tabSep = " " + th.Muted.Render("·") + " "
	}
	tabRow := strings.Join(tabParts, tabSep)
	return composeHeaderWithNetwork(th, width, leftBrand, rightStr, tabRow, true, st.Network, st.TermColors)
}

// SearchFilterBarOpts configures the TUI-native Search + Filter bar.
type SearchFilterBarOpts struct {
	InputView       string
	Query           string
	SearchFocused   bool
	Chips           []string
	ActiveChip      int
	FilterTitle     string
	FilterRightMeta string
	Width           int
	Height          int
	ShowChips       bool
	CompactChrome   bool
}

// RenderSearchAndFilterBar renders a TUI-native bordered Search bar and windowed
// Filter bar, returning the rendered block and exact beam cursor offsets (X, Y)
// relative to the top-left of the returned block.
func RenderSearchAndFilterBar(th theme.Theme, opts SearchFilterBarOpts) (string, int, int) {
	w := max(24, opts.Width)
	promptGlyph := th.Icons.Prompt + " "
	promptStyled := th.Muted.Render(promptGlyph)
	searchTitle := "Search [/]"
	searchMeta := ""
	if opts.SearchFocused {
		promptStyled = th.Keycap.Render(promptGlyph)
		searchTitle = "Search [INSERT]"
		searchMeta = "Esc/Enter lock"
	} else if opts.Query != "" {
		promptStyled = th.BadgeInfo.Render(promptGlyph)
		searchTitle = "Search [FILTERED]"
		searchMeta = "Esc clear"
	}

	// Very short terminals or minimal/compact variants can collapse to a sleek 1-line TUI bar.
	if opts.CompactChrome || opts.Height < 22 {
		tag := th.Muted.Render("[/]")
		if opts.SearchFocused {
			tag = th.Keycap.Render("[INSERT]")
		} else if opts.Query != "" {
			tag = th.BadgeInfo.Render("[FILTERED]")
		}
		prefix := tag + " " + promptStyled
		cursorX := lipgloss.Width(prefix)
		searchLine := prefix + opts.InputView
		if !opts.SearchFocused && opts.Query != "" {
			searchLine += " " + th.Muted.Render("(Esc clear)")
		}
		if !opts.ShowChips || len(opts.Chips) == 0 {
			if opts.FilterRightMeta != "" {
				return joinSpaceBetween(searchLine, opts.FilterRightMeta, w), cursorX, 0
			}
			return ansi.Truncate(searchLine, w, "…"), cursorX, 0
		}
		chipsMax := max(10, w-lipgloss.Width(searchLine)-3)
		if w >= 100 && chipsMax >= 24 {
			chipsLine := renderWindowedChips(th, opts.Chips, opts.ActiveChip, chipsMax)
			return joinSpaceBetween(searchLine, chipsLine, w), cursorX, 0
		}
		chipsLine := renderWindowedChips(th, opts.Chips, opts.ActiveChip, w)
		return ansi.Truncate(searchLine, w, "…") + "\n" + ansi.Truncate(chipsLine, w, "…"), cursorX, 0
	}

	// Wide Modern / Workbench layout: side-by-side Search box + Filter box (3 lines tall).
	if opts.ShowChips && len(opts.Chips) > 0 && w >= 112 {
		searchW := min(48, max(34, (w*36)/100))
		filterW := max(24, w-searchW-1)
		searchBody := promptStyled + opts.InputView
		searchBox := RenderTitledPanel(th, searchTitle, searchMeta, searchBody, searchW, 3, opts.SearchFocused)

		filterTitle := opts.FilterTitle
		if filterTitle == "" {
			filterTitle = "Filter [h/l]"
		}
		chipsStr := renderWindowedChips(th, opts.Chips, opts.ActiveChip, max(12, filterW-4))
		filterBox := RenderTitledPanel(th, filterTitle, opts.FilterRightMeta, chipsStr, filterW, 3, false)

		cursorX := 2 + lipgloss.Width(promptGlyph)
		return searchBoxJoin(searchBox, filterBox), cursorX, 1
	}

	// Stacked TUI layout for narrow/tiled windows: full-width 3-line Search box + 1-line Filter strip.
	searchBox := RenderTitledPanel(th, searchTitle, searchMeta, promptStyled+opts.InputView, w, 3, opts.SearchFocused)
	cursorX := 2 + lipgloss.Width(promptGlyph)
	if !opts.ShowChips || len(opts.Chips) == 0 {
		if opts.FilterRightMeta != "" {
			metaLine := " " + opts.FilterRightMeta
			return searchBox + "\n" + ansi.Truncate(metaLine, w, "…"), cursorX, 1
		}
		return searchBox, cursorX, 1
	}

	lbl := th.Muted.Render("Filter: ")
	metaStr := ""
	metaW := 0
	if opts.FilterRightMeta != "" {
		metaStr = "  " + opts.FilterRightMeta
		metaW = lipgloss.Width(metaStr)
	}
	chipsMax := max(12, w-1-lipgloss.Width(lbl)-metaW)
	chipsStr := renderWindowedChips(th, opts.Chips, opts.ActiveChip, chipsMax)
	filterLine := " " + lbl + chipsStr
	if metaStr != "" && lipgloss.Width(filterLine)+metaW <= w {
		filterLine = joinSpaceBetween(filterLine, opts.FilterRightMeta, w)
	}
	return searchBox + "\n" + ansi.Truncate(filterLine, w, "…"), cursorX, 1
}

func searchBoxJoin(left, right string) string {
	return lipgloss.JoinHorizontal(lipgloss.Top, left, " ", right)
}

func renderWindowedChips(th theme.Theme, labels []string, active int, maxW int) string {
	if len(labels) == 0 || maxW <= 0 {
		return ""
	}
	if active < 0 || active >= len(labels) {
		active = 0
	}
	rendered := make([]string, len(labels))
	widths := make([]int, len(labels))
	total := 0
	for i, lbl := range labels {
		if i == active {
			rendered[i] = th.FilterActive.Render(lbl)
		} else {
			rendered[i] = th.FilterInactive.Render(lbl)
		}
		widths[i] = lipgloss.Width(rendered[i])
		total += widths[i]
		if i > 0 {
			total++
		}
	}
	if total <= maxW {
		return strings.Join(rendered, " ")
	}

	// Sliding window centered on active chip so chips never cut mid-word.
	lo, hi := active, active
	used := widths[active]
	for {
		expanded := false
		if lo > 0 {
			need := widths[lo-1] + 1
			leftCue := 0
			if lo-1 > 0 {
				leftCue = 2
			}
			rightCue := 0
			if hi < len(labels)-1 {
				rightCue = 2
			}
			if used+need+leftCue+rightCue <= maxW {
				lo--
				used += need
				expanded = true
			}
		}
		if hi+1 < len(labels) {
			need := widths[hi+1] + 1
			leftCue := 0
			if lo > 0 {
				leftCue = 2
			}
			rightCue := 0
			if hi+1 < len(labels)-1 {
				rightCue = 2
			}
			if used+need+leftCue+rightCue <= maxW {
				hi++
				used += need
				expanded = true
			}
		}
		if !expanded {
			break
		}
	}

	var out []string
	if lo > 0 {
		out = append(out, th.Muted.Render("‹"))
	}
	for i := lo; i <= hi; i++ {
		out = append(out, rendered[i])
	}
	if hi < len(labels)-1 {
		out = append(out, th.Muted.Render("›"))
	}
	return ansi.Truncate(strings.Join(out, " "), maxW, "…")
}

// RenderTitledPanel draws a rounded box with title and right-side counter embedded
// directly into the top border line (Lazygit / Btop style).
func RenderTitledPanel(th theme.Theme, title, rightMeta, body string, width, height int, active bool) string {
	w := max(12, width)
	h := max(3, height)
	innerW := max(1, w-4)
	innerH := max(1, h-2)

	borderStyle := th.Muted
	titleStyle := th.Subtitle
	if active {
		borderStyle = th.Title
		titleStyle = th.Title
	}

	innerTopW := max(0, w-2)
	minRightPad := 0
	rightTag := ""
	if rightMeta != "" && innerTopW >= 10 {
		maxMetaPlain := max(1, innerTopW/2-3)
		metaPlain := ansi.Truncate(rightMeta, maxMetaPlain, "…")
		rightTag = " " + th.Muted.Render(metaPlain) + " "
		minRightPad = 1
	}

	leftTitle := ""
	if title != "" && innerTopW >= 6 {
		minDash := 1 + minRightPad // leftDash(1) + optional rightDash(1)
		maxTitlePlain := innerTopW - lipgloss.Width(rightTag) - minDash - 2
		if maxTitlePlain >= 1 {
			titlePlain := ansi.Truncate(title, maxTitlePlain, "…")
			leftTitle = " " + titleStyle.Render(titlePlain) + " "
		}
	}

	usedW := lipgloss.Width(leftTitle) + lipgloss.Width(rightTag)
	dashCount := max(0, innerTopW-usedW)
	leftDash := 0
	if dashCount >= 1 {
		leftDash = 1
	}
	rightDash := 0
	if rightTag != "" && dashCount-leftDash >= 1 {
		rightDash = 1
	}
	midDash := max(0, dashCount-leftDash-rightDash)

	var topFill strings.Builder
	topFill.WriteString(borderStyle.Render("╭" + strings.Repeat("─", leftDash)))
	topFill.WriteString(leftTitle)
	topFill.WriteString(borderStyle.Render(strings.Repeat("─", midDash)))
	topFill.WriteString(rightTag)
	topFill.WriteString(borderStyle.Render(strings.Repeat("─", rightDash) + "╮"))

	bodyLines := strings.Split(body, "\n")
	if len(bodyLines) > innerH {
		bodyLines = bodyLines[:innerH]
	}
	for len(bodyLines) < innerH {
		bodyLines = append(bodyLines, "")
	}

	vBar := borderStyle.Render("│")
	var out []string
	out = append(out, topFill.String())
	for _, line := range bodyLines {
		padded := PadRight(line, innerW)
		out = append(out, vBar+" "+padded+" "+vBar)
	}
	out = append(out, borderStyle.Render("╰"+strings.Repeat("─", max(0, w-2))+"╯"))
	return strings.Join(out, "\n")
}

// RenderHairlinePanel draws a borderless editorial panel with a clean title rule.
func RenderHairlinePanel(th theme.Theme, title, rightMeta, body string, width, height int, active bool) string {
	w := max(12, width)
	h := max(4, height)
	innerH := max(1, h-2)

	tStyle := th.Subtitle
	if active {
		tStyle = th.Title
	}
	head := joinSpaceBetween(tStyle.Render(title), th.Muted.Render(rightMeta), w)
	rule := th.Rule.Render(strings.Repeat("─", w))

	bodyLines := strings.Split(body, "\n")
	if len(bodyLines) > innerH {
		bodyLines = bodyLines[:innerH]
	}
	for len(bodyLines) < innerH {
		bodyLines = append(bodyLines, "")
	}
	for i := range bodyLines {
		bodyLines[i] = PadRight(bodyLines[i], w)
	}

	out := make([]string, 0, h)
	out = append(out, head, rule)
	out = append(out, bodyLines...)
	return strings.Join(out, "\n")
}

// AttachScrollbar appends a proportional vertical scrollbar column to list lines.
func AttachScrollbar(th theme.Theme, content string, total, offset, height, width int) string {
	lines := strings.Split(content, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}

	contentW := max(4, width-2)
	if total <= height || height <= 0 {
		for i := range lines {
			lines[i] = PadRight(lines[i], width)
		}
		return strings.Join(lines, "\n")
	}

	thumbSize := max(1, (height*height)/total)
	if thumbSize > height {
		thumbSize = height
	}
	maxOff := max(1, total-height)
	thumbStart := (offset * (height - thumbSize)) / maxOff
	thumbEnd := thumbStart + thumbSize

	for i := 0; i < height; i++ {
		bar := th.ScrollTrack.Render(th.Icons.ScrollBack)
		if i >= thumbStart && i < thumbEnd {
			bar = th.ScrollThumb.Render(th.Icons.ScrollBar)
		}
		lines[i] = PadRight(lines[i], contentW) + " " + bar
	}
	return strings.Join(lines, "\n")
}

// DetailCardOpts controls queued badge, scrolling, and density on the Package Info card.
type DetailCardOpts struct {
	Loading      bool
	Width        int
	Height       int
	Compact      bool
	ScrollOffset int
	QueuedOp     backend.TxOp
	IsQueued     bool
}

// RenderDetailCard renders structured metadata for a selected package with default options.
func RenderDetailCard(th theme.Theme, pkg *backend.Package, loading bool, width, height int, compact bool) string {
	body, _ := RenderDetailCardView(th, pkg, DetailCardOpts{
		Loading: loading,
		Width:   width,
		Height:  height,
		Compact: compact,
	})
	return body
}

// RenderDetailCardView renders structured metadata for a selected package and returns
// the rendered content plus the maximum scroll offset.
func RenderDetailCardView(th theme.Theme, pkg *backend.Package, opts DetailCardOpts) (string, int) {
	if pkg == nil {
		return th.Muted.Render("Select a package to inspect details."), 0
	}

	const labelColW = 14
	innerW := max(26, opts.Width)
	valW := max(12, innerW-labelColW)
	indentPad := strings.Repeat(" ", labelColW)

	var lines []string

	title := pkg.Key.Name
	if pkg.Key.Repo != "" {
		title = fmt.Sprintf("%s/%s", pkg.Key.Repo, pkg.Key.Name)
	}
	header := th.Title.Render(title)
	if pkg.Key.Backend == "aur" || pkg.Key.Repo == "aur" {
		header += "  " + th.BadgeInfo.Render("[AUR]")
	}
	if opts.IsQueued {
		switch opts.QueuedOp {
		case backend.OpInstall:
			header += "  " + th.BadgeInstall.Render("[+ Queued]")
		case backend.OpRemove:
			header += "  " + th.BadgeRemove.Render("[- Queued]")
		case backend.OpUpgrade:
			header += "  " + th.BadgeUpdate.Render("["+th.Icons.Update+" Queued]")
		}
	}
	if pkg.Installed {
		header += "  " + th.BadgeInstall.Render("["+th.Icons.Installed+" Installed]")
	}
	if pkg.Upgradable {
		header += "  " + th.BadgeUpdate.Render("["+th.Icons.Update+" Update]")
	}
	if pkg.Orphan {
		header += "  " + th.BadgeWarn.Render("["+th.Icons.Orphan+" Orphan]")
	}
	if pkg.Protected {
		header += "  " + th.BadgeDanger.Render("["+th.Icons.Protected+" Protected]")
	}
	if pkg.OutOfDate != "" {
		header += "  " + th.BadgeWarn.Render("[Out-of-date]")
	}
	lines = append(lines, header)

	if !opts.Compact {
		lines = append(lines, th.Rule.Render(strings.Repeat("─", min(innerW, 56))))
	}

	writeKV := func(label, val string) {
		if val == "" {
			return
		}
		wrapped := lipgloss.NewStyle().Width(valW).Render(val)
		parts := strings.Split(wrapped, "\n")
		lbl := th.Muted.Render(fmt.Sprintf("%-13s", label+":")) + " "
		lines = append(lines, lbl+parts[0])
		for _, cont := range parts[1:] {
			lines = append(lines, indentPad+cont)
		}
	}

	if pkg.Description != "" {
		writeKV("Description", th.RowNormal.Render(pkg.Description))
	}

	verStr := pkg.Version
	if verStr == "" && pkg.InstalledVersion != "" {
		verStr = pkg.InstalledVersion
	}
	if pkg.Upgradable && pkg.InstalledVersion != "" && pkg.Version != "" {
		writeKV("Version", th.BadgeUpdate.Render(pkg.InstalledVersion+" -> "+pkg.Version))
	} else {
		writeKV("Version", th.RowNormal.Render(verStr))
	}

	if pkg.Installed {
		instVer := pkg.InstalledVersion
		if instVer == "" {
			instVer = pkg.Version
		}
		instStr := th.BadgeInstall.Render(th.Icons.Installed + " Installed (" + instVer + ")")
		if pkg.Reason != backend.ReasonUnknown {
			instStr += " " + th.Subtitle.Render("["+pkg.Reason.String()+"]")
		}
		if pkg.Foreign {
			instStr += " " + th.BadgeWarn.Render("[foreign/AUR]")
		}
		writeKV("Status", instStr)
	} else {
		writeKV("Status", th.RowNormal.Render("Not installed"))
	}

	if opts.IsQueued {
		switch opts.QueuedOp {
		case backend.OpInstall:
			writeKV("Action", th.BadgeInstall.Render("+ Queued for installation"))
		case backend.OpRemove:
			writeKV("Action", th.BadgeRemove.Render("- Queued for removal"))
		case backend.OpUpgrade:
			writeKV("Action", th.BadgeUpdate.Render(th.Icons.Update+" Queued for upgrade"))
		}
	}
	if pkg.Orphan {
		writeKV("Orphan", th.BadgeWarn.Render("Unused dependency (safe orphan candidate)"))
	}
	if pkg.ProtectReason != "" {
		writeKV("Protection", th.BadgeDanger.Render(pkg.ProtectReason))
	}
	if pkg.Key.Repo != "" && pkg.Architecture != "" {
		writeKV("Repo / Arch", th.BadgeRepo.Render(pkg.Key.Repo)+" "+th.Muted.Render("·")+" "+th.RowNormal.Render(pkg.Architecture))
	} else if pkg.Key.Repo != "" {
		writeKV("Repository", th.BadgeRepo.Render(pkg.Key.Repo))
	} else if pkg.Architecture != "" {
		writeKV("Arch", th.RowNormal.Render(pkg.Architecture))
	}
	if len(pkg.AlsoInRepos) > 0 {
		writeKV("Also In", th.Subtitle.Render(strings.Join(pkg.AlsoInRepos, ", ")))
	}

	if pkg.DownloadSize > 0 && pkg.InstalledSize > 0 {
		writeKV("Size", th.RowNormal.Render("DL "+arch.FormatBytes(pkg.DownloadSize))+"  "+th.Muted.Render("·")+"  "+th.RowNormal.Render("Inst "+arch.FormatBytes(pkg.InstalledSize)))
	} else if pkg.DownloadSize > 0 {
		writeKV("Download", th.RowNormal.Render(arch.FormatBytes(pkg.DownloadSize)))
	} else if pkg.InstalledSize > 0 {
		writeKV("Installed Sz", th.RowNormal.Render(arch.FormatBytes(pkg.InstalledSize)))
	}

	if len(pkg.Groups) > 0 {
		writeKV("Groups", th.BadgeInfo.Render(strings.Join(pkg.Groups, ", ")))
	}
	if len(pkg.Licenses) > 0 {
		writeKV("License", th.RowNormal.Render(strings.Join(pkg.Licenses, ", ")))
	}
	if pkg.URL != "" {
		writeKV("URL", th.BadgeInfo.Render(pkg.URL))
	}
	if pkg.AURURL != "" {
		writeKV("AUR URL", th.BadgeInfo.Render(pkg.AURURL))
	}
	if pkg.PackageBase != "" && pkg.PackageBase != pkg.Key.Name {
		writeKV("Pkg Base", th.Subtitle.Render(pkg.PackageBase))
	}
	if pkg.Key.Backend == "aur" || pkg.Key.Repo == "aur" {
		if pkg.Maintainer != "" {
			writeKV("Maintainer", th.Subtitle.Render(pkg.Maintainer))
		} else if pkg.DetailLoaded {
			writeKV("Maintainer", th.BadgeWarn.Render("Orphan (unmaintained)"))
		}
		if pkg.Votes > 0 || pkg.Popularity > 0 {
			writeKV("Votes / Pop", th.RowNormal.Render(fmt.Sprintf("%d votes · %.2f popularity", pkg.Votes, pkg.Popularity)))
		}
		if pkg.OutOfDate != "" {
			writeKV("Out of Date", th.BadgeWarn.Render("Flagged out-of-date ("+pkg.OutOfDate+")"))
		}
	}
	if pkg.Packager != "" {
		writeKV("Packager", th.Subtitle.Render(pkg.Packager))
	}
	if pkg.FirstSubmitted != "" {
		writeKV("Submitted", th.Muted.Render(pkg.FirstSubmitted))
	}
	if pkg.LastModified != "" {
		writeKV("Updated", th.Muted.Render(pkg.LastModified))
	}
	if pkg.BuildDate != "" {
		writeKV("Build Date", th.Muted.Render(pkg.BuildDate))
	}
	if pkg.InstallDate != "" {
		writeKV("Install Date", th.RowNormal.Render(pkg.InstallDate))
	}
	if pkg.InstallScript != "" {
		stStyle := th.Muted
		if strings.EqualFold(pkg.InstallScript, "Yes") {
			stStyle = th.BadgeWarn
		}
		writeKV("Install Scr", stStyle.Render(pkg.InstallScript))
	}
	if pkg.ValidatedBy != "" {
		valText := pkg.ValidatedBy
		if pkg.Signatures != "" {
			valText += " (" + pkg.Signatures + ")"
		}
		writeKV("Validated By", th.Muted.Render(valText))
	} else if pkg.Signatures != "" {
		writeKV("Signature", th.Muted.Render(pkg.Signatures))
	}
	if pkg.SHA256Sum != "" {
		sha := pkg.SHA256Sum
		if len(sha) > 24 && valW < 64 {
			sha = sha[:12] + "…" + sha[len(sha)-10:]
		}
		writeKV("SHA-256", th.Muted.Render(sha))
	}
	if pkg.ExtendedData != "" {
		writeKV("Extended", th.Muted.Render(pkg.ExtendedData))
	}
	if pkg.FileCount > 0 {
		fileSummary := fmt.Sprintf("%d installed file(s)", pkg.FileCount)
		if len(pkg.Binaries) > 0 {
			binLimit := min(6, len(pkg.Binaries))
			binList := strings.Join(pkg.Binaries[:binLimit], ", ")
			if len(pkg.Binaries) > binLimit {
				binList += fmt.Sprintf(" (+%d)", len(pkg.Binaries)-binLimit)
			}
			fileSummary += " · bins: " + binList
		}
		writeKV("Files", th.RowNormal.Render(fileSummary))
	}
	if len(pkg.BackupFiles) > 0 {
		var formatted []string
		for _, bf := range pkg.BackupFiles {
			if strings.Contains(bf, "[modified]") {
				formatted = append(formatted, th.BadgeWarn.Render(bf))
			} else {
				formatted = append(formatted, th.Muted.Render(bf))
			}
		}
		writeKV("Config Files", strings.Join(formatted, "\n"))
	}
	if len(pkg.Provides) > 0 {
		writeKV(countLabel("Provides", "Prov", len(pkg.Provides)), th.RowNormal.Render(strings.Join(pkg.Provides, ", ")))
	}
	if len(pkg.Replaces) > 0 {
		writeKV("Replaces", th.BadgeWarn.Render(strings.Join(pkg.Replaces, ", ")))
	}
	if len(pkg.DependsOn) > 0 {
		writeKV(countLabel("Depends", "Deps", len(pkg.DependsOn)), th.RowNormal.Render(strings.Join(pkg.DependsOn, ", ")))
	}
	if len(pkg.MakeDepends) > 0 {
		writeKV(countLabel("Make Deps", "Make", len(pkg.MakeDepends)), th.Subtitle.Render(strings.Join(pkg.MakeDepends, ", ")))
	}
	if len(pkg.CheckDepends) > 0 {
		writeKV(countLabel("Check Deps", "Chk", len(pkg.CheckDepends)), th.Muted.Render(strings.Join(pkg.CheckDepends, ", ")))
	}
	if len(pkg.Keywords) > 0 {
		writeKV("Keywords", th.Muted.Render(strings.Join(pkg.Keywords, ", ")))
	}
	if len(pkg.RequiredBy) > 0 {
		writeKV(countLabel("Req By", "Req", len(pkg.RequiredBy)), th.BadgeInfo.Render(strings.Join(pkg.RequiredBy, ", ")))
	}
	if len(pkg.OptionalFor) > 0 {
		writeKV(countLabel("Opt For", "Opt", len(pkg.OptionalFor)), th.RowNormal.Render(strings.Join(pkg.OptionalFor, ", ")))
	}
	if len(pkg.Conflicts) > 0 {
		writeKV("Conflicts", th.BadgeWarn.Render(strings.Join(pkg.Conflicts, ", ")))
	}
	if len(pkg.OptionalDeps) > 0 {
		lines = append(lines, "", th.Muted.Render(fmt.Sprintf("Optional Deps (%d):", len(pkg.OptionalDeps))))
		limit := min(8, len(pkg.OptionalDeps))
		if opts.Compact {
			limit = min(4, len(pkg.OptionalDeps))
		}
		optW := max(10, innerW-4)
		for i := 0; i < limit; i++ {
			optLine := pkg.OptionalDeps[i]
			style := th.RowNormal
			if strings.Contains(optLine, "[installed]") {
				style = th.BadgeInstall
			}
			optWrapped := strings.Split(lipgloss.NewStyle().Width(optW).Render(optLine), "\n")
			lines = append(lines, "  "+th.Muted.Render(th.Icons.Bullet)+" "+style.Render(optWrapped[0]))
			for _, cont := range optWrapped[1:] {
				lines = append(lines, "    "+style.Render(cont))
			}
		}
		if len(pkg.OptionalDeps) > limit {
			lines = append(lines, th.Muted.Render(fmt.Sprintf("  ... +%d more", len(pkg.OptionalDeps)-limit)))
		}
	}
	if opts.Loading && !pkg.DetailLoaded {
		lines = append(lines, "", th.BadgeInfo.Render("Loading full package details..."))
	}

	maxLines := max(1, opts.Height)
	maxScroll := max(0, len(lines)-maxLines)
	scroll := min(max(0, opts.ScrollOffset), maxScroll)
	if scroll > 0 {
		lines = lines[scroll:]
	}
	if len(lines) > maxLines {
		if maxLines >= 2 {
			hidden := len(lines) - (maxLines - 1)
			lines = append(lines[:maxLines-1], th.Muted.Render(fmt.Sprintf("↓ +%d more line(s) · J/K to scroll", hidden)))
		} else {
			lines = lines[:maxLines]
		}
	}
	return strings.Join(lines, "\n"), maxScroll
}

func countLabel(normal, compact string, n int) string {
	lbl := fmt.Sprintf("%s (%d)", normal, n)
	if len(lbl) <= 12 {
		return lbl
	}
	return fmt.Sprintf("%s (%d)", compact, n)
}

// RenderSelectedPackages renders the queued package selection list with colored
// semantic icons (+ green install, - red remove, ↑/update yellow upgrade).
func RenderSelectedPackages(th theme.Theme, actions []backend.TxAction, sysUpgrade bool, width, height int) string {
	innerW := max(14, width)
	maxLines := max(1, height)

	var entries []string
	if sysUpgrade {
		left := th.BadgeUpdate.Render(th.Icons.Update + " System Update")
		right := th.Muted.Render("full upgrade")
		entries = append(entries, joinSpaceBetween(left, right, innerW))
	}
	for _, act := range actions {
		var iconStyled, nameStyled, meta string
		switch act.Op {
		case backend.OpInstall:
			iconStyled = th.BadgeInstall.Render("+")
			nameStyled = th.BadgeInstall.Render(act.Pkg.Key.Name)
			if act.Pkg.Key.Repo != "" {
				meta = th.BadgeRepo.Render("[" + act.Pkg.Key.Repo + "]")
			}
			if act.Pkg.Version != "" {
				if meta != "" {
					meta += " "
				}
				meta += th.Muted.Render(act.Pkg.Version)
			}
		case backend.OpRemove:
			iconStyled = th.BadgeRemove.Render("-")
			nameStyled = th.BadgeRemove.Render(act.Pkg.Key.Name)
			if act.Pkg.Protected {
				meta = th.BadgeDanger.Render(th.Icons.Protected)
			}
			flags := act.RemoveFlags
			if flags != "" {
				if meta != "" {
					meta += " "
				}
				meta += th.Muted.Render(flags)
			}
			if act.Pkg.Version != "" && innerW >= 34 {
				if meta != "" {
					meta += " "
				}
				meta += th.Muted.Render(act.Pkg.Version)
			}
		case backend.OpUpgrade:
			iconStyled = th.BadgeUpdate.Render(th.Icons.Update)
			nameStyled = th.BadgeUpdate.Render(act.Pkg.Key.Name)
			if act.Pkg.InstalledVersion != "" && act.Pkg.Version != "" {
				meta = th.Muted.Render(act.Pkg.InstalledVersion + " -> " + act.Pkg.Version)
			} else if act.Pkg.Version != "" {
				meta = th.Muted.Render(act.Pkg.Version)
			}
		}

		left := iconStyled + " " + nameStyled
		if meta != "" && lipgloss.Width(left)+lipgloss.Width(meta)+2 <= innerW {
			entries = append(entries, joinSpaceBetween(left, meta, innerW))
		} else {
			entries = append(entries, ansi.Truncate(left, innerW, "…"))
		}
	}

	if len(entries) == 0 {
		if innerW < 24 {
			out := []string{th.Muted.Render("Queue empty")}
			if maxLines >= 2 {
				out = append(out, th.Keycap.Render("[Space]")+" "+th.Muted.Render("add")+" "+th.Keycap.Render("[U]")+" "+th.Muted.Render("upd"))
			}
			return strings.Join(out, "\n")
		}
		out := []string{th.Muted.Render("No packages selected.")}
		if maxLines >= 2 {
			out = append(out, th.Keycap.Render("[Space]")+" "+th.Muted.Render("select")+"  "+th.Keycap.Render("[U]")+" "+th.Muted.Render("sys-update"))
		}
		return strings.Join(out, "\n")
	}

	if len(entries) > maxLines {
		if maxLines >= 2 {
			extra := len(entries) - (maxLines - 1)
			entries = append(entries[:maxLines-1], th.Muted.Render(fmt.Sprintf("… +%d more queued · [Enter] review", extra)))
		} else {
			entries = entries[:maxLines]
		}
	}
	return strings.Join(entries, "\n")
}

// RenderQueueFooter renders the bottom persistent queue summary and keycap HUD strip.
func RenderQueueFooter(
	th theme.Theme,
	width int,
	installCount, removeCount, upgradeCount int,
	hasSysUpgrade bool,
	hintPairs [][2]string,
) string {
	var parts []string
	if installCount > 0 {
		parts = append(parts, th.BadgeInstall.Render(fmt.Sprintf("+%d install", installCount)))
	}
	if removeCount > 0 {
		parts = append(parts, th.BadgeRemove.Render(fmt.Sprintf("-%d remove", removeCount)))
	}
	if upgradeCount > 0 {
		parts = append(parts, th.BadgeUpdate.Render(fmt.Sprintf("~%d upgrade", upgradeCount)))
	}
	if hasSysUpgrade {
		parts = append(parts, th.BadgeUpdate.Render("~System Upgrade (-Syu)"))
	}

	var queueLine string
	if len(parts) > 0 {
		left := th.QueueBar.Render("Queue: ") + strings.Join(parts, th.Muted.Render(" · "))
		clearLabel := "unselect all"
		if width < 76 {
			clearLabel = "clear"
		}
		right := th.Keycap.Render("[Enter]") + " " + th.Subtitle.Render("confirm") + "  " +
			th.Keycap.Render("[x/u]") + " " + th.Subtitle.Render(clearLabel)
		queueLine = joinSpaceBetween(left, right, width)
	} else {
		queueLine = ansi.Truncate(th.Muted.Render("Queue empty — Space to select · Tab to switch tabs · U for system update"), width, "…")
	}

	var keyParts []string
	for _, p := range hintPairs {
		keyParts = append(keyParts, th.Keycap.Render("["+p[0]+"]")+" "+th.FooterHint.Render(p[1]))
	}
	hintLine := ansi.Truncate(strings.Join(keyParts, "  "), width, "…")
	return queueLine + "\n" + hintLine
}

// ClampWindow computes the visible slice [start, end) around cursor within height rows.
func ClampWindow(total, cursor, offset, height int) (int, int, int) {
	if total <= 0 || height <= 0 {
		return 0, 0, 0
	}
	if cursor < 0 {
		cursor = 0
	}
	if cursor >= total {
		cursor = total - 1
	}
	if cursor < offset {
		offset = cursor
	}
	if cursor >= offset+height {
		offset = cursor - height + 1
	}
	if offset < 0 {
		offset = 0
	}
	end := min(total, offset+height)
	return offset, end, cursor
}

// PadRight truncates or pads text cleanly to visual width w.
func PadRight(s string, w int) string {
	if w <= 0 {
		return ""
	}
	trunc := ansi.Truncate(s, w, "…")
	vis := lipgloss.Width(trunc)
	if vis < w {
		return trunc + strings.Repeat(" ", w-vis)
	}
	return trunc
}

func joinSpaceBetween(left, right string, width int) string {
	lw := lipgloss.Width(left)
	rw := lipgloss.Width(right)
	if lw+rw+1 >= width {
		return ansi.Truncate(left+" "+right, width, "…")
	}
	return left + strings.Repeat(" ", width-lw-rw) + right
}
