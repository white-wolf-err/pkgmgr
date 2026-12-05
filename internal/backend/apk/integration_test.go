//go:build integration

package apk

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/history"
)

func TestLiveAlpineContainerFlow(t *testing.T) {
	if os.Getenv("PKGMGR_ALLOW_LIVE_CONTAINER_TEST") != "1" {
		t.Skip("set PKGMGR_ALLOW_LIVE_CONTAINER_TEST=1 inside an ephemeral Alpine container")
	}
	caps := backend.DetectSystem()
	if !caps.HasApk {
		t.Skip("apk not available")
	}

	ctx := context.Background()
	hist, err := history.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := NewProvider(Options{HistoryStore: hist, Caps: caps})

	avail, err := p.ListAvailable(ctx)
	if err != nil || len(avail) == 0 {
		t.Fatalf("ListAvailable failed: len=%d err=%v", len(avail), err)
	}
	inst, err := p.ListInstalled(ctx)
	if err != nil || len(inst) == 0 {
		t.Fatalf("ListInstalled failed: len=%d err=%v", len(inst), err)
	}
	info, err := p.Inspect(ctx, backend.PkgKey{Backend: "apk", Repo: "alpine", Scope: "system", Name: "busybox"})
	if err != nil || !info.DetailLoaded || !info.Installed {
		t.Fatalf("Inspect busybox failed: %+v err=%v", info, err)
	}

	// Real DryRun + Install + Verify + Remove jq inside ephemeral container.
	act := []backend.TxAction{{Op: backend.OpInstall, Pkg: backend.Package{Key: backend.PkgKey{Backend: "apk", Repo: "alpine", Scope: "system", Name: "jq"}}}}
	dry, err := p.DryRun(ctx, act, false)
	if err != nil || len(dry.BlockingErrors) > 0 || len(dry.Items) == 0 {
		t.Fatalf("DryRun jq failed: %+v err=%v", dry, err)
	}
	specs, err := p.BuildTx(act, false, false)
	if err != nil || len(specs) != 1 {
		t.Fatalf("BuildTx jq failed: %+v err=%v", specs, err)
	}
	if out, err := exec.Command(specs[0].Name, specs[0].Args...).CombinedOutput(); err != nil {
		t.Fatalf("apk add jq failed: %v\n%s", err, string(out))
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
		t.Fatalf("expected jq in ListInstalled after apk add")
	}

	remSpecs, err := p.BuildTx([]backend.TxAction{{Op: backend.OpRemove, Pkg: backend.Package{Key: backend.PkgKey{Backend: "apk", Name: "jq"}}}}, false, false)
	if err != nil || len(remSpecs) != 1 {
		t.Fatalf("BuildTx remove failed: %+v err=%v", remSpecs, err)
	}
	if out, err := exec.Command(remSpecs[0].Name, remSpecs[0].Args...).CombinedOutput(); err != nil {
		t.Fatalf("apk del jq failed: %v\n%s", err, string(out))
	}

	repos, err := p.ListRepos(ctx)
	if err != nil || len(repos) < 1 {
		t.Fatalf("ListRepos failed: %+v err=%v", repos, err)
	}
}
