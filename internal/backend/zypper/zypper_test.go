package zypper

import (
	"context"
	"strings"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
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
}
