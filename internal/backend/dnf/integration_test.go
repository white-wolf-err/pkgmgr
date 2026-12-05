//go:build integration

package dnf

import (
	"context"
	"os"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/history"
)

func TestLiveFedoraContainerFlow(t *testing.T) {
	if os.Getenv("PKGMGR_ALLOW_LIVE_CONTAINER_TEST") != "1" {
		t.Skip("set PKGMGR_ALLOW_LIVE_CONTAINER_TEST=1 inside an ephemeral Fedora container")
	}
	caps := backend.DetectSystem()
	if !caps.HasDnf {
		t.Skip("dnf not available")
	}

	ctx := context.Background()
	hist, err := history.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := NewProvider(Options{HistoryStore: hist, Caps: caps})

	inst, err := p.ListInstalled(ctx)
	if err != nil || len(inst) < 10 {
		t.Fatalf("ListInstalled failed: len=%d err=%v", len(inst), err)
	}
	info, err := p.Inspect(ctx, backend.PkgKey{Backend: "dnf", Repo: "fedora", Scope: "system", Name: "bash"})
	if err != nil || !info.DetailLoaded || !info.Installed {
		t.Fatalf("Inspect bash failed: %+v err=%v", info, err)
	}
	repos, err := p.ListRepos(ctx)
	if err != nil || len(repos) < 1 {
		t.Fatalf("ListRepos failed: %+v err=%v", repos, err)
	}
	avail, err := p.ListAvailable(ctx)
	if err != nil || len(avail) < 50 {
		t.Fatalf("ListAvailable failed: len=%d err=%v", len(avail), err)
	}
}
