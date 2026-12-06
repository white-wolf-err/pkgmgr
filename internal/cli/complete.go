package cli

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/white-wolf-err/rig/internal/backend"
)

const (
	completeDefaultLimit = 250
	completeFzfLimit     = 50000
	completeFastTimeout  = 1800 * time.Millisecond
)

type completionItem struct {
	Value string
	Desc  string
}

var completionSubcommands = []completionItem{
	{Value: "install", Desc: "Install packages cleanly (aliases: i, add)"},
	{Value: "remove", Desc: "Remove installed packages (aliases: rm, uninstall)"},
	{Value: "update", Desc: "Upgrade all packages across backends (aliases: upgrade, up)"},
	{Value: "search", Desc: "Search packages using fuzzy text or structured filters"},
	{Value: "info", Desc: "Show detailed package metadata (alias: show)"},
	{Value: "list", Desc: "List installed, upgradable, or orphan packages"},
	{Value: "orphans", Desc: "Remove unused orphan packages & Flatpak runtimes"},
	{Value: "clean-cache", Desc: "Clean package, AUR, Flatpak & Snap caches (--full to purge all)"},
	{Value: "reinstall", Desc: "Reinstall specific native packages"},
	{Value: "reinstall-all", Desc: "Reinstall all native (non-foreign) OS packages"},
	{Value: "repos", Desc: "Inspect repo priority order, backups, or rollback"},
	{Value: "pick", Desc: "Interactively select packages with fzf and install"},
	{Value: "completion", Desc: "Print shell completion script (zsh, fish, bash, nushell)"},
}

var completionLongFlags = []completionItem{
	{Value: "--installer", Desc: "Use host distro's native OS package manager"},
	{Value: "--native", Desc: "Alias for --installer (native OS package manager)"},
	{Value: "--aur", Desc: "Restrict selection or browse to AUR"},
	{Value: "--flatpak", Desc: "Restrict selection or browse to Flatpak"},
	{Value: "--pacman", Desc: "Use native pacman backend"},
	{Value: "--apt", Desc: "Use native APT backend"},
	{Value: "--dnf", Desc: "Use native DNF backend"},
	{Value: "--zypper", Desc: "Use native Zypper backend"},
	{Value: "--apk", Desc: "Use native APK backend"},
	{Value: "--snap", Desc: "Restrict selection or browse to Snap"},
	{Value: "--source", Desc: "Filter by backend, status, or repository ID"},
	{Value: "--tab", Desc: "Initial TUI tab (install, remove, updates, repos)"},
	{Value: "--variant", Desc: "TUI layout preset (modern, minimal, workbench, compact)"},
	{Value: "--search", Desc: "Pre-fill TUI search query on startup"},
	{Value: "--update", Desc: "Open TUI Updates tab ready for system update"},
	{Value: "--sync", Desc: "Force fresh catalog sync"},
	{Value: "--config", Desc: "Path to config.toml"},
	{Value: "--allow-root", Desc: "Allow running as root (UID 0, containers/CI)"},
	{Value: "--dry-run", Desc: "Simulate and print commands without modifying system"},
	{Value: "--full", Desc: "Purge entire package & AUR caches (with clean-cache)"},
	{Value: "--all", Desc: "Purge entire package & AUR caches (alias for --full)"},
	{Value: "--bypass-omarchy-hook", Desc: "Bypass Omarchy update guard hook (OMARCHY_ALLOW_DIRECT_PACMAN=1)"},
	{Value: "--interactive", Desc: "Interactive source choice, prompts, or fzf picker"},
	{Value: "--yes", Desc: "Non-interactive auto-confirm mode"},
	{Value: "--fzf", Desc: "Select packages interactively using fzf"},
	{Value: "--installed", Desc: "List/filter installed packages"},
	{Value: "--updates", Desc: "List/filter packages with available updates"},
	{Value: "--orphans", Desc: "List/filter unused orphan packages"},
	{Value: "--explicit", Desc: "List explicitly installed packages"},
	{Value: "--foreign", Desc: "List foreign / AUR packages"},
	{Value: "--backends", Desc: "Show detected OS, backends, and XDG paths"},
	{Value: "--version", Desc: "Print version information and exit"},
	{Value: "--help", Desc: "Show help message and exit"},
}

var completionShortFlags = []completionItem{
	{Value: "-i", Desc: "Interactive mode / fzf package picker"},
	{Value: "-y", Desc: "Non-interactive auto-confirm"},
	{Value: "-n", Desc: "Dry-run simulation without modifying system"},
	{Value: "-V", Desc: "Print version information"},
	{Value: "-h", Desc: "Show help message"},
}

var completionShells = []completionItem{
	{Value: "zsh", Desc: "Zsh completion script with fzf-tab & widget integration"},
	{Value: "fish", Desc: "Fish shell completion script with tabular descriptions"},
	{Value: "bash", Desc: "Bash completion script with fzf popup helper"},
	{Value: "nushell", Desc: "Nushell extern and structured completer module"},
}

var completionTabs = []completionItem{
	{Value: "install", Desc: "Install & search catalog screen"},
	{Value: "remove", Desc: "Remove & orphan cleanup screen"},
	{Value: "updates", Desc: "Pending updates screen"},
	{Value: "repos", Desc: "Repository priority & backup screen"},
}

var completionVariants = []completionItem{
	{Value: "modern", Desc: "Rounded panels with responsive side/stacked layout"},
	{Value: "minimal", Desc: "Borderless hairline layout"},
	{Value: "workbench", Desc: "Three-column source/count cockpit layout"},
	{Value: "compact", Desc: "Dense full-width list layout"},
}

var completionReposActions = []completionItem{
	{Value: "list", Desc: "Show repository priority order"},
	{Value: "backups", Desc: "List recorded repository config backups"},
	{Value: "rollback", Desc: "Restore a recorded repository config backup"},
}

func normalizeShellName(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "zsh":
		return "zsh", true
	case "fish":
		return "fish", true
	case "bash":
		return "bash", true
	case "nushell", "nu":
		return "nushell", true
	default:
		return "", false
	}
}

func sanitizeOneLine(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	return strings.TrimSpace(s)
}

func writeCompletionItems(env Env, items []completionItem) {
	for _, it := range items {
		val := sanitizeOneLine(it.Value)
		if val == "" {
			continue
		}
		desc := sanitizeOneLine(it.Desc)
		if desc != "" {
			fmt.Fprintf(env.Out, "%s\t%s\n", val, desc)
		} else {
			fmt.Fprintln(env.Out, val)
		}
	}
}

func runCompletion(opts Options, env Env) error {
	script, ok := CompletionScript(opts.Args[0])
	if !ok {
		return fmt.Errorf("unsupported shell %q (valid: zsh, fish, bash, nushell)", opts.Args[0])
	}
	_, err := fmt.Fprint(env.Out, script)
	return err
}

type completeState struct {
	cur          string
	expectFlag   string
	subcmd       Command
	subArgs      []string
	sourceFilter string
	usedTargets  map[string]bool
	endOfFlags   bool
	fzfMode      bool
}

func parseCompleteState(args []string) completeState {
	return parseCompleteStateWithCaps(args, backend.SystemCapabilities{})
}

func parseCompleteStateWithCaps(args []string, caps backend.SystemCapabilities) completeState {
	shellEnv := strings.ToLower(strings.TrimSpace(os.Getenv("RIG_COMPLETE_SHELL")))
	st := completeState{
		usedTargets: make(map[string]bool),
		fzfMode:     shellEnv == "fzf" || shellEnv == "fzf-tab",
	}
	var prior []string
	if len(args) > 0 {
		st.cur = args[len(args)-1]
		prior = args[:len(args)-1]
	}

	var rawSource string
	for i := 0; i < len(prior); i++ {
		tok := prior[i]
		if st.endOfFlags {
			if st.subcmd == "" {
				if cmd, ok := resolveSubcommand(strings.ToLower(tok)); ok {
					st.subcmd = cmd
					continue
				}
			}
			st.subArgs = append(st.subArgs, tok)
			st.usedTargets[strings.ToLower(tok)] = true
			continue
		}
		if tok == "--" {
			st.endOfFlags = true
			continue
		}
		if strings.HasPrefix(tok, "--") {
			body := tok[2:]
			if name, val, hasEq := strings.Cut(body, "="); hasEq {
				switch name {
				case "source":
					rawSource = val
				}
				continue
			}
			if valueFlags[body] {
				if i+1 >= len(prior) {
					st.expectFlag = body
					break
				}
				val := prior[i+1]
				i++
				if body == "source" {
					rawSource = val
				}
				continue
			}
			switch body {
			case "aur", "flatpak", "snap", "pacman", "apt", "dnf", "zypper", "apk":
				rawSource = body
			case "installer", "native":
				if native := ResolvePrimaryNativeSource(caps); native != "" {
					rawSource = native
				}
			}
			continue
		}
		if strings.HasPrefix(tok, "-") && len(tok) > 1 {
			name := tok[1:]
			if valueFlags[name] {
				if i+1 >= len(prior) {
					st.expectFlag = name
					break
				}
				val := prior[i+1]
				i++
				if name == "source" {
					rawSource = val
				}
			}
			continue
		}

		if st.subcmd == "" {
			if cmd, ok := resolveSubcommand(strings.ToLower(tok)); ok {
				st.subcmd = cmd
				continue
			}
		}
		st.subArgs = append(st.subArgs, tok)
		st.usedTargets[strings.ToLower(tok)] = true
	}

	st.sourceFilter = strings.ToLower(strings.TrimSpace(rawSource))
	return st
}

func runComplete(ctx context.Context, opts Options, env Env) error {
	st := parseCompleteStateWithCaps(opts.Args, env.Caps)

	// 1. Flag values (--source, --tab, --variant, or --flag=value).
	if st.expectFlag != "" {
		switch st.expectFlag {
		case "source":
			writeCompletionItems(env, completeSources(ctx, env, st.cur, ""))
		case "tab":
			writeCompletionItems(env, filterCompletionItems(completionTabs, st.cur, ""))
		case "variant":
			writeCompletionItems(env, filterCompletionItems(completionVariants, st.cur, ""))
		case "config", "search":
		}
		return nil
	}

	if !st.endOfFlags && strings.HasPrefix(st.cur, "--") && strings.Contains(st.cur, "=") {
		flagPrefix, valPrefix, _ := strings.Cut(st.cur, "=")
		switch flagPrefix {
		case "--source":
			writeCompletionItems(env, completeSources(ctx, env, valPrefix, "--source="))
			return nil
		case "--tab":
			writeCompletionItems(env, filterCompletionItems(completionTabs, valPrefix, "--tab="))
			return nil
		case "--variant":
			writeCompletionItems(env, filterCompletionItems(completionVariants, valPrefix, "--variant="))
			return nil
		}
	}

	// 2. Flags when current token begins with '-'.
	if !st.endOfFlags && strings.HasPrefix(st.cur, "-") {
		var items []completionItem
		if !strings.HasPrefix(st.cur, "--") {
			items = append(items, filterCompletionItems(completionShortFlags, st.cur, "")...)
		}
		items = append(items, filterCompletionItems(completionLongFlags, st.cur, "")...)
		writeCompletionItems(env, items)
		return nil
	}

	// 3. Top-level subcommand completion.
	if st.subcmd == "" {
		writeCompletionItems(env, filterCompletionItems(completionSubcommands, st.cur, ""))
		return nil
	}

	// 4. Context-specific subcommand completion.
	switch st.subcmd {
	case CmdCompletion:
		if len(st.subArgs) == 0 {
			writeCompletionItems(env, filterCompletionItems(completionShells, st.cur, ""))
		}
	case CmdRepos:
		if len(st.subArgs) == 0 {
			writeCompletionItems(env, filterCompletionItems(completionReposActions, st.cur, ""))
		} else if len(st.subArgs) == 1 && strings.EqualFold(st.subArgs[0], "rollback") && env.RepoManager != nil {
			fastCtx, cancel := context.WithTimeout(ctx, completeFastTimeout)
			defer cancel()
			if backups, err := env.RepoManager.ListBackups(fastCtx); err == nil {
				var items []completionItem
				for _, bk := range backups {
					desc := strings.TrimSpace(bk.Timestamp + " - " + bk.Summary)
					items = append(items, completionItem{Value: bk.ID, Desc: desc})
				}
				writeCompletionItems(env, filterCompletionItems(items, st.cur, ""))
			}
		}
	case CmdInstall, CmdInfo, CmdSearch, CmdPick:
		pkgs, repos := loadAvailableForCompletion(ctx, env, st.sourceFilter)
		items := completePackageCandidates(pkgs, repos, env, st, false)
		writeCompletionItems(env, items)
	case CmdRemove, CmdReinstall:
		inst := loadInstalledForCompletion(ctx, env)
		items := completePackageCandidates(inst, nil, env, st, st.subcmd == CmdReinstall)
		writeCompletionItems(env, items)
	case CmdList, CmdUpdate, CmdOrphans, CmdCleanCache, CmdReinstallAll:
		// No positional package targets for these commands.
	}
	return nil
}

func filterCompletionItems(items []completionItem, prefix string, prepend string) []completionItem {
	pLower := strings.ToLower(prefix)
	var out []completionItem
	for _, it := range items {
		if pLower == "" || strings.HasPrefix(strings.ToLower(it.Value), pLower) {
			out = append(out, completionItem{
				Value: prepend + it.Value,
				Desc:  it.Desc,
			})
		}
	}
	return out
}

func completeSources(ctx context.Context, env Env, prefix string, prepend string) []completionItem {
	var candidates []completionItem
	seen := make(map[string]bool)
	add := func(id, desc string) {
		key := strings.ToLower(strings.TrimSpace(id))
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		candidates = append(candidates, completionItem{Value: key, Desc: desc})
	}

	var repos []backend.RepoInfo
	if env.CacheStore != nil {
		if snap, ok, _ := env.CacheStore.Load(); ok && len(snap.Repos) > 0 {
			repos = snap.Repos
		}
	}
	if len(repos) == 0 && env.RepoManager != nil {
		fastCtx, cancel := context.WithTimeout(ctx, completeFastTimeout)
		repos, _ = env.RepoManager.ListRepos(fastCtx)
		cancel()
	}

	for _, r := range repos {
		id := stripRepoScope(r.ID)
		desc := r.Backend + " repository"
		if r.PackageCount > 0 {
			desc = fmt.Sprintf("[%s] %d packages", r.Backend, r.PackageCount)
		} else if r.Backend != "" {
			desc = fmt.Sprintf("[%s] repository", r.Backend)
		}
		add(id, desc)
	}
	for _, b := range availableSourceNames(env.Caps, env.Config) {
		add(b, b+" backend")
	}
	add("installed", "Installed packages only")
	add("updates", "Packages with pending updates")
	add("not-installed", "Available packages not yet installed")
	add("all", "All enabled sources")

	return filterCompletionItems(candidates, prefix, prepend)
}

func loadAvailableForCompletion(ctx context.Context, env Env, sourceFilter string) ([]backend.Package, []backend.RepoInfo) {
	// 1. Fast cache first (avoids any slow network sync during shell completion).
	var repos []backend.RepoInfo
	if env.CacheStore != nil {
		if snap, ok, _ := env.CacheStore.Load(); ok && len(snap.Available) > 0 {
			repos = snap.Repos
			if sourceFilter == "" || hasSourceInCatalog(snap.Available, sourceFilter) {
				return snap.Available, repos
			}
		}
	}

	if env.Provider == nil {
		return nil, repos
	}

	fastCtx, cancel := context.WithTimeout(ctx, completeFastTimeout)
	defer cancel()

	// 2. Fallback to fast local query only when cache is missing or misses pinned source.
	if mp, ok := env.Provider.(*backend.MultiProvider); ok {
		if sourceFilter != "" && isBackendID(sourceFilter) {
			p := mp.ProviderForBackend(fastCtx, sourceFilter)
			if p != nil && p.Available(fastCtx) {
				// Never block on 10s AUR metadata download when local aur-meta cache is missing.
				if sourceFilter == "aur" {
					if hc, okMeta := p.(interface{ HasCachedMeta() bool }); okMeta && !hc.HasCachedMeta() {
						inst, _ := p.ListInstalled(fastCtx)
						return inst, repos
					}
				}
				if fast, okFast := p.(backend.CatalogFastProvider); okFast {
					if pkgs, err := fast.ListAvailableFast(fastCtx); err == nil {
						return pkgs, repos
					}
				} else if pkgs, err := p.ListAvailable(fastCtx); err == nil {
					return pkgs, repos
				}
			}
		}
		avail, _, loadedRepos, err := mp.ListPrimaryCatalog(fastCtx, env.RepoManager)
		if err == nil {
			if len(loadedRepos) > 0 {
				repos = loadedRepos
			}
			return avail, repos
		}
		return nil, repos
	}

	if fast, ok := env.Provider.(backend.CatalogFastProvider); ok {
		if pkgs, err := fast.ListAvailableFast(fastCtx); err == nil {
			return pkgs, repos
		}
	}
	if pkgs, err := env.Provider.ListAvailable(fastCtx); err == nil {
		return pkgs, repos
	}
	return nil, repos
}

func hasSourceInCatalog(pkgs []backend.Package, sourceFilter string) bool {
	for _, p := range pkgs {
		if matchesSourceFilter(p, sourceFilter) {
			return true
		}
	}
	return false
}

func loadInstalledForCompletion(ctx context.Context, env Env) []backend.Package {
	if env.Provider != nil {
		fastCtx, cancel := context.WithTimeout(ctx, completeFastTimeout)
		inst, err := env.Provider.ListInstalled(fastCtx)
		cancel()
		if err == nil && len(inst) > 0 {
			return inst
		}
	}
	if env.CacheStore != nil {
		if snap, ok, _ := env.CacheStore.Load(); ok && len(snap.Installed) > 0 {
			return snap.Installed
		}
	}
	return nil
}

func completePackageCandidates(
	pkgs []backend.Package,
	repos []backend.RepoInfo,
	env Env,
	st completeState,
	nativeOnly bool,
) []completionItem {
	if len(pkgs) == 0 {
		return nil
	}
	primaryID := primaryBackendID(env.Provider)
	pkgs = applyPreferredPriority(pkgs, repos, env.Config.Priorities.PreferredRepo)

	rawPrefix := ""
	repoFilter := ""
	pkgPrefix := strings.ToLower(st.cur)
	hasSlash := false
	if slash := strings.IndexByte(st.cur, '/'); slash >= 0 {
		hasSlash = true
		rawPrefix = st.cur[:slash]
		repoFilter = strings.ToLower(strings.TrimSpace(rawPrefix))
		pkgPrefix = strings.ToLower(st.cur[slash+1:])
	}

	type scored struct {
		val       string
		desc      string
		exact     bool
		prefixHit bool
		layer     int
		repoPrio  int
		nameLen   int
		nameLower string
		canonical string
	}

	candidates := make([]scored, 0, min(len(pkgs), 512))
	for _, p := range pkgs {
		if p.Key.Name == "" {
			continue
		}
		if nativeOnly {
			if p.Foreign || (primaryID != "" && p.Key.Backend != primaryID) {
				continue
			}
		}
		if st.sourceFilter != "" && !matchesSourceFilter(p, st.sourceFilter) {
			continue
		}
		if hasSlash {
			repoClean := strings.ToLower(stripRepoScope(p.Key.Repo))
			if repoClean != repoFilter && !strings.EqualFold(p.Key.Backend, repoFilter) {
				continue
			}
		}

		nameLower := strings.ToLower(p.Key.Name)
		prefixHit := pkgPrefix == "" || strings.HasPrefix(nameLower, pkgPrefix)
		containsHit := false
		if !prefixHit && st.fzfMode && pkgPrefix != "" {
			containsHit = strings.Contains(nameLower, pkgPrefix)
		}
		if !prefixHit && !containsHit && p.Key.Backend == "flatpak" && pkgPrefix != "" {
			if short := strings.ToLower(flatpakShortName(p.Key.Name)); short != "" {
				if strings.HasPrefix(short, pkgPrefix) {
					prefixHit = true
				} else if st.fzfMode && strings.Contains(short, pkgPrefix) {
					containsHit = true
				}
			}
		}
		if !prefixHit && !containsHit {
			continue
		}

		val := p.Key.Name
		if hasSlash {
			val = rawPrefix + "/" + p.Key.Name
		}
		if st.usedTargets[strings.ToLower(val)] || st.usedTargets[nameLower] {
			continue
		}

		repoTag := stripRepoScope(p.Key.Repo)
		if repoTag == "" {
			repoTag = p.Key.Backend
		}
		desc := fmt.Sprintf("[%s] %s", repoTag, p.Version)
		if cleanDesc := sanitizeOneLine(p.Description); cleanDesc != "" {
			desc += " - " + cleanDesc
		}

		candidates = append(candidates, scored{
			val:       val,
			desc:      desc,
			exact:     pkgPrefix != "" && nameLower == pkgPrefix,
			prefixHit: prefixHit,
			layer:     layerRank(p.Key.Backend, primaryID),
			repoPrio:  p.RepoPriority,
			nameLen:   len(p.Key.Name),
			nameLower: nameLower,
			canonical: p.Key.String(),
		})
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		ci, cj := candidates[i], candidates[j]
		if ci.exact != cj.exact {
			return ci.exact
		}
		if ci.prefixHit != cj.prefixHit {
			return ci.prefixHit
		}
		if pkgPrefix != "" && ci.nameLen != cj.nameLen {
			return ci.nameLen < cj.nameLen
		}
		if ci.layer != cj.layer {
			return ci.layer < cj.layer
		}
		if ci.repoPrio != cj.repoPrio {
			return ci.repoPrio < cj.repoPrio
		}
		if ci.nameLower != cj.nameLower {
			return ci.nameLower < cj.nameLower
		}
		return ci.canonical < cj.canonical
	})

	limit := completeDefaultLimit
	if st.fzfMode {
		limit = completeFzfLimit
	}

	seen := make(map[string]struct{}, min(len(candidates), limit))
	out := make([]completionItem, 0, min(len(candidates), limit))
	for _, c := range candidates {
		k := strings.ToLower(c.val)
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, completionItem{Value: c.val, Desc: c.desc})
		if len(out) >= limit {
			break
		}
	}
	return out
}
