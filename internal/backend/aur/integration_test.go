//go:build integration

package aur

import (
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/backend/arch"
	"github.com/white-wolf-err/rig/internal/cache"
	"github.com/white-wolf-err/rig/internal/search"
)

// TestLiveHostArchBasedReadOnlyFlow verifies real Arch / Omarchy / AUR read-only
// discovery, search indexing, metadata caching, Inspect, and -Rns DryRun without
// mutating host state.
func TestLiveHostArchBasedReadOnlyFlow(t *testing.T) {
	if os.Getenv("RIG_ALLOW_LIVE_HOST_READONLY") != "1" {
		t.Skip("set RIG_ALLOW_LIVE_HOST_READONLY=1 for read-only Arch-based host verification")
	}

	ctx := context.Background()
	caps := backend.DetectSystem()
	if !caps.HasPacman || (!caps.HasYay && !caps.HasParu) {
		t.Skipf("requires pacman + yay/paru on host (got pacman=%v yay=%v paru=%v)", caps.HasPacman, caps.HasYay, caps.HasParu)
	}

	tmpCache := t.TempDir()
	store, err := cache.NewStore(tmpCache)
	if err != nil {
		t.Fatalf("cache store: %v", err)
	}

	archProv := arch.NewProvider(arch.Options{
		CheckupdatesDB: store.CheckupdatesDBDir(),
		Caps:           caps,
	})
	aurProv := NewProvider(Options{
		CacheDir: tmpCache,
		Caps:     caps,
	})
	mp := backend.NewMultiProvider(archProv, aurProv)

	start := time.Now()
	avail, err := mp.ListAvailable(ctx)
	if err != nil {
		t.Fatalf("ListAvailable failed: %v", err)
	}
	t.Logf("ListAvailable loaded %d packages in %s", len(avail), time.Since(start).Round(time.Millisecond))

	var hasPacmanPkg, hasAURPkg bool
	for _, p := range avail {
		if p.Key.Backend == "pacman" {
			hasPacmanPkg = true
		}
		if p.Key.Backend == "aur" && p.Key.Name == "yay-bin" {
			hasAURPkg = true
		}
	}
	if !hasPacmanPkg || !hasAURPkg {
		t.Fatalf("expected both pacman (%v) and aur/yay-bin (%v) in catalog", hasPacmanPkg, hasAURPkg)
	}

	idxStart := time.Now()
	idx := search.NewIndex(avail)
	matches := idx.Search(ctx, "yay-bin", search.FilterOptions{Repo: "aur"})
	t.Logf("Indexed %d packages and searched 'yay-bin' in %s (matches=%d)", idx.Len(), time.Since(idxStart).Round(time.Millisecond), len(matches))
	if len(matches) == 0 || avail[matches[0].Index].Key.Name != "yay-bin" {
		t.Fatalf("expected yay-bin first match in aur filter, got %+v", matches)
	}

	inst, err := mp.ListInstalled(ctx)
	if err != nil || len(inst) == 0 {
		t.Fatalf("ListInstalled failed: len=%d err=%v", len(inst), err)
	}
	var aurInstalled *backend.Package
	for i := range inst {
		if inst[i].Key.Repo == "aur" {
			if aurInstalled == nil || (aurInstalled.InstalledSize == 0 && inst[i].InstalledSize > 0) {
				aurInstalled = &inst[i]
			}
			if aurInstalled.InstalledSize > 0 {
				break
			}
		}
	}
	t.Logf("Installed count=%d; sample AUR installed=%v", len(inst), aurInstalled != nil)

	ups, err := mp.ListUpdates(ctx)
	if err != nil {
		t.Fatalf("ListUpdates failed: %v", err)
	}
	t.Logf("Pending updates (repo+AUR): %d", len(ups))

	// Inspect official, uninstalled AUR, and (if present) installed AUR package.
	pacInfo, err := mp.Inspect(ctx, backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "pacman"})
	if err != nil || pacInfo.FileCount == 0 || pacInfo.InstallScript == "" {
		t.Fatalf("Inspect pacman failed: %+v err=%v", pacInfo, err)
	}
	aurInfo, err := mp.Inspect(ctx, backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"})
	if err != nil || !aurInfo.DetailLoaded || aurInfo.Maintainer == "" {
		t.Fatalf("Inspect aur/yay-bin failed: %+v err=%v", aurInfo, err)
	}
	if aurInstalled != nil {
		instAurInfo, err := mp.Inspect(ctx, aurInstalled.Key)
		if err != nil || !instAurInfo.Installed || !instAurInfo.DetailLoaded {
			t.Fatalf("Inspect installed AUR %s failed: %+v err=%v", aurInstalled.Key.Name, instAurInfo, err)
		}
		if aurInstalled.InstalledSize > 0 && instAurInfo.FileCount == 0 {
			t.Fatalf("Inspect installed non-empty AUR %s had FileCount=0: %+v", aurInstalled.Key.Name, instAurInfo)
		}
	}

	// Verify -Rns DryRun works without pacman '--nosave and --print' blocker!
	dry, err := mp.DryRun(ctx, []backend.TxAction{
		{Op: backend.OpRemove, Pkg: inst[0], RemoveFlags: "-Rns"},
		{Op: backend.OpInstall, Pkg: backend.Package{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"}}},
	}, true)
	if err != nil {
		t.Fatalf("DryRun failed: %v", err)
	}
	for _, bErr := range dry.BlockingErrors {
		if strings.Contains(bErr, "--nosave") {
			t.Fatalf("regression: --nosave + --print error in DryRun: %v", dry.BlockingErrors)
		}
	}

	// Verify catalog.gob round-trip at full 110k+ scale.
	saveStart := time.Now()
	if err := store.Save(cache.CatalogSnapshot{
		CreatedAt: time.Now().UTC(),
		DistroID:  caps.OS.ID,
		Available: avail,
		Installed: inst,
		Updates:   ups,
	}); err != nil {
		t.Fatalf("cache Save failed: %v", err)
	}
	snap, ok, err := store.Load()
	if err != nil || !ok || len(snap.Available) != len(avail) {
		t.Fatalf("cache Load failed: ok=%v len=%d err=%v", ok, len(snap.Available), err)
	}
	t.Logf("catalog.gob save+load (%d pkgs) took %s", len(avail), time.Since(saveStart).Round(time.Millisecond))
}

// TestContainerAURFlow exercises AUR metadata decoding, pacman -T dependency probing,
// -Rns DryRun flag sanitization, and MultiProvider wiring inside an ephemeral Arch container.
func TestContainerAURFlow(t *testing.T) {
	if os.Getenv("RIG_ALLOW_LIVE_CONTAINER_TEST") != "1" {
		t.Skip("set RIG_ALLOW_LIVE_CONTAINER_TEST=1 inside ephemeral Podman container")
	}

	ctx := context.Background()
	caps := backend.DetectSystem()
	if !caps.HasPacman {
		t.Fatalf("pacman not found inside container")
	}

	// Create a fake helper binary on PATH in a temp dir to exercise helper discovery & BuildTx.
	binDir := t.TempDir()
	fakeYay := filepath.Join(binDir, "yay")
	script := "#!/bin/sh\nif [ \"$1\" = \"-Qua\" ]; then\n  echo 'demo-aur 1.0-1 -> 1.1-1 [1d]'\n  exit 0\nfi\nif [ \"$1\" = \"-Sl\" ]; then\n  echo 'aur demo-aur unknown-version'\n  exit 0\nfi\nexit 0\n"
	if err := os.WriteFile(fakeYay, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake yay: %v", err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
	caps.HasYay = true

	var gzBuf bytes.Buffer
	zw := gzip.NewWriter(&gzBuf)
	_, _ = zw.Write([]byte(`[{"ID":1,"Name":"demo-aur","PackageBase":"demo-aur","Version":"1.1-1","Description":"Demo AUR pkg","NumVotes":42,"Popularity":1.5,"Maintainer":"tester","Depends":["bash"],"MakeDepends":["git"]}]`))
	_ = zw.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(gzBuf.Bytes())
	}))
	defer srv.Close()

	archProv := arch.NewProvider(arch.Options{Caps: caps})
	aurProv := NewProvider(Options{
		CacheDir: t.TempDir(),
		MetaURL:  srv.URL,
		Caps:     caps,
	})
	mp := backend.NewMultiProvider(archProv, aurProv)

	avail, err := mp.ListAvailable(ctx)
	if err != nil {
		t.Fatalf("MultiProvider ListAvailable failed: %v", err)
	}
	var foundAUR bool
	for _, p := range avail {
		if p.Key.Backend == "aur" && p.Key.Name == "demo-aur" {
			foundAUR = true
			break
		}
	}
	if !foundAUR {
		t.Fatalf("expected aur/demo-aur in container MultiProvider catalog")
	}

	ups, err := mp.ListUpdates(ctx)
	if err != nil {
		t.Fatalf("ListUpdates failed: %v", err)
	}
	var foundAURUpd bool
	for _, u := range ups {
		if u.Key.Backend == "aur" && u.Key.Name == "demo-aur" {
			foundAURUpd = true
			break
		}
	}
	if !foundAURUpd {
		t.Fatalf("expected aur/demo-aur in container ListUpdates, got %+v", ups)
	}

	// Verify -Rns DryRun against real pacman inside container (no --nosave + --print error!).
	inst, err := mp.ListInstalled(ctx)
	if err != nil || len(inst) == 0 {
		t.Fatalf("ListInstalled failed: %v", err)
	}
	dry, err := mp.DryRun(ctx, []backend.TxAction{{Op: backend.OpRemove, Pkg: inst[0], RemoveFlags: "-Rns"}}, true)
	if err != nil {
		t.Fatalf("DryRun -Rns failed: %v", err)
	}
	for _, bErr := range dry.BlockingErrors {
		if strings.Contains(bErr, "--nosave") {
			t.Fatalf("regression: --nosave + --print error: %v", dry.BlockingErrors)
		}
	}
}
