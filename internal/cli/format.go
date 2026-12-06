package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/term"

	"github.com/white-wolf-err/rig/internal/appmeta"
	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/backend/arch"
	"github.com/white-wolf-err/rig/internal/cache"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/history"
	"github.com/white-wolf-err/rig/internal/ui/theme"
)

type styler struct {
	color  bool
	th     theme.Theme
	cmd    lipgloss.Style
	flag   lipgloss.Style
	arg    lipgloss.Style
	sec    lipgloss.Style
	accent lipgloss.Style
	ok     lipgloss.Style
	warn   lipgloss.Style
	err    lipgloss.Style
	muted  lipgloss.Style
}

func newStyler(w io.Writer) styler {
	isColor := false
	if os.Getenv("NO_COLOR") == "" && strings.ToLower(os.Getenv("TERM")) != "dumb" {
		if f, ok := w.(*os.File); ok && term.IsTerminal(f.Fd()) {
			isColor = true
		} else if os.Getenv("CLICOLOR_FORCE") == "1" {
			isColor = true
		}
	}
	th := theme.New(config.ThemeTerminal, config.IconAuto, true)
	if !isColor {
		th = theme.New(config.ThemeMono, config.IconAscii, true)
	}
	s := styler{
		color: isColor,
		th:    th,
	}
	if isColor {
		s.sec = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.BrightBlue)
		s.cmd = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.BrightCyan)
		s.flag = lipgloss.NewStyle().Foreground(lipgloss.Cyan)
		s.arg = lipgloss.NewStyle().Foreground(lipgloss.Yellow)
		s.accent = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.BrightWhite)
		s.ok = lipgloss.NewStyle().Foreground(lipgloss.BrightGreen)
		s.warn = lipgloss.NewStyle().Foreground(lipgloss.BrightYellow)
		s.err = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.BrightRed)
		s.muted = th.Muted
	}
	return s
}

func (s styler) render(st lipgloss.Style, txt string) string {
	if !s.color {
		return txt
	}
	return st.Render(txt)
}

func renderOptRow(s styler, opt, desc string) string {
	const colWidth = 24
	pad := max(1, colWidth-len(opt))
	styledOpt := opt
	if s.color {
		if i := strings.IndexByte(opt, '<'); i >= 0 {
			styledOpt = s.flag.Render(opt[:i]) + s.arg.Render(opt[i:])
		} else {
			styledOpt = s.flag.Render(opt)
		}
	}
	return "  " + styledOpt + strings.Repeat(" ", pad) + desc
}

func renderCmdRow(s styler, cmd, desc string) string {
	const colWidth = 24
	pad := max(1, colWidth-len(cmd))
	styledCmd := cmd
	if s.color {
		if i := strings.IndexAny(cmd, "<["); i >= 0 {
			styledCmd = s.cmd.Render(cmd[:i]) + s.arg.Render(cmd[i:])
		} else {
			styledCmd = s.cmd.Render(cmd)
		}
	}
	return "  " + styledCmd + strings.Repeat(" ", pad) + desc
}

// FormatHelp returns formatted terminal help with ANSI 16 colors when writing to a TTY.
func FormatHelp(w io.Writer) string {
	s := newStyler(w)
	var b strings.Builder

	header := fmt.Sprintf("%s — Unified Cross-Distro Package Manager (%s)", appmeta.Name, appmeta.FullVersion())
	b.WriteString(s.render(s.accent, header) + "\n\n")

	b.WriteString(s.render(s.sec, "Usage:") + "\n")
	b.WriteString("  " + s.render(s.cmd, appmeta.Name) + " " + s.render(s.arg, "[options]") + "                           Launch interactive TUI\n")
	b.WriteString("  " + s.render(s.cmd, appmeta.Name) + " " + s.render(s.arg, "<command> [options] [targets...]") + "    Run headless CLI command\n\n")

	b.WriteString(s.render(s.sec, "Commands:") + "\n")
	cmds := [][2]string{
		{"install <pkg...>", "Install packages cleanly (aliases: i, add; -i/--fzf picks via fzf)"},
		{"remove <pkg...>", "Remove installed packages (aliases: rm, uninstall; -i/--fzf picks)"},
		{"update", "Upgrade all packages across backends (aliases: upgrade, up)"},
		{"search <query>", "Search with fuzzy text or structured filters (alias: find)"},
		{"info <pkg>", "Show detailed package metadata (alias: show; -i/--fzf picks)"},
		{"list", "List installed, upgradable, or orphan packages (alias: ls)"},
		{"orphans", "Remove unused orphan packages/runtimes (native + AUR + Flatpak)"},
		{"clean-cache", "Clean package caches & disabled snaps (--full / --all to purge all)"},
		{"reinstall <pkg...>", "Reinstall specific native packages (-i/--fzf picks)"},
		{"reinstall-all", "Reinstall all native (non-foreign) OS packages"},
		{"pick", "Interactively pick packages with fzf and install"},
		{"repos [action]", "Show repo priority order, list backups, or rollback <id>"},
		{"completion <shell>", "Print shell completion script (zsh, fish, bash, nushell)"},
	}
	for _, c := range cmds {
		b.WriteString(renderCmdRow(s, c[0], c[1]) + "\n")
	}

	b.WriteString("\n" + s.render(s.sec, "Source Filters:") + "\n")
	srcFlags := [][2]string{
		{"--source <source>", "Filter by backend, status, or repo (aur, flatpak, extra...)"},
		{"--installer, --native", "Use this distro's native OS package manager (pacman/apt/dnf/zypper/apk)"},
		{"--pacman / --apt", "Pin specific native OS backend (also --dnf / --zypper / --apk)"},
		{"--aur / --flatpak", "Restrict selection or browse to AUR or Flatpak"},
		{"--snap", "Restrict selection or browse to Snap packages"},
	}
	for _, f := range srcFlags {
		b.WriteString(renderOptRow(s, f[0], f[1]) + "\n")
	}

	b.WriteString("\n" + s.render(s.sec, "Execution & List Flags:") + "\n")
	execFlags := [][2]string{
		{"-i, --interactive", "Choose interactively, allow prompts, or pick via fzf"},
		{"    --fzf", "Select packages interactively using fzf multi-select"},
		{"-y, --yes", "Non-interactive auto-confirm mode (CLI default)"},
		{"-n, --dry-run", "Simulate & print commands without modifying the system"},
		{"    --full, --all", "Purge entire caches (clean-cache: -Scc, apt clean, dnf clean all, apk purge)"},
		{"    --bypass-omarchy-hook", "Bypass Omarchy pacman upgrade guard (OMARCHY_ALLOW_DIRECT_PACMAN=1)"},
		{"    --installed", "List/filter installed packages"},
		{"    --updates", "List/filter packages with available updates"},
		{"    --orphans", "List/filter unused orphan packages"},
		{"    --explicit", "List explicitly installed packages"},
		{"    --foreign", "List foreign / AUR packages"},
	}
	for _, f := range execFlags {
		b.WriteString(renderOptRow(s, f[0], f[1]) + "\n")
	}

	b.WriteString("\n" + s.render(s.sec, "TUI & General Options:") + "\n")
	tuiFlags := [][2]string{
		{"    --tab <tab>", "Initial TUI tab: install, remove, updates, repos"},
		{"    --variant <layout>", "UI layout: modern, minimal, workbench, compact"},
		{"    --search <query>", "Pre-fill TUI package search query on startup"},
		{"    --update", "Open TUI Updates tab ready for system update"},
		{"    --sync", "Force fresh catalog sync"},
		{"    --config <path>", "Path to config.toml"},
		{"    --allow-root", "Allow running as root (UID 0, containers/CI)"},
		{"    --backends", "Show detected OS, backends, AUR helper, XDG paths and exit"},
		{"-V, --version", "Print version information and exit"},
		{"-h, --help", "Show this help message"},
	}
	for _, f := range tuiFlags {
		b.WriteString(renderOptRow(s, f[0], f[1]) + "\n")
	}

	b.WriteString("\n" + s.render(s.sec, "Search Filter Syntax:") + "\n")
	b.WriteString("  " + s.render(s.muted, "Combine inline filters with spaces or '/': [repo], repo:<id>, backend:<id>,") + "\n")
	b.WriteString("  " + s.render(s.muted, "size: 100MB - 500MB, size:>50MB, @installed, @updates, @orphan, @explicit, @foreign") + "\n")

	b.WriteString("\n" + s.render(s.sec, "Examples:") + "\n")
	examples := [][2]string{
		{appmeta.Name, "Open interactive TUI"},
		{appmeta.Name + " --installer", "Open TUI filtered to the host distro's native package manager"},
		{appmeta.Name + " --update", "Open TUI Updates tab ready for system update"},
		{appmeta.Name + " --source aur --search yay", "Open TUI filtered to AUR searching yay"},
		{appmeta.Name + ` search "[aur] / size: 100MB - 500MB"`, "Filter AUR packages between 100MB and 500MB"},
		{appmeta.Name + ` search "@installed / size:>50MB"`, "List installed packages larger than 50MB"},
		{appmeta.Name + " install firefox", "Install preferring native OS repo/priority"},
		{appmeta.Name + " install -i", "Pick package(s) interactively via fzf"},
		{appmeta.Name + " install -i firefox", "Choose source interactively across repos/layers"},
		{appmeta.Name + " install --aur yay-bin", "Install explicitly from AUR"},
		{appmeta.Name + " update --dry-run", "Preview full cross-backend upgrade"},
		{appmeta.Name + " list --orphans", "List unused orphan packages"},
		{appmeta.Name + " orphans", "Clean unused orphans across native + AUR + Flatpak"},
		{appmeta.Name + " clean-cache --full", "Purge package, AUR, Flatpak & disabled Snap caches"},
		{appmeta.Name + " reinstall-all --dry-run", "Preview reinstallation of all native packages"},
		{appmeta.Name + " completion zsh", "Output Zsh completion + fzf integration script"},
	}
	for _, ex := range examples {
		pad := max(2, 48-len(ex[0]))
		b.WriteString("  " + s.render(s.cmd, ex[0]) + strings.Repeat(" ", pad) + s.render(s.muted, "# "+ex[1]) + "\n")
	}

	return b.String()
}

type txSummary struct {
	Status           string // "Success" | "Failed" | "Cancelled"
	ExitCode         int
	Elapsed          time.Duration
	StateBefore      string
	StateAfter       string
	InstalledCount   int
	UpgradedCount    int
	RemovedCount     int
	ReinstalledCount int
	DownloadBytes    int64
	NetDeltaBytes    int64
	HasSize          bool
	SizePlannedOnly  bool
	AppliedPackages  []string
	ErrorSummary     string
	DiagLines        []string
	RetryInteractive bool
	AuditLogPath     string
}

func formatElapsed(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d >= time.Minute {
		mins := int(d / time.Minute)
		secs := (d % time.Minute).Seconds()
		return fmt.Sprintf("%dm%04.1fs", mins, secs)
	}
	if d < time.Second {
		return fmt.Sprintf("%.2fs", d.Seconds())
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

func formatSignedBytes(b int64) string {
	if b > 0 {
		return "+" + arch.FormatBytes(b)
	}
	return arch.FormatBytes(b)
}

func formatTxSummary(w io.Writer, st styler, sum txSummary) {
	if w == nil {
		return
	}
	ruleTop := "── Transaction Summary ─────────────────────────────────────────"
	ruleBot := "────────────────────────────────────────────────────────────────"
	fmt.Fprintln(w)
	fmt.Fprintln(w, st.render(st.sec, ruleTop))

	statusStyle := st.ok
	switch sum.Status {
	case "Failed":
		statusStyle = st.err
	case "Cancelled":
		statusStyle = st.warn
	}
	fmt.Fprintf(w, "  %-13s %s (exit %d)\n",
		st.render(st.muted, "Status:"),
		st.render(statusStyle, sum.Status),
		sum.ExitCode,
	)
	fmt.Fprintf(w, "  %-13s %s\n",
		st.render(st.muted, "Elapsed:"),
		formatElapsed(sum.Elapsed),
	)
	if sum.StateBefore != "" && sum.StateAfter != "" {
		fmt.Fprintf(w, "  %-13s %s -> %s\n",
			st.render(st.muted, "State:"),
			sum.StateBefore,
			sum.StateAfter,
		)
	}

	pkgSummary := fmt.Sprintf("%d installed, %d upgraded, %d removed",
		sum.InstalledCount, sum.UpgradedCount, sum.RemovedCount)
	if sum.ReinstalledCount > 0 {
		pkgSummary += fmt.Sprintf(", %d reinstalled", sum.ReinstalledCount)
	}
	fmt.Fprintf(w, "  %-13s %s\n", st.render(st.muted, "Packages:"), pkgSummary)

	if sum.HasSize {
		label := "Size:"
		if sum.SizePlannedOnly {
			label = "Planned Size:"
		}
		fmt.Fprintf(w, "  %-13s Download %s · Net Delta %s\n",
			st.render(st.muted, label),
			arch.FormatBytes(sum.DownloadBytes),
			formatSignedBytes(sum.NetDeltaBytes),
		)
	}

	if len(sum.AppliedPackages) > 0 {
		const maxShown = 12
		shown := sum.AppliedPackages
		suffix := ""
		if len(shown) > maxShown {
			suffix = fmt.Sprintf(" (+%d more)", len(shown)-maxShown)
			shown = shown[:maxShown]
		}
		fmt.Fprintf(w, "  %-13s %s%s\n",
			st.render(st.muted, "Applied:"),
			strings.Join(shown, ", "),
			suffix,
		)
	}

	if sum.Status != "Success" {
		if sum.ErrorSummary != "" {
			fmt.Fprintf(w, "  %-13s %s\n",
				st.render(st.muted, "Error:"),
				st.render(statusStyle, sum.ErrorSummary),
			)
		}
		if len(sum.DiagLines) > 0 {
			fmt.Fprintf(w, "  %s\n", st.render(st.muted, "Diagnostics (output tail):"))
			for _, dl := range sum.DiagLines {
				fmt.Fprintf(w, "    %s\n", dl)
			}
		}
		if sum.RetryInteractive {
			fmt.Fprintf(w, "  %-13s %s\n",
				st.render(st.muted, "Tip:"),
				st.render(st.warn, "Retry with -i / --interactive to answer prompts or resolve conflicts."),
			)
		}
	}

	if sum.AuditLogPath != "" {
		fmt.Fprintf(w, "  %-13s %s\n",
			st.render(st.muted, "Audit Log:"),
			sum.AuditLogPath,
		)
	}
	fmt.Fprintln(w, st.render(st.muted, ruleBot))
}

// FormatBackends renders OS, detected backends, AUR status, and XDG paths.
func FormatBackends(w io.Writer, caps backend.SystemCapabilities, cfg config.Config, cfgPath string) string {
	s := newStyler(w)
	var b strings.Builder
	b.WriteString(s.render(s.accent, appmeta.FullVersion()) + "\n")
	guardTag := ""
	if caps.HasOmarchyGuard {
		guardTag = ", omarchy-guard=true"
	}
	b.WriteString(fmt.Sprintf("%s %s (id=%s arch-based=%v%s)\n", s.render(s.muted, "OS        :"), caps.OS.PrettyName, caps.OS.ID, caps.IsArchBased(), guardTag))

	aurHelper := "none found (read-only AUR browse/search/RPC active)"
	switch {
	case !caps.IsArchBased():
		aurHelper = "unavailable (non-Arch distro)"
	case cfg.General.AURHelper == config.AUROff:
		aurHelper = "disabled in config (off)"
	case caps.HasYay && caps.HasParu:
		aurHelper = "yay, paru (pref=" + string(cfg.General.AURHelper) + ")"
	case caps.HasYay:
		aurHelper = "yay"
	case caps.HasParu:
		aurHelper = "paru"
	}
	b.WriteString(fmt.Sprintf("%s %s\n", s.render(s.muted, "AUR       :"), aurHelper))
	b.WriteString(fmt.Sprintf("%s pacman=%v apt=%v dnf=%v(%s) zypper=%v apk=%v flatpak=%v snap=%v\n",
		s.render(s.muted, "Backends  :"),
		caps.HasPacman, caps.HasApt, caps.HasDnf, caps.DnfBinary, caps.HasZypper, caps.HasApk, caps.HasFlatpak, caps.HasSnap))
	b.WriteString(fmt.Sprintf("%s %s\n", s.render(s.muted, "Config    :"), cfgPath))
	if cacheDir, err := cache.DefaultDir(); err == nil {
		b.WriteString(fmt.Sprintf("%s %s\n", s.render(s.muted, "Cache Dir :"), cacheDir))
	}
	if stateDir, err := history.DefaultDir(); err == nil {
		b.WriteString(fmt.Sprintf("%s %s\n", s.render(s.muted, "State Dir :"), stateDir))
	}
	return b.String()
}

func sourceLabel(p backend.Package) string {
	if p.Key.Repo != "" && p.Key.Repo != p.Key.Backend {
		return p.Key.Backend + ":" + p.Key.Repo + "/" + p.Key.Name
	}
	return p.Key.Backend + "/" + p.Key.Name
}

func statusIcon(s styler, p backend.Package) string {
	switch {
	case p.Upgradable:
		return s.render(s.th.BadgeUpdate, s.th.Icons.Update)
	case p.Installed:
		return s.render(s.th.BadgeInstall, s.th.Icons.Installed)
	default:
		return " "
	}
}

func truncateCell(v string, maxW int) string {
	if maxW <= 3 || len(v) <= maxW {
		return v
	}
	return v[:maxW-1] + "~"
}
