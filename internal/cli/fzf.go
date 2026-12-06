package cli

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/term"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/search"
)

// FzfCandidate describes a single selectable package row presented to fzf or
// the built-in fallback selector.
type FzfCandidate struct {
	Target string
	Line   string
	Pkg    backend.Package
}

// FzfPickConfig configures interactive multi-package selection.
type FzfPickConfig struct {
	Title      string
	Prompt     string
	Query      string
	Multi      bool
	PreviewCmd string
	Items      []FzfCandidate
	In         io.Reader
	Out        io.Writer
	Err        io.Writer
}

func isInteractiveTTY(in io.Reader, out io.Writer) bool {
	inFile, inOK := in.(*os.File)
	outFile, outOK := out.(*os.File)
	if !inOK || !outOK {
		return false
	}
	return term.IsTerminal(inFile.Fd()) && term.IsTerminal(outFile.Fd())
}

func qualifiedFzfTarget(p backend.Package) string {
	repo := stripRepoScope(p.Key.Repo)
	if repo != "" && !strings.EqualFold(repo, p.Key.Backend) {
		return repo + "/" + p.Key.Name
	}
	if p.Key.Backend != "" && p.Key.Backend != "pacman" && p.Key.Backend != "apt" &&
		p.Key.Backend != "dnf" && p.Key.Backend != "zypper" && p.Key.Backend != "apk" {
		return p.Key.Backend + "/" + p.Key.Name
	}
	return p.Key.Name
}

func buildFzfCandidates(pkgs []backend.Package, primaryID string, repos []backend.RepoInfo, preferredRepo string) []FzfCandidate {
	sorted := make([]backend.Package, len(pkgs))
	copy(sorted, pkgs)

	repoOrder := make(map[string]int, len(repos))
	for i, r := range repos {
		id := strings.ToLower(stripRepoScope(r.ID))
		if id != "" {
			if _, ok := repoOrder[id]; !ok {
				repoOrder[id] = i + 1
			}
		}
	}
	pref := strings.ToLower(strings.TrimSpace(preferredRepo))
	if pref == "auto" {
		pref = ""
	}

	sort.SliceStable(sorted, func(i, j int) bool {
		pi, pj := sorted[i], sorted[j]
		li := layerRank(pi.Key.Backend, primaryID)
		lj := layerRank(pj.Key.Backend, primaryID)
		if li != lj {
			return li < lj
		}
		ri := fzfRepoOrder(pi, repoOrder, pref)
		rj := fzfRepoOrder(pj, repoOrder, pref)
		if ri != rj {
			return ri < rj
		}
		if pi.Key.Name != pj.Key.Name {
			return pi.Key.Name < pj.Key.Name
		}
		if pi.Key.Backend == "flatpak" && pj.Key.Backend == "flatpak" && pi.Key.Scope != pj.Key.Scope {
			if pi.Key.Scope == "user" {
				return true
			}
			if pj.Key.Scope == "user" {
				return false
			}
		}
		return pi.Key.String() < pj.Key.String()
	})

	out := make([]FzfCandidate, 0, len(sorted))
	seen := make(map[string]struct{}, len(sorted))
	for _, p := range sorted {
		if p.Key.Name == "" {
			continue
		}
		target := qualifiedFzfTarget(p)
		if _, dup := seen[target]; dup {
			continue
		}
		seen[target] = struct{}{}

		repoTag := stripRepoScope(p.Key.Repo)
		if repoTag == "" {
			repoTag = p.Key.Backend
		}
		stateTag := ""
		if p.Upgradable {
			stateTag = " [update]"
		} else if p.Installed {
			stateTag = " [installed]"
		}
		desc := sanitizeOneLine(p.Description)
		meta := fmt.Sprintf("[%s] %s%s", repoTag, p.Version, stateTag)
		if desc != "" {
			meta += " - " + desc
		}
		out = append(out, FzfCandidate{
			Target: target,
			Line:   target + "\t" + meta,
			Pkg:    p,
		})
	}
	return out
}

func fzfRepoOrder(p backend.Package, repoOrder map[string]int, pref string) int {
	repoLower := strings.ToLower(stripRepoScope(p.Key.Repo))
	if pref != "" && (repoLower == pref || strings.EqualFold(p.Key.Backend, pref)) {
		return 0
	}
	if ord, ok := repoOrder[repoLower]; ok {
		return ord
	}
	if p.RepoPriority > 0 {
		return p.RepoPriority + 10
	}
	return 1000
}

func resolvePreviewCommand(lookPath func(string) (string, error), configPath string, allowRoot bool) string {
	cmdBin := "rig"
	if exe, err := os.Executable(); err == nil && exe != "" {
		base := filepath.Base(exe)
		if !strings.HasSuffix(base, ".test") {
			if lp, lErr := lookPath("rig"); lErr != nil || lp != exe {
				cmdBin = shellQuoteArg(exe)
			}
		}
	}
	preview := cmdBin + " info {1}"
	if allowRoot || os.Geteuid() == 0 {
		preview += " --allow-root"
	}
	if strings.TrimSpace(configPath) != "" {
		preview += " --config " + shellQuoteArg(configPath)
	}
	return preview
}

func shellQuoteArg(s string) string {
	if s == "" {
		return "''"
	}
	if !strings.ContainsAny(s, " \t\n'\"\\$`!*?()[]{}|&;<>") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func runFzfPicker(ctx context.Context, cfg FzfPickConfig) ([]string, error) {
	if len(cfg.Items) == 0 {
		return nil, fmt.Errorf("no packages available to select")
	}

	var input strings.Builder
	for _, it := range cfg.Items {
		input.WriteString(it.Line)
		input.WriteByte('\n')
	}

	prompt := cfg.Prompt
	if prompt == "" {
		prompt = "rig> "
	}
	header := cfg.Title
	if header == "" {
		header = "Tab: multi-select · Enter: confirm · Esc: cancel"
	} else {
		header += " (Tab: multi-select · Enter: confirm · Esc: cancel)"
	}

	args := []string{
		"--delimiter=\t",
		"--nth=1,2",
		"--tiebreak=begin,length",
		"--height=80%",
		"--layout=reverse",
		"--border",
		"--prompt=" + prompt,
		"--header=" + header,
	}
	if cfg.Multi {
		args = append(args, "--multi")
	}
	if cfg.PreviewCmd != "" {
		args = append(args, "--preview", cfg.PreviewCmd, "--preview-window=right:55%:wrap")
	}
	if cfg.Query != "" {
		args = append(args, "--query", cfg.Query)
	}
	if os.Getenv("NO_COLOR") != "" {
		args = append(args, "--color=bw")
	}

	cmd := exec.CommandContext(ctx, "fzf", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	cmd.Stdin = strings.NewReader(input.String())
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if cfg.Err != nil {
		cmd.Stderr = cfg.Err
	} else {
		cmd.Stderr = os.Stderr
	}

	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && (exitErr.ExitCode() == 1 || exitErr.ExitCode() == 130) {
			return nil, fmt.Errorf("cancelled")
		}
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, fmt.Errorf("cancelled")
		}
		return nil, fmt.Errorf("fzf selection failed: %w", err)
	}

	var chosen []string
	seen := make(map[string]struct{})
	for _, line := range strings.Split(stdout.String(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		target, _, _ := strings.Cut(line, "\t")
		target = strings.TrimSpace(target)
		if target == "" {
			continue
		}
		if _, dup := seen[target]; !dup {
			seen[target] = struct{}{}
			chosen = append(chosen, target)
		}
	}
	if len(chosen) == 0 {
		return nil, fmt.Errorf("cancelled")
	}
	return chosen, nil
}

func pickPackagesInteractive(
	ctx context.Context,
	title string,
	prompt string,
	initialQuery string,
	pkgs []backend.Package,
	primaryID string,
	repos []backend.RepoInfo,
	opts Options,
	env Env,
	st styler,
) ([]string, error) {
	items := buildFzfCandidates(pkgs, primaryID, repos, env.Config.Priorities.PreferredRepo)
	if len(items) == 0 {
		return nil, fmt.Errorf("no matching packages found to select")
	}

	hooks := resolveRunnerHooks(env.Hooks)
	cfg := FzfPickConfig{
		Title:      title,
		Prompt:     prompt,
		Query:      initialQuery,
		Multi:      true,
		PreviewCmd: resolvePreviewCommand(hooks.LookPath, opts.ConfigPath, opts.AllowRoot),
		Items:      items,
		In:         env.In,
		Out:        env.Out,
		Err:        env.Err,
	}

	// Allow unit tests to inject PickWithFzf directly without requiring a real PTY.
	if env.Hooks.PickWithFzf != nil {
		return env.Hooks.PickWithFzf(ctx, cfg)
	}

	tty := hooks.IsTTY(env.In, env.Out)
	if !tty {
		return nil, fmt.Errorf("interactive package picker requires a terminal (specify package names explicitly or pass -i in a TTY)")
	}

	if _, err := hooks.LookPath("fzf"); err == nil {
		return hooks.PickWithFzf(ctx, cfg)
	}

	// Graceful interactive numbered fallback when fzf is not installed on PATH.
	return pickPackagesFallback(ctx, cfg, pkgs, st)
}

func pickPackagesFallback(ctx context.Context, cfg FzfPickConfig, pkgs []backend.Package, st styler) ([]string, error) {
	if cfg.In == nil || cfg.Out == nil {
		return nil, fmt.Errorf("fzf not found on PATH and no interactive reader available")
	}
	fmt.Fprintf(cfg.Out, "%s\n", st.render(st.sec, cfg.Title+" (fzf not found; numbered picker)"))

	reader := bufio.NewReader(cfg.In)
	query := strings.TrimSpace(cfg.Query)
	if query == "" {
		fmt.Fprintf(cfg.Out, "Filter query (Enter for top matches, 'q' cancel): ")
		line, err := reader.ReadString('\n')
		if err != nil && len(strings.TrimSpace(line)) == 0 {
			return nil, fmt.Errorf("cancelled")
		}
		query = strings.TrimSpace(line)
		if strings.EqualFold(query, "q") || strings.EqualFold(query, "cancel") {
			return nil, fmt.Errorf("cancelled")
		}
	}

	var matched []FzfCandidate
	if query == "" {
		limit := min(20, len(cfg.Items))
		matched = cfg.Items[:limit]
	} else {
		idx := search.NewIndex(pkgs)
		res := idx.Search(ctx, query, search.FilterOptions{})
		seen := make(map[string]struct{})
		for _, m := range res {
			p := pkgs[m.Index]
			t := qualifiedFzfTarget(p)
			if _, dup := seen[t]; dup {
				continue
			}
			seen[t] = struct{}{}
			for _, c := range cfg.Items {
				if c.Target == t {
					matched = append(matched, c)
					break
				}
			}
			if len(matched) >= 20 {
				break
			}
		}
	}

	if len(matched) == 0 {
		return nil, fmt.Errorf("no packages matched %q", query)
	}

	for i, c := range matched {
		_, meta, _ := strings.Cut(c.Line, "\t")
		fmt.Fprintf(cfg.Out, "  %s %-30s %s\n",
			st.render(st.arg, fmt.Sprintf("[%d]", i+1)),
			truncateCell(c.Target, 30),
			truncateCell(meta, 60),
		)
	}

	for {
		fmt.Fprintf(cfg.Out, "Select package #(s) [1-%d, comma/space separated, 'q' cancel]: ", len(matched))
		line, err := reader.ReadString('\n')
		if err != nil && len(strings.TrimSpace(line)) == 0 {
			return nil, fmt.Errorf("cancelled")
		}
		ans := strings.TrimSpace(line)
		if ans == "" {
			continue
		}
		if strings.EqualFold(ans, "q") || strings.EqualFold(ans, "quit") || strings.EqualFold(ans, "cancel") {
			return nil, fmt.Errorf("cancelled")
		}
		fields := strings.FieldsFunc(ans, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t'
		})
		var chosen []string
		seen := make(map[string]struct{})
		valid := len(fields) > 0
		for _, f := range fields {
			n, convErr := strconv.Atoi(f)
			if convErr != nil || n < 1 || n > len(matched) {
				valid = false
				break
			}
			t := matched[n-1].Target
			if _, dup := seen[t]; !dup {
				seen[t] = struct{}{}
				chosen = append(chosen, t)
			}
		}
		if valid && len(chosen) > 0 {
			return chosen, nil
		}
		fmt.Fprintf(cfg.Out, "Invalid selection %q. Enter numbers between 1 and %d, or 'q' to cancel.\n", ans, len(matched))
	}
}
