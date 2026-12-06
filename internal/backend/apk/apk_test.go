package apk

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/white-wolf-err/rig/internal/backend"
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
	smartSpecs, err := p.BuildCleanupCacheMode(backend.CacheCleanSmart, false)
	if err != nil || len(smartSpecs) != 1 || !strings.Contains(smartSpecs[0].CommandLine(), "apk cache clean") {
		t.Fatalf("unexpected APK smart cache clean: %+v err=%v", smartSpecs, err)
	}
	fullSpecs, err := p.BuildCleanupCacheMode(backend.CacheCleanFull, false)
	if err != nil || len(fullSpecs) != 1 || !strings.Contains(fullSpecs[0].CommandLine(), "apk cache purge") {
		t.Fatalf("unexpected APK full cache clean: %+v err=%v", fullSpecs, err)
	}

	// Verify multi-word SPDX licenses in parseApkList and Inspect on uninstalled pkgs (rc=1 with stdout).
	spdxRaw := "ca-certificates-bundle-20261020-r0 x86_64 {ca-certificates} (MPL-2.0 AND MIT) [installed]\n" +
		"musl-utils-1.2.6-r7 x86_64 {musl} (MIT AND BSD-2-Clause AND GPL-2.0-or-later) [installed]\n"
	spdxPkgs := parseApkList(spdxRaw)
	if len(spdxPkgs) != 2 || len(spdxPkgs[0].Licenses) != 1 || spdxPkgs[0].Licenses[0] != "MPL-2.0 AND MIT" ||
		len(spdxPkgs[1].Licenses) != 1 || spdxPkgs[1].Licenses[0] != "MIT AND BSD-2-Clause AND GPL-2.0-or-later" {
		t.Fatalf("expected multi-word SPDX licenses preserved in parseApkList, got %+v", spdxPkgs)
	}

	pInspect := NewProvider(Options{
		Caps: backend.SystemCapabilities{HasApk: true},
		RunCmd: func(_ context.Context, _ []string, _ string, args ...string) (string, string, int, error) {
			joined := strings.Join(args, " ")
			switch joined {
			case "info -a jq":
				return "jq-1.8.2-r0 description:\nJSON processor\n\njq-1.8.2-r0 webpage:\nhttps://jqlang.github.io/jq/\n\njq-1.8.2-r0 installed size:\n343 KiB\n\njq-1.8.2-r0 license:\nMIT\n", "", 1, nil
			case "list jq":
				return "jq-1.8.2-r0 x86_64 {jq} (MIT)\n", "", 0, nil
			case "info -e jq":
				return "", "", 1, nil
			case "info -a nonexistent":
				return "", "ERROR: nonexistent: Could not find package", 1, nil
			default:
				return "", "", 0, nil
			}
		},
	})
	jqInfo, err := pInspect.Inspect(context.Background(), backend.PkgKey{Backend: "apk", Repo: "alpine", Scope: "system", Name: "jq"})
	if err != nil || !jqInfo.DetailLoaded || jqInfo.Installed || jqInfo.Version != "1.8.2-r0" || jqInfo.Architecture != "x86_64" || len(jqInfo.Licenses) != 1 || jqInfo.Licenses[0] != "MIT" {
		t.Fatalf("expected uninstalled apk Inspect (rc=1 with stanza) to populate Version/Arch/Licenses, got %+v err=%v", jqInfo, err)
	}
	if _, err := pInspect.Inspect(context.Background(), backend.PkgKey{Backend: "apk", Name: "nonexistent"}); err == nil {
		t.Fatal("expected error for nonexistent apk package")
	}
}
