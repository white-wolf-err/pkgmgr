// Package backend defines the cross-distro package management domain model
// and provider interfaces implemented by OS-specific backends.
package backend

import (
	"context"
	"fmt"
	"strings"
)

// InstallReason records why a package is installed on the host.
type InstallReason uint8

const (
	ReasonUnknown InstallReason = iota
	ReasonExplicit
	ReasonDependency
)

func (r InstallReason) String() string {
	switch r {
	case ReasonExplicit:
		return "explicit"
	case ReasonDependency:
		return "dependency"
	default:
		return "unknown"
	}
}

// PkgKey uniquely identifies a package across backends, repositories, and scopes.
// Keeping Repo and Scope inside the key prevents collisions when multiple repos
// or backends ship the same package name (for example, omarchy/firefox vs extra/firefox).
type PkgKey struct {
	Backend string
	Repo    string
	Scope   string
	Name    string
}

// String returns a human-readable canonical key identifier.
func (k PkgKey) String() string {
	return fmt.Sprintf("%s:%s:%s:%s", k.Backend, k.Repo, k.Scope, k.Name)
}

// Target returns the install target passed to package managers when selecting a
// specific source repository (for example, "extra/firefox" on pacman or "aur/yay-bin").
func (k PkgKey) Target(explicitPrefix bool) string {
	if explicitPrefix && k.Repo != "" && (k.Backend == "pacman" || k.Backend == "aur") {
		return k.Repo + "/" + k.Name
	}
	return k.Name
}

// Package represents a catalog or installed package entry.
type Package struct {
	Key              PkgKey
	Version          string
	InstalledVersion string
	Description      string
	URL              string
	Architecture     string
	Groups           []string
	Licenses         []string
	DependsOn        []string
	MakeDepends      []string
	CheckDepends     []string
	OptionalDeps     []string
	RequiredBy       []string
	OptionalFor      []string
	Conflicts        []string
	Provides         []string
	Replaces         []string
	Keywords         []string
	Packager         string
	Maintainer       string
	PackageBase      string
	AURURL           string
	Votes            int
	Popularity       float64
	OutOfDate        string
	FirstSubmitted   string
	LastModified     string
	BuildDate        string
	InstallDate      string
	InstallScript    string
	ValidatedBy      string
	SHA256Sum        string
	Signatures       string
	ExtendedData     string
	BackupFiles      []string
	FileCount        int
	Binaries         []string
	AlsoInRepos      []string
	DownloadSize     int64
	InstalledSize    int64
	Installed        bool
	Upgradable       bool
	Foreign          bool
	Orphan           bool
	Protected        bool
	ProtectReason    string
	Reason           InstallReason
	RepoPriority     int
	DetailLoaded     bool
}

// UpdateItem represents a single pending package upgrade.
type UpdateItem struct {
	Key            PkgKey
	CurrentVersion string
	NewVersion     string
	DownloadSize   int64
	Description    string
	Ignored        bool
}

// RepoInfo describes an already-configured repository or remote on the host.
type RepoInfo struct {
	ID           string
	Backend      string
	Source       string
	Detail       string
	Priority     int
	Enabled      bool
	PackageCount int
}

// TxOp enumerates supported package transaction operations.
type TxOp uint8

const (
	OpInstall TxOp = iota
	OpRemove
	OpUpgrade
	OpSystemUpgrade
	OpCleanOrphans
	OpCleanCache
)

func (op TxOp) String() string {
	switch op {
	case OpInstall:
		return "install"
	case OpRemove:
		return "remove"
	case OpUpgrade:
		return "upgrade"
	case OpSystemUpgrade:
		return "system-upgrade"
	case OpCleanOrphans:
		return "clean-orphans"
	case OpCleanCache:
		return "clean-cache"
	default:
		return "unknown"
	}
}

// TxAction represents one queued action for a package or system operation.
type TxAction struct {
	Op          TxOp
	Pkg         Package
	RemoveFlags string
}

// DryRunItem represents a single resolved package change returned by pre-flight analysis.
type DryRunItem struct {
	Key       PkgKey
	Version   string
	SizeBytes int64
	Action    string
}

// DryRunResult summarizes predicted effects, dependency cascades, and blockers.
type DryRunResult struct {
	Items                  []DryRunItem
	NetDownloadBytes       int64
	NetInstalledDeltaBytes int64
	Warnings               []string
	BlockingErrors         []string
}

// CommandSpec describes a single external command prepared for execution.
type CommandSpec struct {
	Name               string
	Args               []string
	Stdin              string
	AutoConfirmPrompts bool // Answer [y/N] / [Y/n] PTY prompts after they render (survives tcflush).
	BypassOmarchyGuard bool // Pass OMARCHY_ALLOW_DIRECT_PACMAN=1 past sudo/helper env_reset.
	NeedsRoot          bool
	NeedsSudoAuth      bool
	Env                []string
	Description        string
	AllowCancel        bool
}

// CommandLine returns a safe display string for confirmation modals and logs.
func (c CommandSpec) CommandLine() string {
	parts := make([]string, 0, len(c.Args)+5)
	if c.NeedsRoot {
		parts = append(parts, "sudo")
		if c.BypassOmarchyGuard {
			parts = append(parts, "env", "OMARCHY_ALLOW_DIRECT_PACMAN=1")
		}
	} else if c.BypassOmarchyGuard {
		parts = append(parts, "OMARCHY_ALLOW_DIRECT_PACMAN=1")
	}
	parts = append(parts, c.Name)
	parts = append(parts, c.Args...)
	return strings.Join(parts, " ")
}

// RepoChangeDiff describes a previewed repository priority configuration edit.
type RepoChangeDiff struct {
	TargetPath  string
	UnifiedDiff string
	BackupDir   string
	Validated   bool
	OldOrder    []string
	NewOrder    []string
	NewContent  []byte
}

// BackupEntry describes a stored configuration backup snapshot.
type BackupEntry struct {
	ID         string
	Timestamp  string
	TargetPath string
	Summary    string
}

// PackageProvider defines the cross-distro interface every package backend implements.
type PackageProvider interface {
	ID() string
	DisplayName() string
	Available(ctx context.Context) bool
	ListAvailable(ctx context.Context) ([]Package, error)
	ListInstalled(ctx context.Context) ([]Package, error)
	ListUpdates(ctx context.Context) ([]UpdateItem, error)
	Inspect(ctx context.Context, key PkgKey) (Package, error)
	DryRun(ctx context.Context, actions []TxAction, explicitPrefix bool) (DryRunResult, error)
	BuildTx(actions []TxAction, interactive bool, explicitPrefix bool) ([]CommandSpec, error)
	BuildSystemUpgrade(interactive bool) ([]CommandSpec, error)
	BuildCleanupOrphans(pkgs []string, interactive bool) ([]CommandSpec, error)
	BuildCleanupCache(interactive bool) ([]CommandSpec, error)
	ProtectedPackages(ctx context.Context) (map[string]string, error)
}

// CatalogFastProvider is an optional interface implemented by backends that can
// return their available catalog quickly without blocking on remote update checks
// when updates are fetched separately in parallel.
type CatalogFastProvider interface {
	ListAvailableFast(ctx context.Context) ([]Package, error)
}

// RepoManager defines repository discovery and safe priority reordering.
type RepoManager interface {
	ListRepos(ctx context.Context) ([]RepoInfo, error)
	PreviewReorder(ctx context.Context, orderedIDs []string) (RepoChangeDiff, error)
	ApplyReorder(ctx context.Context, diff RepoChangeDiff) error
	ListBackups(ctx context.Context) ([]BackupEntry, error)
	RollbackBackup(ctx context.Context, backupID string) error
}

// ReinstallProvider is an optional capability for backends that support
// reinstalling installed native packages.
type ReinstallProvider interface {
	BuildReinstall(pkgs []string, interactive bool) ([]CommandSpec, error)
}

// CacheCleanMode selects standard retention vs full cache purge.
type CacheCleanMode int

const (
	// CacheCleanSmart keeps recent versions where supported (e.g. paccache -rk2,
	// uninstalled AUR tarballs, unused Flatpak runtimes, disabled Snap revisions).
	CacheCleanSmart CacheCleanMode = iota
	// CacheCleanFull purges all cached packages/build dirs where supported.
	CacheCleanFull
)

// DeepCacheCleaner is an optional interface implemented by backends supporting
// mode-aware cache cleaning (smart retention vs full purge).
type DeepCacheCleaner interface {
	BuildCleanupCacheMode(mode CacheCleanMode, interactive bool) ([]CommandSpec, error)
}
