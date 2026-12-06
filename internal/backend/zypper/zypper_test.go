package zypper

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/white-wolf-err/rig/internal/backend"
)

func TestZypperXMLParsersAndBuildTx(t *testing.T) {
	reposXML := `<?xml version='1.0'?>
<stream>
<repo-list>
<repo alias="repo-oss" name="openSUSE-Tumbleweed-Oss" priority="99" enabled="1"><url>http://download.opensuse.org/tumbleweed/repo/oss/</url></repo>
<repo alias="repo-update" name="openSUSE-Tumbleweed-Update" priority="50" enabled="1"><url>http://download.opensuse.org/update/tumbleweed/</url></repo>
<repo alias="repo-debug" name="Debug" priority="99" enabled="0"><url>http://example.org/debug</url></repo>
</repo-list>
</stream>`
	repos, err := parseZypperRepos(reposXML)
	if err != nil || len(repos) != 2 || repos[0].ID != "repo-update" || repos[1].ID != "repo-oss" {
		t.Fatalf("unexpected parseZypperRepos: repos=%+v err=%v", repos, err)
	}

	searchXML := `<?xml version='1.0'?>
<stream>
<search-result version="0.0">
<solvable-list>
<solvable status="installed" name="bash" kind="package" edition="5.3.20-11.1" arch="x86_64" repository="(System Packages)"/>
<solvable status="not-installed" name="jq" kind="package" edition="1.8.1-1.1" arch="x86_64" repository="repo-oss"/>
</solvable-list>
</search-result>
</stream>`
	pkgs, err := parseZypperSearch(searchXML, map[string]int{"repo-oss": 1})
	if err != nil || len(pkgs) != 2 || !pkgs[0].Installed || pkgs[1].Installed || pkgs[1].Key.Repo != "repo-oss" {
		t.Fatalf("unexpected parseZypperSearch: pkgs=%+v err=%v", pkgs, err)
	}

	updXML := `<?xml version='1.0'?>
<stream>
<update-status version="0.6">
<update-list>
<update kind="package" name="openSUSE-build-key" edition="1.0-69.1" arch="x86_64" edition-old="1.0-68.1"><summary>GPG keys</summary><source url="http://example.org" alias="repo-update"/></update>
</update-list>
</update-status>
</stream>`
	ups, err := parseZypperUpdates(updXML)
	if err != nil || len(ups) != 1 || ups[0].Key.Repo != "repo-update" || ups[0].NewVersion != "1.0-69.1" {
		t.Fatalf("unexpected parseZypperUpdates: ups=%+v err=%v", ups, err)
	}

	p := NewProvider(Options{Caps: backend.SystemCapabilities{
		HasZypper: true,
		OS:        backend.OSRelease{ID: "opensuse-tumbleweed", PrettyName: "openSUSE Tumbleweed"},
	}})
	sys, err := p.BuildSystemUpgrade(false)
	if err != nil || len(sys) != 1 || !strings.Contains(sys[0].CommandLine(), "--non-interactive dup -y") {
		t.Fatalf("expected zypper dup on Tumbleweed, got %+v err=%v", sys, err)
	}
	if !p.Available(context.Background()) {
		t.Fatalf("expected Available=true")
	}
	reSpecs, err := p.BuildReinstall([]string{"bash", "jq"}, false)
	if err != nil || len(reSpecs) != 1 || !strings.Contains(reSpecs[0].CommandLine(), "zypper --non-interactive install --force -y bash jq") {
		t.Fatalf("unexpected Zypper BuildReinstall: %+v err=%v", reSpecs, err)
	}

	pMock := NewProvider(Options{
		Caps: backend.SystemCapabilities{HasZypper: true, HasRpm: true},
		RunCmd: func(_ context.Context, _ []string, name string, args ...string) (string, string, int, error) {
			joined := strings.Join(args, " ")
			if name == "rpm" {
				return "libunused\t1.0-1\t4096\tx86_64\tUnused library\nbash\t5.2-1\t10000\tx86_64\tShell\n", "", 0, nil
			}
			if name == "zypper" && strings.Contains(joined, "--unneeded") {
				return "S | Repository | Name | Version | Arch\n--+---+--+--+--\ni+ | @System | libunused | 1.0-1 | x86_64\n", "", 0, nil
			}
			return "", "", 0, nil
		},
	})
	inst, err := pMock.ListInstalled(context.Background())
	if err != nil || len(inst) != 2 || !inst[0].Orphan || inst[1].Orphan {
		t.Fatalf("expected i+ unneeded package marked Orphan=true, got %+v err=%v", inst, err)
	}
	orphSpecs, err := pMock.BuildCleanupOrphans(nil, false)
	if err != nil || len(orphSpecs) != 1 || !strings.Contains(orphSpecs[0].CommandLine(), "zypper --non-interactive remove --clean-deps -y libunused") {
		t.Fatalf("unexpected Zypper BuildCleanupOrphans: %+v err=%v", orphSpecs, err)
	}
	smartSpecs, err := pMock.BuildCleanupCacheMode(backend.CacheCleanSmart, false)
	if err != nil || len(smartSpecs) != 1 || !strings.Contains(smartSpecs[0].CommandLine(), "zypper --non-interactive clean") {
		t.Fatalf("unexpected Zypper smart cache clean: %+v err=%v", smartSpecs, err)
	}
	fullSpecs, err := pMock.BuildCleanupCacheMode(backend.CacheCleanFull, false)
	if err != nil || len(fullSpecs) != 1 || !strings.Contains(fullSpecs[0].CommandLine(), "zypper --non-interactive clean --all") {
		t.Fatalf("unexpected Zypper full cache clean: %+v err=%v", fullSpecs, err)
	}
}

func TestZypperSerializationCatalogFastAndXMLErrors(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var luCalls atomic.Int32

	p := NewProvider(Options{
		Caps: backend.SystemCapabilities{HasZypper: true, HasRpm: true},
		RunCmd: func(_ context.Context, _ []string, name string, args ...string) (string, string, int, error) {
			joined := strings.Join(args, " ")
			if name == "rpm" {
				return "bash\t5.3-1\t1000\tx86_64\tShell\n", "", 0, nil
			}
			if name == "zypper" {
				cur := inFlight.Add(1)
				for {
					prev := maxInFlight.Load()
					if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
						break
					}
				}
				defer inFlight.Add(-1)

				switch {
				case strings.Contains(joined, " lr "):
					return `<?xml version='1.0'?><stream><repo-list><repo alias="repo-oss" name="OSS" priority="99" enabled="1"><url>http://example.org</url></repo></repo-list></stream>`, "", 0, nil
				case strings.Contains(joined, " se "):
					return `<?xml version='1.0'?><stream><search-result version="0.0"><solvable-list><solvable status="installed" name="bash" kind="package" edition="5.3-1" arch="x86_64" repository="repo-oss"/></solvable-list></search-result></stream>`, "", 0, nil
				case strings.Contains(joined, " lu"):
					luCalls.Add(1)
					return `<?xml version='1.0'?><stream><update-status version="0.6"><update-list/></update-status></stream>`, "", 0, nil
				case strings.Contains(joined, "--unneeded"):
					return "", "", 0, nil
				}
			}
			return "", "", 0, nil
		},
	})

	// Verify CatalogFastProvider skips redundant zypper lu during fast catalog fetch.
	fast, ok := interface{}(p).(backend.CatalogFastProvider)
	if !ok {
		t.Fatal("expected zypper.Provider to implement CatalogFastProvider")
	}
	if _, err := fast.ListAvailableFast(context.Background()); err != nil {
		t.Fatalf("ListAvailableFast failed: %v", err)
	}
	if luCalls.Load() != 0 {
		t.Fatalf("expected ListAvailableFast not to call zypper lu, got %d", luCalls.Load())
	}

	// Verify concurrent MultiProvider.SyncAllFast serializes zypper invocations safely.
	mp := backend.NewMultiProvider(p)
	rm := backend.NewMultiRepoManager(p)
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, _, _, _, err := mp.SyncAllFast(context.Background(), rm); err != nil {
				t.Errorf("SyncAllFast failed: %v", err)
			}
		}()
	}
	wg.Wait()
	if maxInFlight.Load() > 1 {
		t.Fatalf("expected zypper invocations serialized (maxInFlight <= 1), got %d", maxInFlight.Load())
	}

	// Verify XML <message type="error"> is surfaced even when stderr is empty and stream is truncated.
	pErr := NewProvider(Options{
		Caps: backend.SystemCapabilities{HasZypper: true},
		RunCmd: func(_ context.Context, _ []string, _ string, args ...string) (string, string, int, error) {
			if strings.Contains(strings.Join(args, " "), " se ") {
				return `<?xml version='1.0'?><stream><message type="error">System management is locked by pid 133</message>`, "", 7, errors.New("exit status 7")
			}
			return `<?xml version='1.0'?><stream><repo-list/></stream>`, "", 0, nil
		},
	})
	_, err := pErr.ListAvailableFast(context.Background())
	if err == nil || !strings.Contains(err.Error(), "System management is locked by pid 133") {
		t.Fatalf("expected XML error message surfaced in error, got %v", err)
	}
}
