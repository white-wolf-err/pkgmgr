package flatpak

import (
	"context"
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/white-wolf-err/rig/internal/backend"
)

// Options configures the Flatpak PackageProvider & RepoManager.
type Options struct {
	Caps   backend.SystemCapabilities
	RunCmd func(ctx context.Context, env []string, name string, args ...string) (string, string, int, error)
}

// Provider implements backend.PackageProvider and backend.RepoManager for Flatpak.
type Provider struct {
	opts Options
}

// NewProvider initializes a Flatpak Provider.
func NewProvider(opts Options) *Provider {
	return &Provider{opts: opts}
}

func (p *Provider) runCmd(ctx context.Context, env []string, name string, args ...string) (string, string, int, error) {
	if p.opts.RunCmd != nil {
		return p.opts.RunCmd(ctx, env, name, args...)
	}
	return backend.RunLocaleCmd(ctx, env, name, args...)
}

func (p *Provider) runElevatedScopeCmd(ctx context.Context, scope string, env []string, name string, args ...string) (string, string, int, error) {
	if p.opts.RunCmd != nil {
		return p.opts.RunCmd(ctx, env, name, args...)
	}
	if needsSystemRoot(scope, p.opts.Caps) {
		return backend.RunElevatedLocaleCmd(ctx, env, name, args...)
	}
	return backend.RunLocaleCmd(ctx, env, name, args...)
}

func (p *Provider) ID() string          { return "flatpak" }
func (p *Provider) DisplayName() string { return "Flatpak" }

func (p *Provider) Available(_ context.Context) bool {
	return p.opts.Caps.HasFlatpak
}

func (p *Provider) remotePriorityMap(ctx context.Context) map[string]int {
	remotes, err := p.listRemotes(ctx)
	if err != nil {
		return nil
	}
	// Flatpak assigns higher numeric priority = preferred. Normalize to rank 0..N.
	sort.SliceStable(remotes, func(i, j int) bool {
		return remotes[i].Priority > remotes[j].Priority
	})
	out := make(map[string]int, len(remotes)*2)
	for i, r := range remotes {
		out[r.Name+":"+r.Scope] = i
		if _, exists := out[r.Name]; !exists {
			out[r.Name] = i
		}
	}
	return out
}

func (p *Provider) listRemotes(ctx context.Context) ([]remoteEntry, error) {
	out, stderr, code, err := p.runCmd(ctx, nil, "flatpak", "remotes", "--show-disabled", "--columns=name:full,title:full,url:full,options:full,priority:full")
	if err != nil && code != 0 {
		return nil, fmt.Errorf("flatpak remotes failed: %s (%w)", strings.TrimSpace(stderr), err)
	}
	return parseRemotes(out), nil
}

func (p *Provider) listRemotesSorted(ctx context.Context) ([]remoteEntry, error) {
	remotes, err := p.listRemotes(ctx)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(remotes, func(i, j int) bool {
		return remotes[i].Priority > remotes[j].Priority
	})
	return remotes, nil
}

func (p *Provider) ListAvailable(ctx context.Context) ([]backend.Package, error) {
	return p.listAvailableCore(ctx, true)
}

// ListAvailableFast returns remote Flatpak apps and installed status without
// invoking flatpak remote-ls --updates twice during progressive TUI sync.
func (p *Provider) ListAvailableFast(ctx context.Context) ([]backend.Package, error) {
	return p.listAvailableCore(ctx, false)
}

func (p *Provider) listAvailableCore(ctx context.Context, withUpdates bool) ([]backend.Package, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	prioMap := p.remotePriorityMap(ctx)
	var all []backend.Package
	for _, scope := range []string{"user", "system"} {
		out, _, code, _ := p.runCmd(ctx, nil, "flatpak", "remote-ls", "--"+scope, "--app",
			"--columns=origin:full,application:full,name:full,version:full,branch:full,description:full,download-size:full,installed-size:full")
		if code == 0 && strings.TrimSpace(out) != "" {
			all = append(all, parseRemoteLs(out, scope, prioMap)...)
		}
	}

	inst, _ := p.ListInstalled(ctx)
	instMap := make(map[string]backend.Package, len(inst)*2)
	for _, ip := range inst {
		instMap[ip.Key.String()] = ip
		instMap[ip.Key.Scope+":"+ip.Key.Name] = ip
	}
	var updByKey map[string]bool
	var updByScopeName map[string]bool
	if withUpdates {
		ups, _ := p.ListUpdates(ctx)
		updByKey = make(map[string]bool, len(ups))
		updByScopeName = make(map[string]bool)
		for _, u := range ups {
			updByKey[u.Key.String()] = true
			if u.Key.Repo == "" {
				updByScopeName[u.Key.Scope+":"+u.Key.Name] = true
			}
		}
	}
	for i := range all {
		pk := &all[i]
		if ip, ok := instMap[pk.Key.String()]; ok {
			pk.Installed = true
			pk.InstalledVersion = ip.InstalledVersion
			pk.Reason = backend.ReasonExplicit
		} else if ip, ok := instMap[pk.Key.Scope+":"+pk.Key.Name]; ok && (ip.Key.Repo == "" || ip.Key.Repo == pk.Key.Repo) {
			pk.Installed = true
			pk.InstalledVersion = ip.InstalledVersion
			pk.Reason = backend.ReasonExplicit
		}
		if pk.Installed && (updByKey[pk.Key.String()] || updByScopeName[pk.Key.Scope+":"+pk.Key.Name]) {
			pk.Upgradable = true
		}
	}
	return all, nil
}

func (p *Provider) ListInstalled(ctx context.Context) ([]backend.Package, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	out, _, code, _ := p.runCmd(ctx, nil, "flatpak", "list", "--app",
		"--columns=origin:full,application:full,name:full,version:full,branch:full,installation:full,size:full,description:full")
	if code != 0 || strings.TrimSpace(out) == "" {
		return nil, nil
	}
	return parseInstalledList(out), nil
}

func (p *Provider) ListUpdates(ctx context.Context) ([]backend.UpdateItem, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	inst, _ := p.ListInstalled(ctx)
	instVer := make(map[string]string, len(inst)*2)
	for _, ip := range inst {
		instVer[ip.Key.String()] = ip.Version
		instVer[ip.Key.Scope+":"+ip.Key.Name] = ip.Version
	}

	var updates []backend.UpdateItem
	for _, scope := range []string{"user", "system"} {
		out, _, code, _ := p.runCmd(ctx, nil, "flatpak", "remote-ls", "--updates", "--app", "--"+scope,
			"--columns=origin:full,application:full,name:full,version:full,branch:full")
		if code == 0 && strings.TrimSpace(out) != "" {
			updates = append(updates, parseUpdateList(out, scope, instVer)...)
		}
	}
	return updates, nil
}

func (p *Provider) Inspect(ctx context.Context, key backend.PkgKey) (backend.Package, error) {
	base := backend.Package{Key: key}
	scopeFlag := "--user"
	if key.Scope == "system" {
		scopeFlag = "--system"
	}
	if key.Repo != "" {
		out, _, code, _ := p.runCmd(ctx, nil, "flatpak", "remote-info", scopeFlag, key.Repo, key.Name)
		if code != 0 || strings.TrimSpace(out) == "" {
			out, _, code, _ = p.runCmd(ctx, nil, "flatpak", "remote-info", key.Repo, key.Name)
		}
		if code == 0 && strings.TrimSpace(out) != "" {
			base = parseInfo(out, base)
		}
	}
	iOut, _, iCode, _ := p.runCmd(ctx, nil, "flatpak", "info", scopeFlag, key.Name)
	if iCode != 0 || strings.TrimSpace(iOut) == "" {
		iOut, _, iCode, _ = p.runCmd(ctx, nil, "flatpak", "info", key.Name)
	}
	if iCode == 0 && strings.TrimSpace(iOut) != "" {
		base.Installed = true
		base = parseInfo(iOut, base)
	}
	if !base.DetailLoaded {
		return base, fmt.Errorf("no Flatpak metadata found for %s", key.Name)
	}
	return base, nil
}

func (p *Provider) DryRun(ctx context.Context, actions []backend.TxAction, _ bool) (backend.DryRunResult, error) {
	var res backend.DryRunResult
	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall, backend.OpUpgrade:
			full, err := p.Inspect(ctx, a.Pkg.Key)
			if err != nil {
				full = a.Pkg
			}
			res.Items = append(res.Items, backend.DryRunItem{
				Key:       a.Pkg.Key,
				Version:   full.Version,
				SizeBytes: full.DownloadSize,
				Action:    a.Op.String(),
			})
			res.NetDownloadBytes += full.DownloadSize
			if len(full.DependsOn) > 0 {
				res.Warnings = append(res.Warnings, fmt.Sprintf("flatpak %s uses runtime %s", a.Pkg.Key.Name, strings.Join(full.DependsOn, ", ")))
			}
		case backend.OpRemove:
			res.Items = append(res.Items, backend.DryRunItem{
				Key:       a.Pkg.Key,
				Version:   a.Pkg.Version,
				SizeBytes: a.Pkg.InstalledSize,
				Action:    "remove",
			})
			res.NetInstalledDeltaBytes -= a.Pkg.InstalledSize
		case backend.OpSystemUpgrade:
			ups, _ := p.ListUpdates(ctx)
			for _, u := range ups {
				res.Items = append(res.Items, backend.DryRunItem{
					Key:     u.Key,
					Version: u.CurrentVersion + " -> " + u.NewVersion,
					Action:  "flatpak-upgrade",
				})
			}
		}
	}
	return res, nil
}

func needsSystemRoot(scope string, caps backend.SystemCapabilities) bool {
	return scope == "system" && os.Geteuid() != 0 && !caps.DBusAvailable
}

func (p *Provider) BuildTx(actions []backend.TxAction, interactive bool, _ bool) ([]backend.CommandSpec, error) {
	var cmds []backend.CommandSpec
	for _, a := range actions {
		scope := a.Pkg.Key.Scope
		if scope != "system" && scope != "user" {
			scope = "user"
		}
		scopeFlag := "--" + scope
		switch a.Op {
		case backend.OpInstall:
			args := []string{"install", scopeFlag}
			if !interactive {
				args = append(args, "--noninteractive", "-y")
			}
			if a.Pkg.Key.Repo != "" {
				args = append(args, a.Pkg.Key.Repo)
			}
			args = append(args, a.Pkg.Key.Name)
			cmds = append(cmds, backend.CommandSpec{
				Name:        "flatpak",
				Args:        args,
				NeedsRoot:   needsSystemRoot(scope, p.opts.Caps),
				Description: "Install Flatpak " + a.Pkg.Key.Name,
				AllowCancel: true,
			})
		case backend.OpUpgrade:
			args := []string{"update", scopeFlag}
			if !interactive {
				args = append(args, "--noninteractive", "-y")
			}
			args = append(args, a.Pkg.Key.Name)
			cmds = append(cmds, backend.CommandSpec{
				Name:        "flatpak",
				Args:        args,
				NeedsRoot:   needsSystemRoot(scope, p.opts.Caps),
				Description: "Update Flatpak " + a.Pkg.Key.Name,
				AllowCancel: true,
			})
		case backend.OpRemove:
			args := []string{"uninstall", scopeFlag}
			if !interactive {
				args = append(args, "--noninteractive", "-y")
			}
			if strings.Contains(a.RemoveFlags, "n") {
				args = append(args, "--delete-data")
			}
			args = append(args, a.Pkg.Key.Name)
			cmds = append(cmds, backend.CommandSpec{
				Name:        "flatpak",
				Args:        args,
				NeedsRoot:   needsSystemRoot(scope, p.opts.Caps),
				Description: "Remove Flatpak " + a.Pkg.Key.Name,
				AllowCancel: true,
			})
		case backend.OpSystemUpgrade:
			upSpecs, err := p.BuildSystemUpgrade(interactive)
			if err != nil {
				return nil, err
			}
			cmds = append(cmds, upSpecs...)
		}
	}
	return cmds, nil
}

func (p *Provider) BuildSystemUpgrade(interactive bool) ([]backend.CommandSpec, error) {
	args := []string{"update"}
	if !interactive {
		args = append(args, "--noninteractive", "-y")
	}
	return []backend.CommandSpec{{
		Name:        "flatpak",
		Args:        args,
		Description: "Update all Flatpak apps & runtimes",
		AllowCancel: true,
	}}, nil
}

func (p *Provider) BuildCleanupOrphans(_ []string, interactive bool) ([]backend.CommandSpec, error) {
	ctx := context.Background()
	hasScopeRefs := func(scope string) bool {
		out, _, code, _ := p.runCmd(ctx, nil, "flatpak", "list", "--"+scope, "--columns=application:full")
		return code == 0 && strings.TrimSpace(out) != ""
	}
	hasUser := hasScopeRefs("user")
	hasSystem := hasScopeRefs("system")

	addScope := func(scope, scopeFlag, desc string) backend.CommandSpec {
		args := []string{"uninstall", "--unused"}
		if scopeFlag != "" {
			args = append(args, scopeFlag)
		}
		if !interactive {
			args = append(args, "--noninteractive", "-y")
		}
		return backend.CommandSpec{
			Name:        "flatpak",
			Args:        args,
			NeedsRoot:   needsSystemRoot(scope, p.opts.Caps),
			Description: desc,
			AllowCancel: true,
		}
	}
	var specs []backend.CommandSpec
	if hasUser {
		specs = append(specs, addScope("user", "--user", "Remove unused user Flatpak runtimes"))
	}
	if hasSystem {
		specs = append(specs, addScope("system", "--system", "Remove unused system Flatpak runtimes"))
	}
	if len(specs) == 0 {
		return nil, fmt.Errorf("no installed Flatpak apps or runtimes to clean")
	}
	return specs, nil
}

func (p *Provider) BuildCleanupCache(interactive bool) ([]backend.CommandSpec, error) {
	return p.BuildCleanupOrphans(nil, interactive)
}

func (p *Provider) BuildCleanupCacheMode(_ backend.CacheCleanMode, interactive bool) ([]backend.CommandSpec, error) {
	return p.BuildCleanupOrphans(nil, interactive)
}

func (p *Provider) ProtectedPackages(context.Context) (map[string]string, error) {
	return nil, nil
}

func (p *Provider) listRemoteAppCounts(ctx context.Context) map[string]int {
	counts := make(map[string]int)
	for _, scope := range []string{"user", "system"} {
		out, _, code, _ := p.runCmd(ctx, nil, "flatpak", "remote-ls", "--"+scope, "--app", "--columns=origin:full")
		if code != 0 || strings.TrimSpace(out) == "" {
			continue
		}
		for _, line := range strings.Split(out, "\n") {
			origin := strings.TrimSpace(line)
			if origin != "" {
				counts[origin+":"+scope]++
			}
		}
	}
	return counts
}

// ListRepos returns configured Flatpak remotes ordered highest priority first.
func (p *Provider) ListRepos(ctx context.Context) ([]backend.RepoInfo, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	remotes, err := p.listRemotesSorted(ctx)
	if err != nil {
		return nil, err
	}
	counts := p.listRemoteAppCounts(ctx)

	out := make([]backend.RepoInfo, 0, len(remotes))
	for i, r := range remotes {
		detail := r.URL
		if r.Title != "" && r.Title != r.Name {
			detail = r.Title + " · " + detail
		}
		if r.Disabled {
			detail += " [disabled]"
		}
		out = append(out, backend.RepoInfo{
			ID:           r.Name + " (" + r.Scope + ")",
			Backend:      "flatpak",
			Source:       "flatpak remote (" + r.Scope + ")",
			Detail:       fmt.Sprintf("prio=%d · %s", r.Priority, detail),
			Priority:     i + 1,
			Enabled:      !r.Disabled,
			PackageCount: counts[r.Name+":"+r.Scope],
		})
	}
	return out, nil
}

func splitFlatpakRepoID(id string) (name, scope string) {
	if strings.HasSuffix(id, " (user)") {
		return strings.TrimSuffix(id, " (user)"), "user"
	}
	if strings.HasSuffix(id, " (system)") {
		return strings.TrimSuffix(id, " (system)"), "system"
	}
	return id, "user"
}

func (p *Provider) PreviewReorder(ctx context.Context, orderedIDs []string) (backend.RepoChangeDiff, error) {
	remotes, err := p.listRemotesSorted(ctx)
	if err != nil {
		return backend.RepoChangeDiff{}, err
	}
	oldOrder := make([]string, 0, len(remotes))
	beforeLines := make([]string, 0, len(remotes))
	for _, r := range remotes {
		oldOrder = append(oldOrder, r.Name+" ("+r.Scope+")")
		beforeLines = append(beforeLines, fmt.Sprintf("%s (%s): prio=%d", r.Name, r.Scope, r.Priority))
	}
	afterLines := make([]string, 0, len(orderedIDs))
	if slices.Equal(oldOrder, orderedIDs) {
		afterLines = append(afterLines, beforeLines...)
	} else {
		n := len(orderedIDs)
		for i, id := range orderedIDs {
			name, scope := splitFlatpakRepoID(id)
			prio := max(1, (n-i)*10)
			afterLines = append(afterLines, fmt.Sprintf("%s (%s): prio=%d", name, scope, prio))
		}
	}
	before := strings.Join(beforeLines, "\n") + "\n"
	after := strings.Join(afterLines, "\n") + "\n"
	return backend.RepoChangeDiff{
		TargetPath:  "flatpak-remotes",
		UnifiedDiff: backend.BuildUnifiedDiff("flatpak remotes", before, after),
		Validated:   true,
		OldOrder:    oldOrder,
		NewOrder:    append([]string(nil), orderedIDs...),
		NewContent:  []byte(after),
	}, nil
}

func (p *Provider) ApplyReorder(ctx context.Context, diff backend.RepoChangeDiff) error {
	if len(diff.NewOrder) == 0 || (len(diff.OldOrder) > 0 && slices.Equal(diff.OldOrder, diff.NewOrder)) {
		return nil
	}
	n := len(diff.NewOrder)
	for i, id := range diff.NewOrder {
		name, scope := splitFlatpakRepoID(id)
		prio := max(1, (n-i)*10)
		_, stderr, code, err := p.runElevatedScopeCmd(ctx, scope, nil, "flatpak", "remote-modify", "--"+scope, "--prio="+strconv.Itoa(prio), name)
		if err != nil || code != 0 {
			return fmt.Errorf("flatpak remote-modify %s failed: %s", name, strings.TrimSpace(stderr))
		}
	}
	return nil
}

func (p *Provider) ListBackups(context.Context) ([]backend.BackupEntry, error) {
	return nil, nil
}

func (p *Provider) RollbackBackup(context.Context, string) error {
	return fmt.Errorf("flatpak remote priorities are modified via remote-modify; no file backups apply")
}
