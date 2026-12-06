package aur

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

const (
	defaultMetaURL    = "https://aur.archlinux.org/packages-meta-ext-v1.json.gz"
	defaultRPCBaseURL = "https://aur.archlinux.org/rpc/v5"
	defaultMetaTTL    = 6 * time.Hour
)

// Options configures the AUR PackageProvider.
type Options struct {
	CacheDir           string
	MetaURL            string
	RPCBaseURL         string
	MetaTTL            time.Duration
	ConfPath           string
	Caps               backend.SystemCapabilities
	HelperPref         string // "auto" | "paru" | "yay" | "off"
	HTTPClient         *http.Client
	AllowWithoutHelper bool
	GetEUID            func() int
}

// Provider implements backend.PackageProvider for the Arch User Repository (AUR).
type Provider struct {
	opts       Options
	mu         sync.RWMutex
	helperPref string
	metaByName map[string]MetaEntry
	aurNames   map[string]struct{}
}

// NewProvider initializes an AUR Provider with safe defaults.
func NewProvider(opts Options) *Provider {
	if opts.MetaURL == "" {
		opts.MetaURL = defaultMetaURL
	}
	if opts.RPCBaseURL == "" {
		opts.RPCBaseURL = defaultRPCBaseURL
	}
	if opts.MetaTTL <= 0 {
		opts.MetaTTL = defaultMetaTTL
	}
	if opts.ConfPath == "" {
		opts.ConfPath = "/etc/pacman.conf"
	}
	if opts.HelperPref == "" {
		opts.HelperPref = "auto"
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 20 * time.Second}
	}
	if opts.GetEUID == nil {
		opts.GetEUID = os.Geteuid
	}
	return &Provider{
		opts:       opts,
		helperPref: opts.HelperPref,
		metaByName: make(map[string]MetaEntry),
		aurNames:   make(map[string]struct{}),
	}
}

func (p *Provider) isRoot() bool {
	return p.opts.GetEUID() == 0
}

func (p *Provider) ID() string          { return "aur" }
func (p *Provider) DisplayName() string { return "AUR" }

// SetHelperPref updates the preferred AUR helper mode at runtime.
func (p *Provider) SetHelperPref(pref string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if pref == "" {
		pref = "auto"
	}
	p.helperPref = pref
}

// HelperBinary resolves the active AUR helper binary ("yay" or "paru"), or "" if disabled/unavailable.
func (p *Provider) HelperBinary() string {
	p.mu.RLock()
	pref := p.helperPref
	p.mu.RUnlock()

	switch pref {
	case "off":
		return ""
	case "paru":
		if p.opts.Caps.HasParu {
			return "paru"
		}
		if p.opts.Caps.HasYay {
			return "yay"
		}
		return ""
	case "yay":
		if p.opts.Caps.HasYay {
			return "yay"
		}
		if p.opts.Caps.HasParu {
			return "paru"
		}
		return ""
	default: // auto: prefer yay when present (matches Omarchy/Arch baseline), else paru
		if p.opts.Caps.HasYay {
			return "yay"
		}
		if p.opts.Caps.HasParu {
			return "paru"
		}
		return ""
	}
}

func (p *Provider) Available(_ context.Context) bool {
	if !p.opts.Caps.IsArchBased() {
		return false
	}
	if p.opts.AllowWithoutHelper {
		return p.opts.Caps.HasPacman
	}
	return p.opts.Caps.HasPacman && p.HelperBinary() != ""
}

// HasCachedMeta reports whether aur-meta.json.gz already exists locally on disk.
func (p *Provider) HasCachedMeta() bool {
	path := p.metaCachePath()
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.Size() > 0
}

// HasPackage reports whether pkgName is a known AUR package from the cached/loaded index.
func (p *Provider) HasPackage(pkgName string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	_, ok := p.aurNames[pkgName]
	return ok
}

func (p *Provider) runCmd(ctx context.Context, name string, args ...string) (string, string, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C", "LANG=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	exitCode := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		} else {
			exitCode = -1
		}
	}
	return stdout.String(), stderr.String(), exitCode, err
}

func (p *Provider) pacmanConfArgs(args ...string) []string {
	if p.opts.ConfPath != "" && p.opts.ConfPath != "/etc/pacman.conf" {
		return append([]string{"--config", p.opts.ConfPath}, args...)
	}
	return args
}

func (p *Provider) metaCachePath() string {
	if p.opts.CacheDir == "" {
		return ""
	}
	return filepath.Join(p.opts.CacheDir, "aur-meta.json.gz")
}

func (p *Provider) etagPath() string {
	if p.opts.CacheDir == "" {
		return ""
	}
	return filepath.Join(p.opts.CacheDir, "aur-meta.etag")
}

func (p *Provider) loadMetaEntries(ctx context.Context) ([]MetaEntry, error) {
	cachePath := p.metaCachePath()
	if cachePath != "" {
		if st, err := os.Stat(cachePath); err == nil && time.Since(st.ModTime()) < p.opts.MetaTTL {
			if entries, err := readMetaFile(cachePath); err == nil && len(entries) > 0 {
				return entries, nil
			}
		}
	}

	if err := p.refreshMetaFile(ctx, cachePath); err == nil && cachePath != "" {
		if entries, err := readMetaFile(cachePath); err == nil && len(entries) > 0 {
			return entries, nil
		}
	} else if cachePath == "" {
		// No cache dir configured: stream directly from HTTP endpoint.
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, p.opts.MetaURL, nil)
		if reqErr == nil {
			resp, respErr := p.opts.HTTPClient.Do(req)
			if respErr == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return parseMetaGzip(resp.Body)
				}
			}
		}
	}

	// Graceful offline fallback to stale on-disk aur-meta.json.gz if present.
	if cachePath != "" {
		if entries, err := readMetaFile(cachePath); err == nil && len(entries) > 0 {
			return entries, nil
		}
	}
	return nil, fmt.Errorf("unable to fetch aur metadata")
}

func readMetaFile(path string) ([]MetaEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseMetaGzip(f)
}

func (p *Provider) refreshMetaFile(ctx context.Context, cachePath string) error {
	if cachePath == "" {
		return fmt.Errorf("cache dir not set")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.opts.MetaURL, nil)
	if err != nil {
		return err
	}
	etagFile := p.etagPath()
	if etagFile != "" {
		if raw, err := os.ReadFile(etagFile); err == nil {
			if et := strings.TrimSpace(string(raw)); et != "" {
				req.Header.Set("If-None-Match", et)
			}
		}
	}

	resp, err := p.opts.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		now := time.Now()
		_ = os.Chtimes(cachePath, now, now)
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("aur meta HTTP %d", resp.StatusCode)
	}

	if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(cachePath), ".aur-meta-*.json.gz.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := io.Copy(tmp, resp.Body); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, cachePath); err != nil {
		return err
	}
	cleanup = false

	if etagFile != "" {
		if et := strings.TrimSpace(resp.Header.Get("ETag")); et != "" {
			_ = os.WriteFile(etagFile, []byte(et), 0o600)
		}
	}
	return nil
}

// ListAvailable loads AUR catalog entries from packages-meta-ext-v1.json.gz (with
// `<helper> -Sl aur` fallback) and reconciles installed/update status against pacman -Qm.
func (p *Provider) ListAvailable(ctx context.Context) ([]backend.Package, error) {
	return p.listAvailableCore(ctx, true)
}

// ListAvailableFast loads AUR catalog entries and local foreign installed state without
// re-running `<helper> -Qua` when updates are fetched concurrently elsewhere.
func (p *Provider) ListAvailableFast(ctx context.Context) ([]backend.Package, error) {
	return p.listAvailableCore(ctx, false)
}

func (p *Provider) listAvailableCore(ctx context.Context, withUpdates bool) ([]backend.Package, error) {
	if !p.Available(ctx) {
		return nil, nil
	}

	var pkgs []backend.Package
	entries, metaErr := p.loadMetaEntries(ctx)
	if metaErr == nil && len(entries) > 0 {
		byName := make(map[string]MetaEntry, len(entries))
		names := make(map[string]struct{}, len(entries))
		pkgs = make([]backend.Package, 0, len(entries))
		for _, e := range entries {
			byName[e.Name] = e
			names[e.Name] = struct{}{}
			pkgs = append(pkgs, metaEntryToCatalogPackage(e))
		}
		p.mu.Lock()
		p.metaByName = byName
		p.aurNames = names
		p.mu.Unlock()
	} else if helper := p.HelperBinary(); helper != "" {
		out, stderr, code, err := p.runCmd(ctx, helper, "-Sl", "aur", "--color", "never")
		if err != nil && code != 0 {
			return nil, fmt.Errorf("%s -Sl aur failed: %s (%w)", helper, strings.TrimSpace(stderr), err)
		}
		pkgs = parseHelperSl(out)
		names := make(map[string]struct{}, len(pkgs))
		for _, pk := range pkgs {
			names[pk.Key.Name] = struct{}{}
		}
		p.mu.Lock()
		p.aurNames = names
		p.mu.Unlock()
	} else {
		return nil, metaErr
	}

	foreignOut, _, _, _ := p.runCmd(ctx, "pacman", p.pacmanConfArgs("-Qm")...)
	foreign := parseForeignQ(foreignOut)
	explicitOut, _, _, _ := p.runCmd(ctx, "pacman", p.pacmanConfArgs("-Qeq")...)
	explicitSet := parseNameSet(explicitOut)
	depOut, _, _, _ := p.runCmd(ctx, "pacman", p.pacmanConfArgs("-Qdq")...)
	depSet := parseNameSet(depOut)

	var updateSet map[string]bool
	if withUpdates {
		updates, _ := p.ListUpdates(ctx)
		updateSet = make(map[string]bool, len(updates))
		for _, u := range updates {
			updateSet[u.Key.Name] = true
		}
	}

	for i := range pkgs {
		name := pkgs[i].Key.Name
		if instVer, ok := foreign[name]; ok {
			pkgs[i].Installed = true
			pkgs[i].Foreign = true
			pkgs[i].InstalledVersion = instVer
			if _, isExp := explicitSet[name]; isExp {
				pkgs[i].Reason = backend.ReasonExplicit
			} else if _, isDep := depSet[name]; isDep {
				pkgs[i].Reason = backend.ReasonDependency
			}
			if len(updateSet) > 0 && updateSet[name] {
				pkgs[i].Upgradable = true
			}
		}
	}
	return pkgs, nil
}

// ListInstalled returns installed foreign packages that belong to AUR.
func (p *Provider) ListInstalled(ctx context.Context) ([]backend.Package, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	foreignOut, _, code, _ := p.runCmd(ctx, "pacman", p.pacmanConfArgs("-Qm")...)
	if code != 0 || strings.TrimSpace(foreignOut) == "" {
		return nil, nil
	}
	foreign := parseForeignQ(foreignOut)
	var pkgs []backend.Package
	p.mu.RLock()
	for name, ver := range foreign {
		if e, ok := p.metaByName[name]; ok {
			pk := metaEntryToCatalogPackage(e)
			pk.Installed = true
			pk.Foreign = true
			pk.InstalledVersion = ver
			pkgs = append(pkgs, pk)
		} else if _, ok := p.aurNames[name]; ok {
			pkgs = append(pkgs, backend.Package{
				Key:              backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: name},
				Version:          ver,
				InstalledVersion: ver,
				Installed:        true,
				Foreign:          true,
				AURURL:           aurPageURL("", name),
				RepoPriority:     1000,
			})
		}
	}
	p.mu.RUnlock()
	return pkgs, nil
}

// ListUpdates queries pending AUR upgrades using `<helper> -Qua` (falling back
// to comparing `pacman -Qm` versions against `vercmp` when metadata is cached).
func (p *Provider) ListUpdates(ctx context.Context) ([]backend.UpdateItem, error) {
	if !p.Available(ctx) {
		return nil, nil
	}

	var updates []backend.UpdateItem
	if helper := p.HelperBinary(); helper != "" {
		out, _, code, _ := p.runCmd(ctx, helper, "-Qua", "--color", "never")
		if code == 0 && strings.TrimSpace(out) != "" {
			updates = parseHelperUpdates(out)
		}
	} else {
		foreignOut, _, code, _ := p.runCmd(ctx, "pacman", p.pacmanConfArgs("-Qm")...)
		if code == 0 {
			foreign := parseForeignQ(foreignOut)
			p.mu.RLock()
			for name, curVer := range foreign {
				if e, ok := p.metaByName[name]; ok && e.Version != "" && e.Version != curVer {
					cmpOut, _, cmpCode, _ := p.runCmd(ctx, "vercmp", e.Version, curVer)
					if cmpCode == 0 && strings.TrimSpace(cmpOut) == "1" {
						updates = append(updates, backend.UpdateItem{
							Key:            backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: name},
							CurrentVersion: curVer,
							NewVersion:     e.Version,
							Description:    e.Description,
						})
					}
				}
			}
			p.mu.RUnlock()
		}
	}

	p.mu.RLock()
	for i := range updates {
		if e, ok := p.metaByName[updates[i].Key.Name]; ok && updates[i].Description == "" {
			updates[i].Description = e.Description
		}
	}
	p.mu.RUnlock()

	sort.Slice(updates, func(i, j int) bool {
		return strings.ToLower(updates[i].Key.Name) < strings.ToLower(updates[j].Key.Name)
	})
	return updates, nil
}

// Inspect returns rich AUR metadata (from cached meta index, helper `-Si --aur`, or RPC v5).
func (p *Provider) Inspect(ctx context.Context, key backend.PkgKey) (backend.Package, error) {
	p.mu.RLock()
	e, ok := p.metaByName[key.Name]
	p.mu.RUnlock()
	if ok {
		return metaEntryToFullPackage(e), nil
	}

	if helper := p.HelperBinary(); helper != "" {
		out, _, code, _ := p.runCmd(ctx, helper, "-Si", "--aur", "--color", "never", key.Name)
		if code == 0 && strings.TrimSpace(out) != "" {
			pkg := parseHelperInfo(out, backend.Package{
				Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: key.Name},
			})
			if pkg.DetailLoaded {
				return pkg, nil
			}
		}
	}

	if p.opts.RPCBaseURL != "" {
		u := strings.TrimRight(p.opts.RPCBaseURL, "/") + "/info?arg[]=" + url.QueryEscape(key.Name)
		if req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil); err == nil {
			if resp, err := p.opts.HTTPClient.Do(req); err == nil {
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					if entry, found, err := parseAURRPCInfo(resp.Body); err == nil && found {
						p.mu.Lock()
						p.metaByName[entry.Name] = entry
						p.aurNames[entry.Name] = struct{}{}
						p.mu.Unlock()
						return metaEntryToFullPackage(entry), nil
					}
				}
			}
		}
	}

	return backend.Package{Key: key}, fmt.Errorf("no AUR package information found for %s", key.Name)
}

// DryRun previews AUR builds, missing dependencies via read-only `pacman -T`, and warnings.
func (p *Provider) DryRun(ctx context.Context, actions []backend.TxAction, _ bool) (backend.DryRunResult, error) {
	var res backend.DryRunResult
	var checkDeps []string
	var removeTargets []string
	removeFlag := "-Rs"

	hasBuildOp := false
	for _, a := range actions {
		if a.Op == backend.OpInstall || a.Op == backend.OpUpgrade || a.Op == backend.OpSystemUpgrade {
			hasBuildOp = true
			break
		}
	}

	helper := p.HelperBinary()
	if helper == "" && hasBuildOp {
		res.BlockingErrors = append(res.BlockingErrors, "No AUR helper (yay or paru) found on PATH — install yay or paru manually (e.g. git clone + makepkg -si) to install or upgrade AUR packages.")
	}
	if p.isRoot() && hasBuildOp {
		res.BlockingErrors = append(res.BlockingErrors, "AUR builds (makepkg/yay/paru) cannot run directly as root")
	}

	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall, backend.OpUpgrade:
			full, err := p.Inspect(ctx, a.Pkg.Key)
			if err != nil {
				full = a.Pkg
			}
			res.Items = append(res.Items, backend.DryRunItem{
				Key:     a.Pkg.Key,
				Version: full.Version,
				Action:  a.Op.String(),
			})
			if full.OutOfDate != "" {
				res.Warnings = append(res.Warnings, fmt.Sprintf("aur/%s is flagged out-of-date (%s)", a.Pkg.Key.Name, full.OutOfDate))
			}
			if full.DetailLoaded && full.Maintainer == "" {
				res.Warnings = append(res.Warnings, fmt.Sprintf("aur/%s is unmaintained (orphan PKGBUILD)", a.Pkg.Key.Name))
			}
			if len(full.MakeDepends) > 0 {
				res.Warnings = append(res.Warnings, fmt.Sprintf("aur/%s requires build deps: %s", a.Pkg.Key.Name, strings.Join(full.MakeDepends, ", ")))
			}
			checkDeps = append(checkDeps, full.DependsOn...)
			checkDeps = append(checkDeps, full.MakeDepends...)
		case backend.OpRemove:
			removeTargets = append(removeTargets, a.Pkg.Key.Name)
			if a.RemoveFlags != "" {
				removeFlag = a.RemoveFlags
			}
		case backend.OpSystemUpgrade:
			ups, _ := p.ListUpdates(ctx)
			for _, u := range ups {
				res.Items = append(res.Items, backend.DryRunItem{
					Key:     u.Key,
					Version: u.CurrentVersion + " -> " + u.NewVersion,
					Action:  "aur-upgrade",
				})
			}
		}
	}

	if len(checkDeps) > 0 && p.opts.Caps.HasPacman {
		args := p.pacmanConfArgs("-T")
		args = append(args, checkDeps...)
		missingOut, _, code, _ := p.runCmd(ctx, "pacman", args...)
		if code != 0 && strings.TrimSpace(missingOut) != "" {
			var missing []string
			for _, line := range strings.Split(missingOut, "\n") {
				if t := strings.TrimSpace(line); t != "" {
					missing = append(missing, t)
				}
			}
			if len(missing) > 0 {
				res.Warnings = append(res.Warnings, fmt.Sprintf("Will pull/resolve %d missing dep(s): %s", len(missing), strings.Join(missing, ", ")))
			}
		}
	}

	if len(removeTargets) > 0 && p.opts.Caps.HasPacman {
		dryFlag := "-" + strings.ReplaceAll(strings.TrimPrefix(removeFlag, "-"), "n", "")
		if dryFlag == "-" || !strings.HasPrefix(dryFlag, "-R") {
			dryFlag = "-Rs"
		}
		args := p.pacmanConfArgs(dryFlag, "--print-format", "%n\t%v\t%s")
		args = append(args, removeTargets...)
		out, stderr, code, _ := p.runCmd(ctx, "pacman", args...)
		if code != 0 {
			res.BlockingErrors = append(res.BlockingErrors, strings.TrimSpace(stderr))
		} else {
			for _, line := range strings.Split(out, "\n") {
				parts := strings.Split(strings.TrimSpace(line), "\t")
				if len(parts) >= 2 && parts[0] != "" {
					res.Items = append(res.Items, backend.DryRunItem{
						Key:    backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: parts[0]},
						Version: parts[1],
						Action: "remove",
					})
				}
			}
		}
	}

	return res, nil
}

// BuildTx constructs safe, unprivileged AUR helper CommandSpecs.
func (p *Provider) BuildTx(actions []backend.TxAction, interactive bool, explicitPrefix bool) ([]backend.CommandSpec, error) {
	helper := p.HelperBinary()
	var installTargets, upgradeTargets, removeTargets []string
	removeFlag := "-Rs"
	hasSysUpgrade := false

	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall:
			installTargets = append(installTargets, a.Pkg.Key.Target(explicitPrefix))
		case backend.OpUpgrade:
			upgradeTargets = append(upgradeTargets, a.Pkg.Key.Target(explicitPrefix))
		case backend.OpRemove:
			removeTargets = append(removeTargets, a.Pkg.Key.Name)
			if a.RemoveFlags != "" {
				removeFlag = a.RemoveFlags
			}
		case backend.OpSystemUpgrade:
			hasSysUpgrade = true
		}
	}

	var cmds []backend.CommandSpec
	if len(removeTargets) > 0 {
		args := p.pacmanConfArgs(removeFlag)
		if !interactive {
			args = append(args, "--noconfirm", "--noprogressbar")
		}
		args = append(args, removeTargets...)
		cmds = append(cmds, backend.CommandSpec{
			Name:        "pacman",
			Args:        args,
			NeedsRoot:   !p.isRoot(),
			Description: fmt.Sprintf("Remove %d package(s)", len(removeTargets)),
			AllowCancel: true,
		})
	}

	if hasSysUpgrade {
		if helper == "" {
			return nil, fmt.Errorf("no AUR helper (paru or yay) available for AUR upgrade")
		}
		if p.isRoot() {
			return nil, fmt.Errorf("AUR builds (%s) cannot run as root", helper)
		}
		upSpecs, err := p.BuildSystemUpgrade(interactive)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, upSpecs...)
		if len(installTargets) > 0 {
			cmds = append(cmds, p.buildHelperInstallSpec(helper, installTargets, interactive, fmt.Sprintf("Install %d AUR package(s)", len(installTargets))))
		}
		return cmds, nil
	}

	combined := append(upgradeTargets, installTargets...)
	if len(combined) > 0 {
		if helper == "" {
			return nil, fmt.Errorf("no AUR helper (paru or yay) available on PATH")
		}
		if p.isRoot() {
			return nil, fmt.Errorf("AUR builds (%s) cannot run as root", helper)
		}
		desc := fmt.Sprintf("Build & install %d AUR package(s)", len(combined))
		if len(upgradeTargets) > 0 && len(installTargets) == 0 {
			desc = fmt.Sprintf("Upgrade %d AUR package(s)", len(upgradeTargets))
		}
		cmds = append(cmds, p.buildHelperInstallSpec(helper, combined, interactive, desc))
	}
	return cmds, nil
}

func (p *Provider) buildHelperInstallSpec(helper string, targets []string, interactive bool, desc string) backend.CommandSpec {
	args := []string{"-S", "--needed", "--aur", "--sudoloop"}
	if !interactive {
		args = append(args, "--color", "never", "--noconfirm")
		if helper == "yay" {
			args = append(args, "--answerdiff", "None", "--answerclean", "None", "--answeredit", "None", "--answerupgrade", "None")
		} else if helper == "paru" {
			args = append(args, "--skipreview")
		}
	}
	args = append(args, targets...)
	return backend.CommandSpec{
		Name:          helper,
		Args:          args,
		NeedsRoot:     false,
		NeedsSudoAuth: !p.isRoot(),
		Description:   desc,
		AllowCancel:   true,
	}
}

// BuildSystemUpgrade builds a combined repo + AUR upgrade via the configured AUR helper.
func (p *Provider) BuildSystemUpgrade(interactive bool) ([]backend.CommandSpec, error) {
	helper := p.HelperBinary()
	if helper == "" {
		return nil, fmt.Errorf("no AUR helper (paru or yay) available on PATH")
	}
	if p.isRoot() {
		return nil, fmt.Errorf("AUR upgrades (%s -Syu) cannot run as root", helper)
	}
	args := []string{"-Syu", "--sudoloop"}
	if !interactive {
		args = append(args, "--color", "never", "--noconfirm")
		if helper == "yay" {
			args = append(args, "--answerdiff", "None", "--answerclean", "None", "--answeredit", "None", "--answerupgrade", "None")
		} else if helper == "paru" {
			args = append(args, "--skipreview")
		}
	}
	return []backend.CommandSpec{{
		Name:          helper,
		Args:          args,
		NeedsRoot:     false,
		NeedsSudoAuth: !p.isRoot(),
		Description:   "Full System + AUR Update (" + helper + " -Syu)",
		AllowCancel:   true,
	}}, nil
}

func (p *Provider) BuildCleanupOrphans([]string, bool) ([]backend.CommandSpec, error) {
	return nil, fmt.Errorf("orphan cleanup handled by pacman backend")
}

func (p *Provider) BuildCleanupCache(bool) ([]backend.CommandSpec, error) {
	return nil, fmt.Errorf("cache cleanup handled by pacman backend")
}

func (p *Provider) ProtectedPackages(context.Context) (map[string]string, error) {
	return nil, nil
}
