package arch

import (
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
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
