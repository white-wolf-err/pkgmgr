//go:build integration

package apt

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/history"
)

func TestLiveDebianContainerFlow(t *testing.T) {
	if os.Getenv("PKGMGR_ALLOW_LIVE_CONTAINER_TEST") != "1" {
		t.Skip("set PKGMGR_ALLOW_LIVE_CONTAINER_TEST=1 inside an ephemeral Debian/Ubuntu container")
	}
	caps := backend.DetectSystem()
	if !caps.HasApt {
		t.Skip("apt not available")
	}

	ctx := context.Background()
	hist, err := history.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := NewProvider(Options{
		PrefPath:     filepath.Join(t.TempDir(), "99-pkgmgr.pref"),
		HistoryStore: hist,
		Caps:         caps,
	})

	avail, err := p.ListAvailable(ctx)
	if err != nil || len(avail) < 50 {
		t.Fatalf("ListAvailable failed: len=%d err=%v", len(avail), err)
	}
	inst, err := p.ListInstalled(ctx)
	if err != nil || len(inst) < 10 {
		t.Fatalf("ListInstalled failed: len=%d err=%v", len(inst), err)
	}
	info, err := p.Inspect(ctx, backend.PkgKey{Backend: "apt", Repo: "main", Scope: "system", Name: "bash"})
	if err != nil || !info.DetailLoaded || !info.Installed {
		t.Fatalf("Inspect bash failed: %+v err=%v", info, err)
	}

	act := []backend.TxAction{{Op: backend.OpInstall, Pkg: backend.Package{Key: backend.PkgKey{Backend: "apt", Repo: "main", Scope: "system", Name: "jq"}}}}
	dry, err := p.DryRun(ctx, act, false)
	if err != nil || len(dry.BlockingErrors) > 0 || len(dry.Items) == 0 {
		t.Fatalf("DryRun jq failed: %+v err=%v", dry, err)
	}
	specs, err := p.BuildTx(act, false, false)
	if err != nil || len(specs) != 1 {
		t.Fatalf("BuildTx jq failed: %+v err=%v", specs, err)
	}
	cmd := exec.Command(specs[0].Name, specs[0].Args...)
	cmd.Env = append(os.Environ(), specs[0].Env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("apt-get install jq failed: %v\n%s", err, string(out))
	}

	inst2, err := p.ListInstalled(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundJQ := false
	for _, pk := range inst2 {
		if pk.Key.Name == "jq" {
			foundJQ = true
			break
		}
	}
	if !foundJQ {
		t.Fatalf("expected jq installed after apt-get install")
	}

	repos, err := p.ListRepos(ctx)
	if err != nil || len(repos) < 1 {
		t.Fatalf("ListRepos failed: %+v err=%v", repos, err)
	}
	order := make([]string, len(repos))
	for i, r := range repos {
		order[i] = r.ID
	}
	if len(order) >= 2 {
		order[0], order[1] = order[1], order[0]
	}
	diff, err := p.PreviewReorder(ctx, order)
	if err != nil || diff.UnifiedDiff == "" {
		t.Fatalf("PreviewReorder failed: %+v err=%v", diff, err)
	}
	if err := p.ApplyReorder(ctx, diff); err != nil {
		t.Fatalf("ApplyReorder failed: %v", err)
	}
}
