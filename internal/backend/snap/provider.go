package snap

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

const defaultStoreFindURL = "https://api.snapcraft.io/v2/snaps/find"

// Options configures the Snap PackageProvider.
type Options struct {
	StoreURL   string
	HTTPClient *http.Client
	SocketPath string
	Caps       backend.SystemCapabilities
}

// Provider implements backend.PackageProvider for Ubuntu Snap packages.
type Provider struct {
	opts Options
}

// NewProvider initializes a Snap Provider.
func NewProvider(opts Options) *Provider {
	if opts.StoreURL == "" {
		opts.StoreURL = defaultStoreFindURL
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = &http.Client{Timeout: 12 * time.Second}
	}
	if opts.SocketPath == "" {
		opts.SocketPath = "/run/snapd.socket"
	}
	return &Provider{opts: opts}
}

func (p *Provider) ID() string          { return "snap" }
func (p *Provider) DisplayName() string { return "Snap" }

func (p *Provider) Available(_ context.Context) bool {
	if !p.opts.Caps.HasSnap {
		return false
	}
	_, err := os.Stat(p.opts.SocketPath)
	return err == nil
}

func (p *Provider) ListAvailable(ctx context.Context) ([]backend.Package, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	inst, _ := p.ListInstalled(ctx)
	instMap := make(map[string]backend.Package, len(inst))
	for _, ip := range inst {
		instMap[ip.Key.Name] = ip
	}
	ups, _ := p.ListUpdates(ctx)
	updSet := make(map[string]bool, len(ups))
	for _, u := range ups {
		updSet[u.Key.Name] = true
	}

	var pkgs []backend.Package
	u := fmt.Sprintf("%s?architecture=%s&fields=title,summary,version,confinement,download-size,license,website", p.opts.StoreURL, runtime.GOARCH)
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil); err == nil {
		req.Header.Set("Snap-Device-Series", "16")
		if resp, err := p.opts.HTTPClient.Do(req); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				if fetched, err := parseStoreFind(resp.Body); err == nil {
					pkgs = fetched
				}
			}
		}
	}

	seen := make(map[string]bool, len(pkgs))
	for i := range pkgs {
		seen[pkgs[i].Key.Name] = true
		if ip, ok := instMap[pkgs[i].Key.Name]; ok {
			pkgs[i].Installed = true
			pkgs[i].InstalledVersion = ip.Version
			pkgs[i].Reason = ip.Reason
			pkgs[i].Protected = ip.Protected
			pkgs[i].ProtectReason = ip.ProtectReason
			if updSet[pkgs[i].Key.Name] {
				pkgs[i].Upgradable = true
			}
		}
	}
	for _, ip := range inst {
		if !seen[ip.Key.Name] {
			if updSet[ip.Key.Name] {
				ip.Upgradable = true
			}
			pkgs = append(pkgs, ip)
		}
	}
	return pkgs, nil
}

func (p *Provider) ListInstalled(ctx context.Context) ([]backend.Package, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	out, _, code, _ := backend.RunLocaleCmd(ctx, nil, "snap", "list", "--unicode=never")
	if code != 0 || strings.TrimSpace(out) == "" {
		return nil, nil
	}
	return parseSnapList(out), nil
}

func (p *Provider) ListUpdates(ctx context.Context) ([]backend.UpdateItem, error) {
	if !p.Available(ctx) {
		return nil, nil
	}
	inst, _ := p.ListInstalled(ctx)
	curVer := make(map[string]string, len(inst))
	for _, ip := range inst {
		curVer[ip.Key.Name] = ip.Version
	}
	out, _, code, _ := backend.RunLocaleCmd(ctx, nil, "snap", "refresh", "--list")
	if code != 0 || strings.TrimSpace(out) == "" {
		return nil, nil
	}
	return parseSnapRefreshList(out, curVer), nil
}

func (p *Provider) Inspect(ctx context.Context, key backend.PkgKey) (backend.Package, error) {
	base := backend.Package{Key: key}
	out, _, code, _ := backend.RunLocaleCmd(ctx, nil, "snap", "info", key.Name)
	if code != 0 || strings.TrimSpace(out) == "" {
		return base, fmt.Errorf("no Snap metadata found for %s", key.Name)
	}
	return parseSnapInfo(out, base), nil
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
			if strings.Contains(full.ExtendedData, "classic") {
				res.Warnings = append(res.Warnings, fmt.Sprintf("snap/%s requests --classic confinement", a.Pkg.Key.Name))
			}
		case backend.OpRemove:
			res.Items = append(res.Items, backend.DryRunItem{
				Key:     a.Pkg.Key,
				Version: a.Pkg.Version,
				Action:  "remove",
			})
		case backend.OpSystemUpgrade:
			ups, _ := p.ListUpdates(ctx)
			for _, u := range ups {
				res.Items = append(res.Items, backend.DryRunItem{
					Key:     u.Key,
					Version: u.CurrentVersion + " -> " + u.NewVersion,
					Action:  "snap-refresh",
				})
			}
		}
	}
	return res, nil
}

func (p *Provider) BuildTx(actions []backend.TxAction, interactive bool, _ bool) ([]backend.CommandSpec, error) {
	needsRoot := os.Geteuid() != 0
	var cmds []backend.CommandSpec
	for _, a := range actions {
		switch a.Op {
		case backend.OpInstall:
			args := []string{"install"}
			if strings.Contains(a.Pkg.ExtendedData, "classic") {
				args = append(args, "--classic")
			}
			args = append(args, a.Pkg.Key.Name)
			cmds = append(cmds, backend.CommandSpec{
				Name:        "snap",
				Args:        args,
				NeedsRoot:   needsRoot,
				Description: "Install Snap " + a.Pkg.Key.Name,
				AllowCancel: true,
			})
		case backend.OpUpgrade:
			cmds = append(cmds, backend.CommandSpec{
				Name:        "snap",
				Args:        []string{"refresh", a.Pkg.Key.Name},
				NeedsRoot:   needsRoot,
				Description: "Refresh Snap " + a.Pkg.Key.Name,
				AllowCancel: true,
			})
		case backend.OpRemove:
			args := []string{"remove"}
			if strings.Contains(a.RemoveFlags, "n") {
				args = append(args, "--purge")
			}
			args = append(args, a.Pkg.Key.Name)
			cmds = append(cmds, backend.CommandSpec{
				Name:        "snap",
				Args:        args,
				NeedsRoot:   needsRoot,
				Description: "Remove Snap " + a.Pkg.Key.Name,
				AllowCancel: true,
			})
		case backend.OpSystemUpgrade:
			sys, err := p.BuildSystemUpgrade(interactive)
			if err != nil {
				return nil, err
			}
			cmds = append(cmds, sys...)
		}
	}
	return cmds, nil
}

func (p *Provider) BuildSystemUpgrade(_ bool) ([]backend.CommandSpec, error) {
	return []backend.CommandSpec{{
		Name:        "snap",
		Args:        []string{"refresh"},
		NeedsRoot:   os.Geteuid() != 0,
		Description: "Refresh all installed Snaps",
		AllowCancel: true,
	}}, nil
}

func (p *Provider) BuildCleanupOrphans(_ []string, _ bool) ([]backend.CommandSpec, error) {
	return nil, fmt.Errorf("snap handles dependencies internally via base snaps")
}

func (p *Provider) BuildCleanupCache(_ bool) ([]backend.CommandSpec, error) {
	return nil, fmt.Errorf("snap manages cache retention automatically")
}

func (p *Provider) ProtectedPackages(context.Context) (map[string]string, error) {
	return map[string]string{"snapd": "Snap daemon runtime"}, nil
}
