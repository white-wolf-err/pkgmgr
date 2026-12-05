//go:build integration

package arch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/history"
	"github.com/white-wolf-err/pkgmgr/internal/runner"
)

// TestLivePacmanContainerFlow exercises real pacman commands inside an ephemeral
// Arch Linux container (never run directly on a developer workstation unless
// PKGMGR_ALLOW_LIVE_CONTAINER_TEST=1 is set).
func TestLivePacmanContainerFlow(t *testing.T) {
	if os.Getenv("PKGMGR_ALLOW_LIVE_CONTAINER_TEST") != "1" {
		t.Skip("set PKGMGR_ALLOW_LIVE_CONTAINER_TEST=1 inside ephemeral Podman container")
	}

	ctx := context.Background()
	caps := backend.DetectSystem()
	if !caps.HasPacman || !caps.HasPacmanConf {
		t.Fatalf("pacman / pacman-conf not found inside container")
	}

	histDir := filepath.Join(t.TempDir(), "state")
	store, err := history.NewStore(histDir)
	if err != nil {
		t.Fatalf("history store: %v", err)
	}

	p := NewProvider(Options{
		HistoryStore: store,
		Caps:         caps,
	})

	// 1. Verify catalog, installed packages, protected packages, and repo listing.
	avail, err := p.ListAvailable(ctx)
	if err != nil || len(avail) == 0 {
		t.Fatalf("ListAvailable failed: len=%d err=%v", len(avail), err)
	}
	inst, err := p.ListInstalled(ctx)
	if err != nil || len(inst) == 0 {
		t.Fatalf("ListInstalled failed: len=%d err=%v", len(inst), err)
	}
	prot, err := p.ProtectedPackages(ctx)
	if err != nil {
		t.Fatalf("ProtectedPackages failed: %v", err)
	}
	if _, ok := prot["pacman"]; !ok {
		t.Fatalf("expected pacman in ProtectedPackages, got %v", prot)
	}
	repos, err := p.ListRepos(ctx)
	if err != nil || len(repos) < 2 {
		t.Fatalf("ListRepos failed: repos=%+v err=%v", repos, err)
	}

	// 2. Non-interactive install of 'tree' via dry-run + live execution.
	var treePkg backend.Package
	for _, pkg := range avail {
		if pkg.Key.Name == "tree" {
			treePkg = pkg
			break
		}
	}
	if treePkg.Key.Name == "" {
		t.Fatalf("tree package not found in container sync DB")
	}

	installAct := []backend.TxAction{{Op: backend.OpInstall, Pkg: treePkg}}
	dry, err := p.DryRun(ctx, installAct, true)
	if err != nil || len(dry.BlockingErrors) > 0 || len(dry.Items) == 0 {
		t.Fatalf("DryRun install failed: %+v err=%v", dry, err)
	}
	specs, err := p.BuildTx(installAct, false, true)
	if err != nil {
		t.Fatalf("BuildTx install failed: %v", err)
	}

	var events []runner.ProgressEvent
	res := runner.RunNonInteractive(ctx, specs, store, []string{"install:tree"}, func(ev runner.ProgressEvent) {
		events = append(events, ev)
	})
	if !res.Success {
		t.Fatalf("non-interactive install failed: %s\n%s", res.ErrorSummary, strings.Join(res.Lines, "\n"))
	}
	if len(events) == 0 {
		t.Fatalf("expected structured progress events during install")
	}

	// Verify installed state & Inspect.
	inspected, err := p.Inspect(ctx, treePkg.Key)
	if err != nil || !inspected.Installed {
		t.Fatalf("Inspect after install failed: pkg=%+v err=%v", inspected, err)
	}

	// 3. Non-interactive removal (-Rns).
	remAct := []backend.TxAction{{Op: backend.OpRemove, Pkg: inspected, RemoveFlags: "-Rns"}}
	remSpecs, err := p.BuildTx(remAct, false, true)
	if err != nil {
		t.Fatalf("BuildTx remove failed: %v", err)
	}
	remRes := runner.RunNonInteractive(ctx, remSpecs, store, []string{"remove:tree"}, nil)
	if !remRes.Success {
		t.Fatalf("non-interactive remove failed: %s", remRes.ErrorSummary)
	}

	// 4. Live /etc/pacman.conf reorder + pacman-conf validation + rollback.
	origOrder := make([]string, len(repos))
	for i, r := range repos {
		origOrder[i] = r.ID
	}
	swapped := append([]string(nil), origOrder...)
	swapped[0], swapped[1] = swapped[1], swapped[0]

	diff, err := p.PreviewReorder(ctx, swapped)
	if err != nil || !diff.Validated {
		t.Fatalf("PreviewReorder failed: validated=%v err=%v", diff.Validated, err)
	}
	if err := p.ApplyReorder(ctx, diff); err != nil {
		t.Fatalf("ApplyReorder failed: %v", err)
	}
	afterRepos, err := p.ListRepos(ctx)
	if err != nil || afterRepos[0].ID != swapped[0] {
		t.Fatalf("repo reorder did not persist: %+v err=%v", afterRepos, err)
	}

	backups, err := p.ListBackups(ctx)
	if err != nil || len(backups) == 0 {
		t.Fatalf("expected backup after ApplyReorder")
	}
	if err := p.RollbackBackup(ctx, backups[0].ID); err != nil {
		t.Fatalf("RollbackBackup failed: %v", err)
	}
	restoredRepos, err := p.ListRepos(ctx)
	if err != nil || restoredRepos[0].ID != origOrder[0] {
		t.Fatalf("repo rollback did not restore original order: %+v err=%v", restoredRepos, err)
	}

	// 5. Verify history log recorded both install and removal.
	logBytes, err := os.ReadFile(store.LogPath())
	if err != nil || !strings.Contains(string(logBytes), "install:tree") || !strings.Contains(string(logBytes), "remove:tree") {
		t.Fatalf("unexpected history log:\n%s\nerr=%v", string(logBytes), err)
	}
}
