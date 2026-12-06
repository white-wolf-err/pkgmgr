package snap

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/white-wolf-err/rig/internal/backend"
)

func TestSnapParsersStoreAndBuildTx(t *testing.T) {
	listRaw := `Name      Version   Rev    Tracking       Publisher   Notes
core22    20240823  1612   latest/stable  canonical*  base
firefox   132.0-1   5134   latest/stable  mozilla*    -
`
	inst := parseSnapList(listRaw)
	if len(inst) != 2 || !inst[0].Protected || inst[1].Protected || inst[1].Key.Name != "firefox" {
		t.Fatalf("unexpected parseSnapList: %+v", inst)
	}

	refRaw := `Name     Version  Rev   Size   Publisher  Notes
firefox  133.0-1  5200  275MB  mozilla*   -
`
	ups := parseSnapRefreshList(refRaw, map[string]string{"firefox": "132.0-1"})
	if len(ups) != 1 || ups[0].CurrentVersion != "132.0-1" || ups[0].NewVersion != "133.0-1" || ups[0].DownloadSize == 0 {
		t.Fatalf("unexpected parseSnapRefreshList: %+v", ups)
	}

	infoRaw := `name:      firefox
summary:   Mozilla Firefox web browser
publisher: Mozilla
store-url: https://snapcraft.io/firefox
license:   MPL-2.0
installed: 132.0-1 (5134) 288MB -
`
	info := parseSnapInfo(infoRaw, backend.Package{Key: backend.PkgKey{Backend: "snap", Repo: "snap", Name: "firefox"}})
	if !info.DetailLoaded || !info.Installed || info.InstalledVersion != "132.0-1" {
		t.Fatalf("unexpected parseSnapInfo: %+v", info)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[{"name":"code","snap":{"title":"Visual Studio Code","summary":"Code editing. Redefined.","version":"1.95.0"},"revision":{"version":"1.95.0","confinement":"classic","download":{"size":120000000}}}]}`))
	}))
	defer srv.Close()

	sock := filepath.Join(t.TempDir(), "snapd.socket")
	_ = os.WriteFile(sock, nil, 0o600)
	p := NewProvider(Options{
		StoreURL:   srv.URL,
		SocketPath: sock,
		Caps:       backend.SystemCapabilities{HasSnap: true},
	})
	if !p.Available(context.Background()) {
		t.Fatalf("expected Available=true when snap binary + socket present")
	}
	res, err := parseStoreFind(strings.NewReader(`{"results":[{"name":"code","snap":{"title":"VS Code","summary":"Editor"},"revision":{"version":"1.95","confinement":"classic"}}]}`))
	if err != nil || len(res) != 1 || res[0].ExtendedData != "classic" {
		t.Fatalf("unexpected parseStoreFind: %+v err=%v", res, err)
	}
	specs, err := p.BuildTx([]backend.TxAction{{Op: backend.OpInstall, Pkg: res[0]}}, false, false)
	if err != nil || len(specs) != 1 || !strings.Contains(specs[0].CommandLine(), "snap install --classic code") {
		t.Fatalf("unexpected BuildTx for classic snap: %+v err=%v", specs, err)
	}

	// Disabled revision parsing & cache cleanup.
	allListRaw := `Name      Version   Rev    Tracking       Publisher   Notes
core22    20240823  1612   latest/stable  canonical*  base,disabled
core22    20241119  1663   latest/stable  canonical*  base
firefox   132.0-1   5134   latest/stable  mozilla*    disabled
firefox   133.0-1   5200   latest/stable  mozilla*    -
`
	revs := parseSnapDisabledRevisions(allListRaw)
	if len(revs) != 2 || revs[0].Name != "core22" || revs[0].Rev != "1612" || revs[1].Name != "firefox" || revs[1].Rev != "5134" {
		t.Fatalf("unexpected parseSnapDisabledRevisions: %+v", revs)
	}
	pClean := NewProvider(Options{
		SocketPath: sock,
		Caps:       backend.SystemCapabilities{HasSnap: true},
		RunCmd: func(_ context.Context, _ []string, _ string, _ ...string) (string, string, int, error) {
			return allListRaw, "", 0, nil
		},
	})
	cleanSpecs, err := pClean.BuildCleanupCacheMode(backend.CacheCleanSmart, false)
	if err != nil || len(cleanSpecs) != 2 ||
		!strings.Contains(cleanSpecs[0].CommandLine(), "snap remove core22 --revision=1612") ||
		!strings.Contains(cleanSpecs[1].CommandLine(), "snap remove firefox --revision=5134") {
		t.Fatalf("unexpected snap BuildCleanupCacheMode: %+v err=%v", cleanSpecs, err)
	}
	if _, err := pClean.BuildCleanupOrphans(nil, false); err == nil {
		t.Fatalf("expected informational error from snap BuildCleanupOrphans")
	}
	pNoDisabled := NewProvider(Options{
		SocketPath: sock,
		Caps:       backend.SystemCapabilities{HasSnap: true},
		RunCmd: func(_ context.Context, _ []string, _ string, _ ...string) (string, string, int, error) {
			return listRaw, "", 0, nil
		},
	})
	if _, err := pNoDisabled.BuildCleanupCache(false); err == nil || !strings.Contains(err.Error(), "no disabled snap") {
		t.Fatalf("expected no disabled snap revisions error, got err=%v", err)
	}
}

func TestSnapRefreshProseInspectConfinementAndRunCmd(t *testing.T) {
	// "All snaps up to date." must NOT be misparsed as an update item.
	if ups := parseSnapRefreshList("All snaps up to date.\n", nil); len(ups) != 0 {
		t.Fatalf("expected 0 updates for 'All snaps up to date.', got %+v", ups)
	}
	if ups := parseSnapRefreshList("error: cannot list updates\n", nil); len(ups) != 0 {
		t.Fatalf("expected 0 updates for prose error line, got %+v", ups)
	}

	// Uninstalled classic snap info with description + channels must parse Version, DownloadSize, classic.
	classicInfo := `name:      code
summary:   Code editing. Redefined.
publisher: Visual Studio Code (vscode)
license:   MIT
description: |
  Visual Studio Code editor.
  name: should-not-override
channels:
  latest/stable:    1.95.0 2024-11-01 (174) 120MB classic
  latest/candidate: ↑
`
	sock := filepath.Join(t.TempDir(), "snapd.socket")
	_ = os.WriteFile(sock, nil, 0o600)
	var called []string
	p := NewProvider(Options{
		SocketPath: sock,
		Caps:       backend.SystemCapabilities{HasSnap: true},
		RunCmd: func(_ context.Context, _ []string, name string, args ...string) (string, string, int, error) {
			cmd := name + " " + strings.Join(args, " ")
			called = append(called, cmd)
			switch {
			case strings.Contains(cmd, "snap list --unicode=never"):
				return "Name Version Rev Tracking Publisher Notes\nfirefox 132.0-1 5134 latest/stable mozilla* -\n", "", 0, nil
			case strings.Contains(cmd, "snap refresh --list"):
				return "All snaps up to date.\n", "", 0, nil
			case strings.Contains(cmd, "snap info code"):
				return classicInfo, "", 0, nil
			default:
				return "", "", 0, nil
			}
		},
	})

	ctx := context.Background()
	inst, err := p.ListInstalled(ctx)
	if err != nil || len(inst) != 1 || inst[0].Key.Name != "firefox" {
		t.Fatalf("ListInstalled via RunCmd failed: %+v err=%v", inst, err)
	}
	ups, err := p.ListUpdates(ctx)
	if err != nil || len(ups) != 0 {
		t.Fatalf("ListUpdates expected 0 updates on 'All snaps up to date.', got %+v err=%v", ups, err)
	}
	info, err := p.Inspect(ctx, backend.PkgKey{Backend: "snap", Repo: "snap", Scope: "system", Name: "code"})
	if err != nil || info.Key.Name != "code" || info.Version != "1.95.0" || info.DownloadSize == 0 || info.ExtendedData != "classic" {
		t.Fatalf("unexpected classic Snap Inspect: %+v err=%v", info, err)
	}
	dry, err := p.DryRun(ctx, []backend.TxAction{{Op: backend.OpInstall, Pkg: backend.Package{Key: info.Key}}}, false)
	if err != nil || len(dry.Warnings) == 0 || !strings.Contains(dry.Warnings[0], "--classic") {
		t.Fatalf("expected --classic confinement warning in DryRun, got %+v err=%v", dry, err)
	}
	if len(called) < 4 {
		t.Fatalf("expected all snap commands routed through p.opts.RunCmd, got %v", called)
	}
}
