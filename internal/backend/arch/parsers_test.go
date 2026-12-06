package arch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/white-wolf-err/rig/internal/backend"
)

func TestParsePacmanSlIgnoresMisleadingInstalledTag(t *testing.T) {
	raw := `
omarchy firefox 161.0.1-1 [installed]
extra firefox 158.0.1-1 [installed: 161.0.1-1]
core glibc 2.41-1 [installed]
`
	pkgs := parsePacmanSl(raw, map[string]int{"omarchy": 0, "core": 1, "extra": 2})
	if len(pkgs) != 3 {
		t.Fatalf("expected 3 packages, got %d", len(pkgs))
	}
	if pkgs[0].Key.Repo != "omarchy" || pkgs[1].Key.Repo != "extra" {
		t.Fatalf("repos mismatch: %+v", pkgs)
	}
	if pkgs[0].Installed || pkgs[1].Installed || pkgs[0].Upgradable || pkgs[1].Upgradable {
		t.Fatalf("parsePacmanSl must leave Installed/Upgradable false until reconciled with pacman -Q")
	}
	if pkgs[0].RepoPriority != 0 || pkgs[2].RepoPriority != 1 || pkgs[1].RepoPriority != 2 {
		t.Fatalf("unexpected priorities: %d %d %d", pkgs[0].RepoPriority, pkgs[1].RepoPriority, pkgs[2].RepoPriority)
	}
}

func TestParseUpdatesOutput(t *testing.T) {
	raw := `
chromium 158.0.8127.88-3 -> 158.0.8127.107-2
linux-omarchy 7.2.14-1 -> 7.2.15-4 [ignored]
`
	updates := parseUpdatesOutput(raw, map[string]string{
		"chromium":      "omarchy",
		"linux-omarchy": "omarchy",
	})
	if len(updates) != 2 {
		t.Fatalf("expected 2 updates, got %d", len(updates))
	}
	if updates[0].Key.Name != "chromium" || updates[0].Key.Repo != "omarchy" || updates[0].Ignored {
		t.Fatalf("unexpected first update: %+v", updates[0])
	}
	if !updates[1].Ignored {
		t.Fatalf("expected second update to be flagged Ignored")
	}
}

func TestParsePacmanInfoMultilineAndSizes(t *testing.T) {
	raw := `
Repository      : extra
Name            : firefox
Version         : 158.0.1-1
Description     : Fast, Private & Safe Web Browser
URL             : https://www.firefox.com/
Licenses        : MPL-2.0
Depends On      : alsa-lib  at-spi2-core  bash
Optional Deps   : firefox-i18n: Localizations
                  hunspell-dictionary: Spell checking
Download Size   : 86.17 MiB
Installed Size  : 260.00 MiB
Install Reason  : Explicitly installed
`
	pkg := parsePacmanInfo(raw, backend.Package{
		Key: backend.PkgKey{Backend: "pacman", Scope: "system", Name: "firefox"},
	})
	if pkg.Key.Repo != "extra" || pkg.Version != "158.0.1-1" {
		t.Fatalf("repo/version mismatch: %+v", pkg)
	}
	if len(pkg.OptionalDeps) != 2 {
		t.Fatalf("expected 2 optional deps, got %#v", pkg.OptionalDeps)
	}
	if pkg.DownloadSize <= 80*1024*1024 {
		t.Fatalf("unexpected download size: %d", pkg.DownloadSize)
	}
	if pkg.Reason != backend.ReasonExplicit {
		t.Fatalf("expected ReasonExplicit, got %v", pkg.Reason)
	}
}

func TestBuildTxNoPartialUpgrade(t *testing.T) {
	p := NewProvider(Options{})
	actions := []backend.TxAction{
		{
			Op:  backend.OpInstall,
			Pkg: backend.Package{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "jq"}},
		},
	}
	cmds, err := p.BuildTx(actions, false, true)
	if err != nil || len(cmds) != 1 {
		t.Fatalf("unexpected BuildTx result: cmds=%+v err=%v", cmds, err)
	}
	if cmdline := cmds[0].CommandLine(); cmdline == "" || cmds[0].Args[0] != "-S" {
		t.Fatalf("expected -S without -Sy, got %v", cmds[0].Args)
	}
	if cmds[0].Args[len(cmds[0].Args)-1] != "extra/jq" {
		t.Fatalf("expected explicit extra/jq target, got %v", cmds[0].Args)
	}
}

func TestParseExpacAndExtendedInfo(t *testing.T) {
	expacRaw := "extra\t0ad\t0.28.0-3\t18905825\t55574528\tCross-platform RTS game\n" +
		"core\tzlib\t1:1.3.1-2\tlegacy description\n"
	pkgs := parseExpacS(expacRaw, map[string]int{"core": 0, "extra": 1})
	if len(pkgs) != 2 {
		t.Fatalf("expected 2 packages, got %d", len(pkgs))
	}
	if pkgs[0].DownloadSize != 18905825 || pkgs[0].InstalledSize != 55574528 || pkgs[0].Description != "Cross-platform RTS game" {
		t.Fatalf("unexpected 6-col expac parse: %+v", pkgs[0])
	}
	if pkgs[1].Description != "legacy description" {
		t.Fatalf("unexpected 4-col fallback expac parse: %+v", pkgs[1])
	}

	qMap := parseExpacQ("pacman\t7.1.0-1\t5284823\tA library-based package manager\n")
	if qMap["pacman"].InstalledSize != 5284823 || qMap["pacman"].Description == "" {
		t.Fatalf("unexpected parseExpacQ: %+v", qMap)
	}

	blkRaw := `Name            : pacman
Version         : 7.1.0-1
Description     : Package manager
Architecture    : x86_64
Required By     : base  base-devel
Optional For    : bauh
Replaces        : pacman-contrib
Packager        : Christian Hesse <eworm@archlinux.org>
Build Date      : Thu Oct 15 13:57:03 2026
Install Date    : Thu Dec 3 14:45:47 2026
Install Script  : No
Validated By    : Signature
SHA-256 Sum     : eff2eca0ee72838bf97a262ae923567ac29f6f2588d137bf78d59596cde9c716
Signatures      : 632C3CC0D1C9CAF6
Extended Data   : pkgtype=pkg
Backup Files    : /etc/pacman.conf [modified]
                  /etc/makepkg.conf [unmodified]
`
	parsed := parsePacmanInfoBlocks(blkRaw)
	if len(parsed) != 1 || parsed[0].Architecture != "x86_64" || len(parsed[0].RequiredBy) != 2 || parsed[0].Packager == "" || parsed[0].ValidatedBy != "Signature" {
		t.Fatalf("unexpected extended parsePacmanInfoBlocks: %+v", parsed)
	}
	if parsed[0].InstallScript != "No" || parsed[0].SHA256Sum == "" || parsed[0].Signatures != "632C3CC0D1C9CAF6" || parsed[0].ExtendedData != "pkgtype=pkg" || len(parsed[0].BackupFiles) != 2 {
		t.Fatalf("unexpected -Sii/-Qii metadata: %+v", parsed[0])
	}
	fileCnt, bins := parseInstalledFiles("/usr/\n/usr/bin/\n/usr/bin/pacman\n/usr/bin/makepkg\n/usr/share/doc/pacman/README\n")
	if fileCnt != 3 || len(bins) != 2 || bins[0] != "pacman" || bins[1] != "makepkg" {
		t.Fatalf("unexpected parseInstalledFiles: count=%d bins=%v", fileCnt, bins)
	}
	if FormatCompactBytes(18*1024*1024) != "18.0M" || FormatCompactBytes(512*1024) != "512K" {
		t.Fatalf("unexpected compact bytes formatting")
	}
	if got := dryRunRemoveFlag("-Rns"); got != "-Rs" {
		t.Fatalf("expected dryRunRemoveFlag(\"-Rns\") == \"-Rs\", got %q", got)
	}
	if got := dryRunRemoveFlag("-Rn"); got != "-R" {
		t.Fatalf("expected dryRunRemoveFlag(\"-Rn\") == \"-R\", got %q", got)
	}
}

func TestBuildReinstallAndCleanupCache(t *testing.T) {
	cacheDir := t.TempDir()
	confPath := filepath.Join(t.TempDir(), "pacman.conf")
	if err := os.WriteFile(confPath, []byte("[options]\nCacheDir = "+cacheDir+"\n"), 0o644); err != nil {
		t.Fatalf("write mock pacman.conf: %v", err)
	}

	p := NewProvider(Options{
		ConfPath: confPath,
		Caps:     backend.SystemCapabilities{HasPacman: true, HasPaccache: true},
	})
	specs, err := p.BuildReinstall([]string{"bash", "pacman"}, false)
	if err != nil || len(specs) != 1 || specs[0].Name != "pacman" {
		t.Fatalf("unexpected BuildReinstall result: %+v err=%v", specs, err)
	}
	cmd := specs[0].CommandLine()
	if !strings.Contains(cmd, "pacman --config "+confPath+" -S --noconfirm --noprogressbar bash pacman") || strings.Contains(cmd, "--needed") {
		t.Fatalf("expected pacman -S without --needed, got %s", cmd)
	}
	if _, err := p.BuildReinstall(nil, false); err == nil {
		t.Fatalf("expected error on empty reinstall package list")
	}
	cacheSpecs, err := p.BuildCleanupCache(false)
	if err != nil || len(cacheSpecs) != 1 || cacheSpecs[0].Name != "paccache" ||
		!strings.Contains(cacheSpecs[0].CommandLine(), "paccache -rk2 -c "+cacheDir) {
		t.Fatalf("unexpected BuildCleanupCache result: %+v err=%v", cacheSpecs, err)
	}
	fullSpecs, err := p.BuildCleanupCacheMode(backend.CacheCleanFull, false)
	if err != nil || len(fullSpecs) != 1 || fullSpecs[0].Name != "pacman" ||
		!strings.Contains(fullSpecs[0].CommandLine(), "--config "+confPath+" -Scc") ||
		strings.Contains(fullSpecs[0].CommandLine(), "--noconfirm") ||
		!fullSpecs[0].AutoConfirmPrompts || fullSpecs[0].Stdin != "" {
		t.Fatalf("unexpected full cache clean spec: %+v err=%v", fullSpecs, err)
	}

	// Simulate orphaned download-* directory left by interrupted pacman download.
	if err := os.MkdirAll(filepath.Join(cacheDir, "download-abc123"), 0o700); err != nil {
		t.Fatalf("mkdir download-*: %v", err)
	}
	smartDirtySpecs, err := p.BuildCleanupCacheMode(backend.CacheCleanSmart, false)
	if err != nil || len(smartDirtySpecs) != 2 || smartDirtySpecs[0].Name != "find" ||
		!strings.Contains(smartDirtySpecs[0].CommandLine(), "download-*") ||
		smartDirtySpecs[1].Name != "paccache" ||
		!strings.Contains(smartDirtySpecs[1].CommandLine(), "-c "+cacheDir) {
		t.Fatalf("expected stale download-* cleanup before paccache in smart mode, got %+v err=%v", smartDirtySpecs, err)
	}
	dirtyFullSpecs, err := p.BuildCleanupCacheMode(backend.CacheCleanFull, false)
	if err != nil || len(dirtyFullSpecs) != 2 || dirtyFullSpecs[0].Name != "find" ||
		!strings.Contains(dirtyFullSpecs[0].CommandLine(), cacheDir) ||
		!strings.Contains(dirtyFullSpecs[0].CommandLine(), "download-*") ||
		dirtyFullSpecs[1].Name != "pacman" {
		t.Fatalf("expected stale download-* find cleanup before pacman -Scc, got %+v err=%v", dirtyFullSpecs, err)
	}

	pNoPaccache := NewProvider(Options{
		ConfPath: confPath,
		Caps:     backend.SystemCapabilities{HasPacman: true},
	})
	smartNoPac, err := pNoPaccache.BuildCleanupCacheMode(backend.CacheCleanSmart, false)
	if err != nil || len(smartNoPac) != 2 || smartNoPac[0].Name != "find" ||
		!strings.Contains(smartNoPac[1].CommandLine(), "--config "+confPath+" -Sc --noconfirm") {
		t.Fatalf("unexpected smart fallback cache spec: %+v err=%v", smartNoPac, err)
	}
}

func TestReconcileCatalogStatusOverlappingRepos(t *testing.T) {
	pkgs := []backend.Package{
		{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, Version: "162.0-1"},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firefox"}, Version: "158.0-1"},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "jq"}, Version: "1.8.2-1"},
	}
	installed := map[string]string{
		"firefox": "161.0-1",
		"jq":      "1.8.2-1",
	}
	explicit := map[string]struct{}{"firefox": {}, "jq": {}}
	updates := []backend.UpdateItem{
		{
			Key:            backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"},
			CurrentVersion: "161.0-1",
			NewVersion:     "162.0-1",
		},
	}
	reconcileCatalogStatus(pkgs, installed, explicit, nil, updates)
	if !pkgs[0].Installed || !pkgs[0].Upgradable || pkgs[0].InstalledVersion != "161.0-1" {
		t.Fatalf("expected omarchy/firefox installed and upgradable: %+v", pkgs[0])
	}
	if !pkgs[1].Installed || pkgs[1].Upgradable {
		t.Fatalf("expected older extra/firefox NOT marked upgradable: %+v", pkgs[1])
	}
	if !pkgs[2].Installed || pkgs[2].Upgradable {
		t.Fatalf("expected up-to-date jq installed and not upgradable: %+v", pkgs[2])
	}
}
