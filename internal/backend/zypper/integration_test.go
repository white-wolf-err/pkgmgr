//go:build integration

package zypper

import (
	"context"
	"os"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

func TestLiveZypperContainerFlow(t *testing.T) {
	if os.Getenv("PKGMGR_ALLOW_LIVE_CONTAINER_TEST") != "1" {
		t.Skip("set PKGMGR_ALLOW_LIVE_CONTAINER_TEST=1 inside an ephemeral openSUSE container")
	}
	caps := backend.DetectSystem()
	if !caps.HasZypper {
		t.Skip("zypper not available")
	}
	ctx := context.Background()
	p := NewProvider(Options{Caps: caps})

	repos, err := p.ListRepos(ctx)
	if err != nil || len(repos) < 1 {
		t.Fatalf("ListRepos failed: %+v err=%v", repos, err)
	}
	inst, err := p.ListInstalled(ctx)
	if err != nil || len(inst) < 10 {
		t.Fatalf("ListInstalled failed: len=%d err=%v", len(inst), err)
	}
	info, err := p.Inspect(ctx, backend.PkgKey{Backend: "zypper", Repo: "repo-oss", Scope: "system", Name: "bash"})
	if err != nil || !info.DetailLoaded || !info.Installed {
		t.Fatalf("Inspect bash failed: %+v err=%v", info, err)
	}
	_, _ = p.ListUpdates(ctx)
}
