package arch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/history"
)

const samplePacmanConf = `# Header comment
[options]
HoldPkg = pacman glibc
Architecture = auto
SigLevel = Required DatabaseOptional

# pacman searches repositories in the order defined here
[omarchy]
Server = https://pkgs.omarchy.org/stable/$arch

[core]
Include = /etc/pacman.d/mirrorlist

[extra]
Include = /etc/pacman.d/mirrorlist

#[testing]
#Include = /etc/pacman.d/mirrorlist
`

func TestReorderPacmanConfPreservesCommentsAndFooter(t *testing.T) {
	order, details := RepoSections(samplePacmanConf)
	if len(order) != 3 || order[0] != "omarchy" || order[1] != "core" || order[2] != "extra" {
		t.Fatalf("unexpected RepoSections order: %v", order)
	}
	if !strings.Contains(details["omarchy"], "pkgs.omarchy.org") {
		t.Fatalf("expected omarchy server in details, got %q", details["omarchy"])
	}

	reordered, err := ReorderPacmanConf(samplePacmanConf, []string{"extra", "omarchy", "core"})
	if err != nil {
		t.Fatalf("ReorderPacmanConf failed: %v", err)
	}

	newOrder, _ := RepoSections(reordered)
	if len(newOrder) != 3 || newOrder[0] != "extra" || newOrder[1] != "omarchy" || newOrder[2] != "core" {
		t.Fatalf("unexpected reordered order: %v\n%s", newOrder, reordered)
	}
	if !strings.Contains(reordered, "HoldPkg = pacman glibc") {
		t.Fatalf("[options] lost during reorder:\n%s", reordered)
	}
	if !strings.HasSuffix(strings.TrimSpace(reordered), "#Include = /etc/pacman.d/mirrorlist") {
		t.Fatalf("commented #[testing] footer was displaced during reorder:\n%s", reordered)
	}
}

func TestPreviewApplyAndRollbackLocalConf(t *testing.T) {
	dir := t.TempDir()
	confPath := filepath.Join(dir, "pacman.conf")
	if err := os.WriteFile(confPath, []byte(samplePacmanConf), 0o644); err != nil {
		t.Fatalf("write conf: %v", err)
	}
	store, err := history.NewStore(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatalf("history store: %v", err)
	}

	p := NewProvider(Options{
		ConfPath:     confPath,
		HistoryStore: store,
		Caps:         backend.SystemCapabilities{}, // skip host pacman-conf binary in pure unit test
	})

	diff, err := p.PreviewReorder(context.Background(), []string{"core", "extra", "omarchy"})
	if err != nil {
		t.Fatalf("PreviewReorder failed: %v", err)
	}
	if !strings.Contains(diff.UnifiedDiff, "---") || !strings.Contains(diff.UnifiedDiff, "+++") {
		t.Fatalf("expected unified diff output, got:\n%s", diff.UnifiedDiff)
	}

	if err := p.ApplyReorder(context.Background(), diff); err != nil {
		t.Fatalf("ApplyReorder failed: %v", err)
	}

	afterBytes, err := os.ReadFile(confPath)
	if err != nil {
		t.Fatalf("read after apply: %v", err)
	}
	gotOrder, _ := RepoSections(string(afterBytes))
	if gotOrder[0] != "core" || gotOrder[2] != "omarchy" {
		t.Fatalf("apply did not persist order: %v", gotOrder)
	}

	backups, err := p.ListBackups(context.Background())
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected 1 backup, got %d err=%v", len(backups), err)
	}

	if err := p.RollbackBackup(context.Background(), backups[0].ID); err != nil {
		t.Fatalf("RollbackBackup failed: %v", err)
	}
	restoredBytes, _ := os.ReadFile(confPath)
	restoredOrder, _ := RepoSections(string(restoredBytes))
	if restoredOrder[0] != "omarchy" || restoredOrder[1] != "core" {
		t.Fatalf("rollback did not restore original order: %v", restoredOrder)
	}

	// Backup targeting a different path must be rejected before overwriting confPath.
	otherFile := filepath.Join(dir, "other.conf")
	if err := os.WriteFile(otherFile, []byte(samplePacmanConf), 0o644); err != nil {
		t.Fatalf("write other conf: %v", err)
	}
	m, _, err := store.SaveBackup(otherFile, "wrong target", 10)
	if err != nil {
		t.Fatalf("save other backup: %v", err)
	}
	if err := p.RollbackBackup(context.Background(), m.ID); err == nil || !strings.Contains(err.Error(), "targets") {
		t.Fatalf("expected RollbackBackup target path mismatch error, got err=%v", err)
	}
}
