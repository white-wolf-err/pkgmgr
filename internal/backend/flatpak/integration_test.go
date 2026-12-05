//go:build integration

package flatpak

import (
	"context"
	"os"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

func TestLiveHostFlatpakReadOnlyFlow(t *testing.T) {
	if os.Getenv("PKGMGR_ALLOW_LIVE_HOST_READONLY") != "1" {
		t.Skip("set PKGMGR_ALLOW_LIVE_HOST_READONLY=1 to verify read-only Flatpak queries on host")
	}
	caps := backend.DetectSystem()
	if !caps.HasFlatpak {
		t.Skip("flatpak not installed on host")
	}

	ctx := context.Background()
	p := NewProvider(Options{Caps: caps})
	repos, err := p.ListRepos(ctx)
	if err != nil {
		t.Fatalf("ListRepos failed: %v", err)
	}
	inst, err := p.ListInstalled(ctx)
	if err != nil {
		t.Fatalf("ListInstalled failed: %v", err)
	}
	avail, err := p.ListAvailable(ctx)
	if err != nil {
		t.Fatalf("ListAvailable failed: %v", err)
	}
	ups, err := p.ListUpdates(ctx)
	if err != nil {
		t.Fatalf("ListUpdates failed: %v", err)
	}
	t.Logf("Flatpak host summary: remotes=%d installed=%d available=%d updates=%d", len(repos), len(inst), len(avail), len(ups))
	if len(inst) > 0 {
		info, err := p.Inspect(ctx, inst[0].Key)
		if err != nil || !info.DetailLoaded {
			t.Fatalf("Inspect(%s) failed: %+v err=%v", inst[0].Key.String(), info, err)
		}
	}
}
