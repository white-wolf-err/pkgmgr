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
)

func gzipBytes(t *testing.T, raw string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write([]byte(raw)); err != nil {
		t.Fatalf("gzip write: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("gzip close: %v", err)
	}
	return buf.Bytes()
}

func TestParseMetaGzipAndRPC(t *testing.T) {
	sample := `[
{"ID":1,"Name":"yay-bin","PackageBase":"yay-bin","Version":"13.1.0-1","Description":"Pre-compiled yay","URL":"https://github.com/Jguer/yay","NumVotes":372,"Popularity":3.45,"OutOfDate":null,"Maintainer":"jguer","FirstSubmitted":1480797374,"LastModified":1793216733,"Depends":["pacman>6.1","git"],"License":["GPL-3.0-or-later"],"Keywords":["AUR","helper"]},
{"ID":2,"Name":"stale-pkg","PackageBase":"stale-pkg","Version":"0.1.0-1","Description":"Stale package","NumVotes":2,"Popularity":0.01,"OutOfDate":1765000000,"Maintainer":""}
]`
	entries, err := parseMetaGzip(bytes.NewReader(gzipBytes(t, sample)))
	if err != nil {
		t.Fatalf("parseMetaGzip failed: %v", err)
	}
	if len(entries) != 2 || entries[0].Name != "yay-bin" || entries[0].NumVotes != 372 {
		t.Fatalf("unexpected entries: %+v", entries)
	}
	full := metaEntryToFullPackage(entries[0])
	if full.Key.Backend != "aur" || full.Key.Repo != "aur" || !full.DetailLoaded || full.Maintainer != "jguer" || len(full.DependsOn) != 2 {
		t.Fatalf("unexpected full package: %+v", full)
	}
	stale := metaEntryToFullPackage(entries[1])
	if stale.OutOfDate == "" || stale.Maintainer != "" {
		t.Fatalf("expected OutOfDate populated and empty Maintainer: %+v", stale)
	}

	rpcRaw := `{"type":"multiinfo","resultcount":1,"results":[{"Name":"paru","PackageBase":"paru","Version":"2.2.1-1","Description":"Feature packed AUR helper","NumVotes":1279,"Popularity":20.04,"Maintainer":"Morganamilo"}]}`
	rpcEntry, ok, err := parseAURRPCInfo(strings.NewReader(rpcRaw))
	if err != nil || !ok || rpcEntry.Name != "paru" || rpcEntry.NumVotes != 1279 {
		t.Fatalf("parseAURRPCInfo failed: ok=%v err=%v entry=%+v", ok, err, rpcEntry)
	}

	// Truncated JSON array missing closing ']' must fail validation.
	truncated := `[{"ID":1,"Name":"yay-bin","Version":"13.1.0-1"}`
	if _, err := parseMetaGzip(bytes.NewReader(gzipBytes(t, truncated))); err == nil {
		t.Fatalf("expected parseMetaGzip to reject truncated JSON array missing closing ]")
	}
}

func TestParseHelperSlUpdatesAndInfo(t *testing.T) {
	sl := "aur 010editor unknown-version\naur yay-bin 13.1.0-1\n"
	pkgs := parseHelperSl(sl)
	if len(pkgs) != 2 || pkgs[0].Version != "" || pkgs[1].Version != "13.1.0-1" {
		t.Fatalf("unexpected parseHelperSl: %+v", pkgs)
	}

	qua := `
zsh-antidote 2.3.0-1 -> 2.4.0-1 [2d22h]
luciole-git 0.1.0.r575.g27d64dc1a-1 -> latest-commit
custom-aur 1.0-1 -> 1.1-1 [ignored]
`
	ups := parseHelperUpdates(qua)
	if len(ups) != 3 {
		t.Fatalf("expected 3 AUR updates, got %d", len(ups))
	}
	if ups[0].Ignored || ups[0].NewVersion != "2.4.0-1" || ups[0].Key.Backend != "aur" {
		t.Fatalf("unexpected first update (age tag must not trigger ignored): %+v", ups[0])
	}
	if !ups[2].Ignored {
		t.Fatalf("expected third update flagged ignored")
	}

	infoRaw := `Repository                    : aur
Name                          : yay-bin
Version                       : 13.1.0-1
Description                   : Yet another yogurt.
URL                           : https://github.com/Jguer/yay
Licenses                      : GPL-3.0-or-later
Provides                      : yay
Depends On                    : pacman>6.1  git
Optional Deps                 : sudo  doas
Make Deps                     : None
Check Deps                    : None
Conflicts With                : yay
AUR URL                       : https://aur.archlinux.org/packages/yay-bin
First Submitted               : Sat 03 Dec 2016 08:36:14 PM IST
Keywords                      : AUR  go  helper
Last Modified                 : Wed 28 Oct 2026 07:45:33 PM IST
Maintainer                    : jguer
Popularity                    : 3.459637
Votes                         : 372
Out-of-date                   : No
`
	parsed := parseHelperInfo(infoRaw, backend.Package{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"}})
	if !parsed.DetailLoaded || parsed.Maintainer != "jguer" || parsed.Votes != 372 || parsed.OutOfDate != "" || len(parsed.Keywords) != 3 {
		t.Fatalf("unexpected parseHelperInfo: %+v", parsed)
	}
}

func TestProviderMetaCacheETagAndBuildTx(t *testing.T) {
	payload := `[{"ID":1,"Name":"yay-bin","PackageBase":"yay-bin","Version":"13.1.0-1","Description":"AUR helper","NumVotes":372,"Popularity":3.45,"Maintainer":"jguer","MakeDepends":["go"]}]`
	gz := gzipBytes(t, payload)

	reqs := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs++
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write(gz)
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	p := NewProvider(Options{
		CacheDir:           cacheDir,
		MetaURL:            srv.URL,
		Caps:               backend.SystemCapabilities{HasPacman: true, HasYay: true, HasParu: true},
		HelperPref:         "yay",
		AllowWithoutHelper: true,
		GetEUID:            func() int { return 1000 },
	})

	ctx := context.Background()
	entries, err := p.loadMetaEntries(ctx)
	if err != nil || len(entries) != 1 || entries[0].Name != "yay-bin" {
		t.Fatalf("loadMetaEntries failed: len=%d err=%v", len(entries), err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "aur-meta.json.gz")); err != nil {
		t.Fatalf("expected aur-meta.json.gz cached on disk: %v", err)
	}

	// Simulate TTL expiry and verify 304 ETag reuse.
	p.opts.MetaTTL = 0
	entries2, err := p.loadMetaEntries(ctx)
	if err != nil || len(entries2) != 1 || reqs != 2 {
		t.Fatalf("expected ETag 304 refresh path: len=%d reqs=%d err=%v", len(entries2), reqs, err)
	}

	p.mu.Lock()
	p.metaByName["yay-bin"] = entries[0]
	p.aurNames["yay-bin"] = struct{}{}
	p.mu.Unlock()

	if !p.HasPackage("yay-bin") || p.HasPackage("nonexistent") {
		t.Fatalf("HasPackage mismatch")
	}

	// BuildTx non-interactive yay vs paru.
	act := []backend.TxAction{{Op: backend.OpInstall, Pkg: backend.Package{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"}}}}
	specs, err := p.BuildTx(act, false, true)
	if err != nil || len(specs) != 1 {
		t.Fatalf("BuildTx yay failed: %+v err=%v", specs, err)
	}
	if specs[0].Name != "yay" || specs[0].NeedsRoot || !strings.Contains(specs[0].CommandLine(), "--answerdiff None") || !strings.Contains(specs[0].CommandLine(), "aur/yay-bin") {
		t.Fatalf("unexpected yay spec: %+v", specs[0])
	}

	p.SetHelperPref("paru")
	specsParu, err := p.BuildTx(act, false, false)
	if err != nil || len(specsParu) != 1 {
		t.Fatalf("BuildTx paru failed: %+v err=%v", specsParu, err)
	}
	if specsParu[0].Name != "paru" || specsParu[0].NeedsRoot || !specsParu[0].NeedsSudoAuth || !strings.Contains(specsParu[0].CommandLine(), "--skipreview") {
		t.Fatalf("unexpected paru spec: %+v", specsParu[0])
	}

	pRoot := NewProvider(Options{
		Caps:       backend.SystemCapabilities{HasPacman: true, HasYay: true},
		HelperPref: "yay",
		GetEUID:    func() int { return 0 },
	})
	if _, err := pRoot.BuildTx(act, false, true); err == nil || !strings.Contains(err.Error(), "cannot run as root") {
		t.Fatalf("expected root safety rejection for AUR builds, got err=%v", err)
	}

	// Missing AUR helper on Arch: still allows browse/remove, blocks install with actionable guidance.
	pNoHelper := NewProvider(Options{
		CacheDir:           cacheDir,
		MetaURL:            srv.URL,
		Caps:               backend.SystemCapabilities{OS: backend.OSRelease{ID: "arch"}, HasPacman: true},
		AllowWithoutHelper: true,
		GetEUID:            func() int { return 1000 },
	})
	if !pNoHelper.Available(ctx) || pNoHelper.HelperBinary() != "" {
		t.Fatalf("expected read-only AUR availability without helper")
	}
	dryNoHelper, err := pNoHelper.DryRun(ctx, act, true)
	if err != nil || len(dryNoHelper.BlockingErrors) == 0 || !strings.Contains(dryNoHelper.BlockingErrors[0], "No AUR helper") {
		t.Fatalf("expected blocking error on install without AUR helper, got %+v err=%v", dryNoHelper, err)
	}
	// Non-Arch distro: Available must be false even if AllowWithoutHelper is true.
	pNonArch := NewProvider(Options{
		Caps:               backend.SystemCapabilities{OS: backend.OSRelease{ID: "ubuntu"}, HasApt: true},
		AllowWithoutHelper: true,
	})
	if pNonArch.Available(ctx) {
		t.Fatalf("expected AUR unavailable on non-Arch distro")
	}

	// AUR orphan and smart/full cache cleanup commands for yay and paru.
	yayOrph, err := p.BuildCleanupOrphans(nil, false)
	p.SetHelperPref("yay")
	yayOrph, err = p.BuildCleanupOrphans(nil, false)
	if err != nil || len(yayOrph) != 1 || !strings.Contains(yayOrph[0].CommandLine(), "yay -Yc --color never --noconfirm") || !yayOrph[0].NeedsSudoAuth {
		t.Fatalf("unexpected yay BuildCleanupOrphans: %+v err=%v", yayOrph, err)
	}
	yaySmart, err := p.BuildCleanupCacheMode(backend.CacheCleanSmart, false)
	if err != nil || len(yaySmart) != 1 || yaySmart[0].NeedsSudoAuth || !strings.Contains(yaySmart[0].CommandLine(), "yay -Sc --aur --color never --noconfirm") {
		t.Fatalf("unexpected yay smart cache clean: %+v err=%v", yaySmart, err)
	}
	yayFull, err := p.BuildCleanupCacheMode(backend.CacheCleanFull, false)
	if err != nil || len(yayFull) != 1 || yayFull[0].NeedsSudoAuth || !strings.Contains(yayFull[0].CommandLine(), "yay -Scc --aur --color never --noconfirm") {
		t.Fatalf("unexpected yay full cache clean: %+v err=%v", yayFull, err)
	}

	p.SetHelperPref("paru")
	paruOrph, err := p.BuildCleanupOrphans(nil, false)
	if err != nil || len(paruOrph) != 1 || !strings.Contains(paruOrph[0].CommandLine(), "paru -c --color never --noconfirm") || !paruOrph[0].NeedsSudoAuth {
		t.Fatalf("unexpected paru BuildCleanupOrphans: %+v err=%v", paruOrph, err)
	}
	paruSmart, err := p.BuildCleanupCacheMode(backend.CacheCleanSmart, false)
	if err != nil || len(paruSmart) != 1 || paruSmart[0].NeedsSudoAuth || !strings.Contains(paruSmart[0].CommandLine(), "paru -Sc --aur --color never --noconfirm") {
		t.Fatalf("unexpected paru smart cache clean: %+v err=%v", paruSmart, err)
	}
	paruFull, err := p.BuildCleanupCacheMode(backend.CacheCleanFull, false)
	if err != nil || len(paruFull) != 1 || paruFull[0].NeedsSudoAuth ||
		!strings.Contains(paruFull[0].CommandLine(), "paru -Scc --aur --color never") ||
		strings.Contains(paruFull[0].CommandLine(), "--noconfirm") ||
		!paruFull[0].AutoConfirmPrompts || paruFull[0].Stdin != "" {
		t.Fatalf("unexpected paru full cache clean: %+v err=%v", paruFull, err)
	}
}

func TestFreshProviderLazyLoadsIndexAndHandlesETagRecovery(t *testing.T) {
	payload := `[{"ID":1,"Name":"yay-bin","PackageBase":"yay-bin","Version":"13.1.0-1","Description":"AUR helper","NumVotes":372,"Popularity":3.45,"Maintainer":"jguer"}]`
	gz := gzipBytes(t, payload)

	serveCorrupt := false
	var sawIfNoneMatch []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawIfNoneMatch = append(sawIfNoneMatch, r.Header.Get("If-None-Match"))
		if serveCorrupt {
			w.Header().Set("ETag", `"bad"`)
			_, _ = w.Write([]byte("not-valid-gzip"))
			return
		}
		if r.Header.Get("If-None-Match") == `"v1"` {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", `"v1"`)
		_, _ = w.Write(gz)
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	p1 := NewProvider(Options{
		CacheDir:           cacheDir,
		MetaURL:            srv.URL,
		MetaTTL:            time.Hour,
		Caps:               backend.SystemCapabilities{OS: backend.OSRelease{ID: "arch"}, HasPacman: true},
		AllowWithoutHelper: true,
		GetEUID:            func() int { return 1000 },
	})
	if _, err := p1.loadMetaEntries(context.Background()); err != nil {
		t.Fatalf("initial loadMetaEntries failed: %v", err)
	}

	// Brand-new Provider (simulating CLI cache-hit process where ListAvailable was not called)
	// must lazy-load cached aur-meta.json.gz on HasPackage and Inspect.
	p2 := NewProvider(Options{
		CacheDir:           cacheDir,
		MetaURL:            "http://127.0.0.1:0/unreachable",
		RPCBaseURL:         "",
		Caps:               backend.SystemCapabilities{OS: backend.OSRelease{ID: "arch"}, HasPacman: true},
		AllowWithoutHelper: true,
		GetEUID:            func() int { return 1000 },
	})
	if !p2.HasPackage("yay-bin") || p2.HasPackage("not-an-aur-pkg") {
		t.Fatalf("expected fresh provider to lazy-load disk aur-meta.json.gz in HasPackage")
	}
	info, err := p2.Inspect(context.Background(), backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"})
	if err != nil || !info.DetailLoaded || info.Maintainer != "jguer" {
		t.Fatalf("expected fresh provider Inspect to resolve from cached aur-meta.json.gz, got %+v err=%v", info, err)
	}

	// Corrupt payload on server must NOT overwrite valid cache or ETag.
	serveCorrupt = true
	p1.opts.MetaTTL = 0
	if _, err := p1.refreshMetaFile(context.Background(), p1.metaCachePath()); err == nil {
		t.Fatalf("expected corrupt HTTP payload to fail refreshMetaFile")
	}
	etagBytes, err := os.ReadFile(p1.etagPath())
	if err != nil || strings.TrimSpace(string(etagBytes)) != `"v1"` {
		t.Fatalf("expected ETag to remain \"v1\" after corrupt download, got %q err=%v", string(etagBytes), err)
	}

	// Missing/corrupt cache file on disk with lingering ETag must recover via unconditional fetch.
	serveCorrupt = false
	_ = os.WriteFile(p1.metaCachePath(), []byte("corrupt"), 0o600)
	entries, err := p1.refreshMetaFile(context.Background(), p1.metaCachePath())
	if err != nil || len(entries) != 1 || entries[0].Name != "yay-bin" {
		t.Fatalf("expected refreshMetaFile to recover from corrupt disk cache on 304, got len=%d err=%v", len(entries), err)
	}
	if sawIfNoneMatch[len(sawIfNoneMatch)-1] != "" {
		t.Fatalf("expected recovery re-fetch without If-None-Match, got %v", sawIfNoneMatch)
	}
}
