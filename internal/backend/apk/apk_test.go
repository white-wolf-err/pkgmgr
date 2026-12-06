package apk

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

func TestAPKParsersAndReorder(t *testing.T) {
	listRaw := `
alpine-baselayout-3.8.0-r0 x86_64 {alpine-baselayout} (GPL-2.0-only) [installed]
7zip-26.06-r0 x86_64 {7zip} (LGPL-2.0-only)
`
	pkgs := parseApkList(listRaw)
	if len(pkgs) != 2 || !pkgs[0].Installed || pkgs[0].Key.Name != "alpine-baselayout" || pkgs[0].Version != "3.8.0-r0" {
		t.Fatalf("unexpected parseApkList: %+v", pkgs)
	}
	if pkgs[1].Installed || pkgs[1].Key.Name != "7zip" {
		t.Fatalf("unexpected second entry: %+v", pkgs[1])
	}

	updRaw := "busybox-1.38.0-r8               < 1.38.0-r9\n"
	ups := parseApkVersionUpdates(updRaw)
	if len(ups) != 1 || ups[0].Key.Name != "busybox" || ups[0].CurrentVersion != "1.38.0-r8" || ups[0].NewVersion != "1.38.0-r9" {
		t.Fatalf("unexpected parseApkVersionUpdates: %+v", ups)
	}

	infoRaw := `busybox-1.38.0-r9 description:
Size optimized toolbox of many common UNIX utilities

busybox-1.38.0-r9 webpage:
https://busybox.net/

busybox-1.38.0-r9 installed size:
802 KiB

busybox-1.38.0-r9 depends on:
so:libc.musl-x86_64.so.1

busybox-1.38.0-r9 contains:
bin/busybox
etc/securetty
`
	info := parseApkInfo(infoRaw, backend.Package{Key: backend.PkgKey{Backend: "apk", Name: "busybox"}})
	if !info.DetailLoaded || info.URL != "https://busybox.net/" || info.InstalledSize == 0 || info.FileCount != 2 || len(info.Binaries) != 1 {
		t.Fatalf("unexpected parseApkInfo: %+v", info)
	}

	sim := parseApkSimulate("(1/2) Installing jq (1.7.1-r0)\n(2/2) Installing oniguruma (6.9.9-r0)\n")
	if len(sim) != 2 || sim[0].Action != "install" || sim[0].Key.Name != "jq" {
		t.Fatalf("unexpected parseApkSimulate: %+v", sim)
	}

	reposFile := filepath.Join(t.TempDir(), "repositories")
	orig := "# Main repo\nhttps://cdn.alpinelinux.org/v3.25/main\nhttps://cdn.alpinelinux.org/v3.25/community\n"
	if err := os.WriteFile(reposFile, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	p := NewProvider(Options{ReposPath: reposFile, Caps: backend.SystemCapabilities{HasApk: true}})
	diff, err := p.PreviewReorder(context.Background(), []string{
		"https://cdn.alpinelinux.org/v3.25/community",
		"https://cdn.alpinelinux.org/v3.25/main",
	})
	if err != nil || !strings.Contains(diff.UnifiedDiff, "# Main repo") && !strings.Contains(string(diff.NewContent), "# Main repo") {
		t.Fatalf("PreviewReorder failed: err=%v diff=%+v", err, diff)
	}
	if err := p.ApplyReorder(context.Background(), diff); err != nil {
		t.Fatalf("ApplyReorder failed: %v", err)
	}
	reAll, err := p.BuildReinstall(nil, false)
	if err != nil || len(reAll) != 1 || !strings.Contains(reAll[0].CommandLine(), "apk fix --reinstall --no-interactive") {
		t.Fatalf("unexpected APK BuildReinstall all: %+v err=%v", reAll, err)
	}
	reOne, err := p.BuildReinstall([]string{"busybox"}, true)
	if err != nil || len(reOne) != 1 || !strings.Contains(reOne[0].CommandLine(), "apk fix --reinstall busybox") {
		t.Fatalf("unexpected APK BuildReinstall interactive: %+v err=%v", reOne, err)
	}
}
