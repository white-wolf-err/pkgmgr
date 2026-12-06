package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/config"
	"github.com/white-wolf-err/pkgmgr/internal/search"
)

type parsedTarget struct {
	Raw          string
	BackendHint  string
	RepoHint     string
	ScopeHint    string
	Name         string
	HasQualifier bool
}

func parseTarget(raw string) parsedTarget {
	t := strings.TrimSpace(raw)
	out := parsedTarget{Raw: raw, Name: t}
	if strings.Contains(t, ":") {
		parts := strings.Split(t, ":")
		switch len(parts) {
		case 2:
			out.BackendHint = strings.ToLower(strings.TrimSpace(parts[0]))
			out.Name = strings.TrimSpace(parts[1])
			out.HasQualifier = out.BackendHint != ""
			return out
		case 3:
			out.BackendHint = strings.ToLower(strings.TrimSpace(parts[0]))
			out.RepoHint = strings.ToLower(strings.TrimSpace(parts[1]))
			out.Name = strings.TrimSpace(parts[2])
			out.HasQualifier = true
			return out
		default:
			if len(parts) >= 4 {
				out.BackendHint = strings.ToLower(strings.TrimSpace(parts[0]))
				out.RepoHint = strings.ToLower(strings.TrimSpace(parts[1]))
				out.ScopeHint = strings.ToLower(strings.TrimSpace(parts[2]))
				out.Name = strings.Join(parts[3:], ":")
				out.HasQualifier = true
				return out
			}
		}
	}
	if slash := strings.IndexByte(t, '/'); slash > 0 && slash < len(t)-1 {
		prefix := strings.ToLower(strings.TrimSpace(t[:slash]))
		name := strings.TrimSpace(t[slash+1:])
		if prefix != "" && name != "" {
			if isBackendID(prefix) {
				out.BackendHint = prefix
			} else {
				out.RepoHint = prefix
			}
			out.Name = name
			out.HasQualifier = true
		}
	}
	return out
}

func isBackendID(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "pacman", "aur", "flatpak", "snap", "apt", "dnf", "zypper", "apk":
		return true
	default:
		return false
	}
}

func stripRepoScope(repo string) string {
	r := strings.TrimSpace(repo)
	for _, suf := range []string{" (user)", " (system)"} {
		r = strings.TrimSuffix(r, suf)
	}
	return r
}

func flatpakShortName(id string) string {
	if strings.Count(id, ".") < 2 {
		return ""
	}
	dot := strings.LastIndexByte(id, '.')
	if dot < 0 || dot >= len(id)-1 {
		return ""
	}
	return id[dot+1:]
}

func matchesTarget(p backend.Package, pt parsedTarget) (matched bool, exactName bool) {
	if pt.BackendHint != "" && !strings.EqualFold(p.Key.Backend, pt.BackendHint) {
		return false, false
	}
	if pt.RepoHint != "" {
		repo := strings.ToLower(stripRepoScope(p.Key.Repo))
		if repo != pt.RepoHint && !strings.EqualFold(p.Key.Repo, pt.RepoHint) {
			return false, false
		}
	}
	if pt.ScopeHint != "" && !strings.EqualFold(p.Key.Scope, pt.ScopeHint) {
		return false, false
	}
	if strings.EqualFold(p.Key.Name, pt.Name) {
		return true, true
	}
	if p.Key.Backend == "flatpak" {
		if short := flatpakShortName(p.Key.Name); short != "" && strings.EqualFold(short, pt.Name) {
			return true, false
		}
	}
	return false, false
}

func matchesSourceFilter(p backend.Package, src string) bool {
	s := strings.ToLower(strings.TrimSpace(src))
	switch s {
	case "", "all":
		return true
	case "installed":
		return p.Installed
	case "updates":
		return p.Upgradable
	case "not-installed", "notinstalled":
		return !p.Installed
	default:
		if strings.EqualFold(p.Key.Backend, s) {
			return true
		}
		return strings.EqualFold(stripRepoScope(p.Key.Repo), s) || strings.EqualFold(p.Key.Repo, s)
	}
}

func layerRank(backendID, primaryID string) int {
	switch {
	case primaryID != "" && backendID == primaryID:
		return 0
	case backendID == "pacman" || backendID == "apt" || backendID == "dnf" || backendID == "zypper" || backendID == "apk":
		return 0
	case backendID == "flatpak":
		return 1
	case backendID == "aur":
		return 2
	case backendID == "snap":
		return 3
	default:
		return 4
	}
}

type rankedCandidate struct {
	pkg       backend.Package
	exactName bool
	layer     int
	repoRank  int
}

// RankCandidates orders matching package candidates deterministically:
// 1. Exact full package name matches before Flatpak AppID suffix matches.
// 2. Native primary OS backend > Flatpak / AUR > Snap.
// 3. Configured PreferredRepo and active #1..N repository priority order.
func RankCandidates(pkgs []backend.Package, pt parsedTarget, primaryID string, repos []backend.RepoInfo, preferredRepo string) []backend.Package {
	if len(pkgs) == 0 {
		return nil
	}
	repoOrder := make(map[string]int, len(repos))
	for i, r := range repos {
		id := strings.ToLower(stripRepoScope(r.ID))
		if id != "" {
			if _, exists := repoOrder[id]; !exists {
				repoOrder[id] = i + 1
			}
		}
	}
	pref := strings.ToLower(strings.TrimSpace(preferredRepo))
	if pref == "auto" {
		pref = ""
	}

	ranked := make([]rankedCandidate, 0, len(pkgs))
	for _, p := range pkgs {
		matched, exact := matchesTarget(p, pt)
		if !matched {
			continue
		}
		lr := layerRank(p.Key.Backend, primaryID)
		repoLower := strings.ToLower(stripRepoScope(p.Key.Repo))
		rr := p.RepoPriority + 100
		if rr < 100 {
			rr = 100
		}
		if pref != "" && (repoLower == pref || strings.EqualFold(p.Key.Backend, pref)) {
			rr = 0
		} else if ord, ok := repoOrder[repoLower]; ok {
			rr = ord
		} else if p.RepoPriority > 0 && p.RepoPriority < 900 {
			rr = p.RepoPriority
		}
		ranked = append(ranked, rankedCandidate{
			pkg:       p,
			exactName: exact,
			layer:     lr,
			repoRank:  rr,
		})
	}

	sort.SliceStable(ranked, func(i, j int) bool {
		ci, cj := ranked[i], ranked[j]
		if ci.exactName != cj.exactName {
			return ci.exactName
		}
		if ci.layer != cj.layer {
			return ci.layer < cj.layer
		}
		if ci.repoRank != cj.repoRank {
			return ci.repoRank < cj.repoRank
		}
		if ci.pkg.Key.Backend == "flatpak" && cj.pkg.Key.Backend == "flatpak" && ci.pkg.Key.Scope != cj.pkg.Key.Scope {
			if ci.pkg.Key.Scope == "user" {
				return true
			}
			if cj.pkg.Key.Scope == "user" {
				return false
			}
		}
		if ci.pkg.Key.Name != cj.pkg.Key.Name {
			return ci.pkg.Key.Name < cj.pkg.Key.Name
		}
		if ci.pkg.Key.Repo != cj.pkg.Key.Repo {
			return ci.pkg.Key.Repo < cj.pkg.Key.Repo
		}
		return ci.pkg.Key.String() < cj.pkg.Key.String()
	})

	// Deduplicate identical Key.String() entries.
	seen := make(map[string]struct{}, len(ranked))
	out := make([]backend.Package, 0, len(ranked))
	for _, c := range ranked {
		k := c.pkg.Key.String()
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, c.pkg)
	}
	return out
}

func resolveInstallCandidates(
	ctx context.Context,
	rawTarget string,
	catalog []backend.Package,
	sourceFilter string,
	primaryID string,
	repos []backend.RepoInfo,
	cfg config.Config,
	interactive bool,
	in io.Reader,
	out io.Writer,
	st styler,
) (selected backend.Package, alternates []backend.Package, err error) {
	pt := parseTarget(rawTarget)
	var rawMatches []backend.Package
	for _, p := range catalog {
		if !matchesSourceFilter(p, sourceFilter) {
			continue
		}
		if ok, _ := matchesTarget(p, pt); ok {
			rawMatches = append(rawMatches, p)
		}
	}
	candidates := RankCandidates(rawMatches, pt, primaryID, repos, cfg.Priorities.PreferredRepo)
	if len(candidates) == 0 {
		sug := suggestPackages(ctx, pt.Name, catalog, sourceFilter)
		if len(sug) > 0 {
			return backend.Package{}, nil, fmt.Errorf("package %q not found (did you mean: %s?)", rawTarget, strings.Join(sug, ", "))
		}
		if sourceFilter != "" {
			return backend.Package{}, nil, fmt.Errorf("package %q not found in source %q", rawTarget, sourceFilter)
		}
		return backend.Package{}, nil, fmt.Errorf("package %q not found in any enabled repository or backend", rawTarget)
	}

	if len(candidates) == 1 {
		return candidates[0], nil, nil
	}

	// Guard against non-interactive ambiguity when multiple distinct Flatpak suffix
	// matches exist without any exact full AppID match.
	exactFound := false
	for _, c := range candidates {
		if strings.EqualFold(c.Key.Name, pt.Name) {
			exactFound = true
			break
		}
	}
	if !exactFound && !interactive {
		var ids []string
		for _, c := range candidates[:min(5, len(candidates))] {
			ids = append(ids, sourceLabel(c))
		}
		return backend.Package{}, nil, fmt.Errorf("multiple Flatpak apps match %q (%s); specify exact App ID or pass -i to choose", rawTarget, strings.Join(ids, ", "))
	}

	if interactive {
		chosen, err := promptCandidateChoice(rawTarget, candidates, primaryID, repos, cfg.Priorities.PreferredRepo, in, out, st)
		if err != nil {
			return backend.Package{}, nil, err
		}
		var alts []backend.Package
		for _, c := range candidates {
			if c.Key.String() != chosen.Key.String() {
				alts = append(alts, c)
			}
		}
		return chosen, alts, nil
	}

	return candidates[0], candidates[1:], nil
}

func promptCandidateChoice(
	target string,
	candidates []backend.Package,
	primaryID string,
	repos []backend.RepoInfo,
	preferredRepo string,
	in io.Reader,
	out io.Writer,
	st styler,
) (backend.Package, error) {
	if out == nil {
		out = io.Discard
	}
	fmt.Fprintf(out, "\n%s %q:\n", st.render(st.sec, "Multiple sources found for"), target)
	topRepo := ""
	if preferredRepo != "" && preferredRepo != "auto" {
		topRepo = preferredRepo
	} else if len(repos) > 0 {
		topRepo = stripRepoScope(repos[0].ID)
	}

	for i, c := range candidates {
		tag := ""
		if c.Installed {
			tag += " [installed]"
		}
		if i == 0 && primaryID != "" && c.Key.Backend == primaryID && (topRepo == "" || strings.EqualFold(stripRepoScope(c.Key.Repo), topRepo)) {
			tag += " [preferred]"
		}
		repoCol := c.Key.Backend
		if c.Key.Repo != "" && c.Key.Repo != c.Key.Backend {
			repoCol = c.Key.Backend + ":" + c.Key.Repo
		}
		fmt.Fprintf(out, "  %s %-22s %-34s %-16s%s\n",
			st.render(st.arg, fmt.Sprintf("[%d]", i+1)),
			repoCol,
			truncateCell(c.Key.Name, 34),
			truncateCell(c.Version, 16),
			st.render(st.muted, tag),
		)
	}

	reader := bufio.NewReader(in)
	for {
		fmt.Fprintf(out, "Select source [1-%d, default 1, q cancel]: ", len(candidates))
		line, err := reader.ReadString('\n')
		if err != nil && len(strings.TrimSpace(line)) == 0 {
			return backend.Package{}, fmt.Errorf("cancelled")
		}
		ans := strings.TrimSpace(strings.ToLower(line))
		if ans == "" {
			return candidates[0], nil
		}
		if ans == "q" || ans == "quit" || ans == "c" || ans == "cancel" {
			return backend.Package{}, fmt.Errorf("cancelled by user")
		}
		n, convErr := strconv.Atoi(ans)
		if convErr == nil && n >= 1 && n <= len(candidates) {
			return candidates[n-1], nil
		}
		fmt.Fprintf(out, "Invalid selection %q. Enter a number between 1 and %d, or 'q' to cancel.\n", ans, len(candidates))
	}
}

func suggestPackages(ctx context.Context, query string, catalog []backend.Package, sourceFilter string) []string {
	if len(catalog) == 0 || strings.TrimSpace(query) == "" {
		return nil
	}
	idx := search.NewIndex(catalog)
	var opts search.FilterOptions
	if sourceFilter != "" {
		if isBackendID(sourceFilter) {
			opts.Backend = strings.ToLower(sourceFilter)
		} else {
			opts.Repo = strings.ToLower(sourceFilter)
		}
	}
	matches := idx.Search(ctx, query, opts)
	seen := make(map[string]bool)
	var out []string
	for _, m := range matches {
		p := catalog[m.Index]
		lbl := sourceLabel(p)
		if seen[lbl] {
			continue
		}
		seen[lbl] = true
		out = append(out, lbl)
		if len(out) >= 5 {
			break
		}
	}
	return out
}

func resolveInstalledTargets(
	rawTargets []string,
	installed []backend.Package,
	sourceFilter string,
	primaryID string,
	repos []backend.RepoInfo,
	cfg config.Config,
	interactive bool,
	in io.Reader,
	out io.Writer,
	st styler,
) ([]backend.Package, error) {
	selected := make([]backend.Package, 0, len(rawTargets))
	seen := make(map[string]bool)
	for _, raw := range rawTargets {
		pt := parseTarget(raw)
		var matches []backend.Package
		for _, p := range installed {
			if !matchesSourceFilter(p, sourceFilter) {
				continue
			}
			if ok, _ := matchesTarget(p, pt); ok {
				matches = append(matches, p)
			}
		}
		ranked := RankCandidates(matches, pt, primaryID, repos, cfg.Priorities.PreferredRepo)
		if len(ranked) == 0 {
			if sourceFilter != "" {
				return nil, fmt.Errorf("installed package %q not found in source %q", raw, sourceFilter)
			}
			return nil, fmt.Errorf("package %q is not installed", raw)
		}
		var chosen backend.Package
		if len(ranked) == 1 {
			chosen = ranked[0]
		} else if interactive {
			var err error
			chosen, err = promptCandidateChoice(raw, ranked, primaryID, repos, cfg.Priorities.PreferredRepo, in, out, st)
			if err != nil {
				return nil, err
			}
		} else {
			var list []string
			for _, c := range ranked {
				list = append(list, sourceLabel(c))
			}
			return nil, fmt.Errorf("multiple installed packages match %q (%s); specify repo/backend filter or pass -i to choose", raw, strings.Join(list, ", "))
		}
		if !seen[chosen.Key.String()] {
			seen[chosen.Key.String()] = true
			selected = append(selected, chosen)
		}
	}
	return selected, nil
}
