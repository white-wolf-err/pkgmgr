package apt

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

func TestAPTParsersRealFixtures(t *testing.T) {
	dump := `Package: 0ad
Version: 0.0.26-3
Installed-Size: 28591
Maintainer: Debian Games Team <pkg-games-devel@lists.alioth.debian.org>
Architecture: amd64
Depends: libc6 (>= 2.34), zlib1g (>= 1:1.2.0)
Description: Real-time strategy game of ancient warfare
 Long multi-line description here.
Homepage: https://play0ad.com/
Section: games
Size: 7891488
SHA256: 3a2118df47bf3f04285649f0455c2fc6fe2dc7f0b237073038aa00af41f0d5f2

Package: bash
Version: 5.2.15-2+b13
Installed-Size: 7164
Essential: yes
Architecture: amd64
Description: GNU Bourne Again SHell
Section: shells
Size: 1491200
`
	pkgs := parseDumpAvail(dump, nil)
	if len(pkgs) != 2 || pkgs[0].Key.Name != "0ad" || pkgs[0].DownloadSize != 7891488 || pkgs[0].InstalledSize != 28591*1024 {
		t.Fatalf("unexpected parseDumpAvail: %+v", pkgs)
	}
	if !pkgs[1].Protected {
		t.Fatalf("expected Essential package bash marked protected")
	}

	dpkgRaw := "apt\t2.6.2\t4232\tamd64\tno\tinstall ok installed\tcommandline package manager\n" +
		"bash\t5.2.15-2+b13\t7164\tamd64\tyes\tinstall ok installed\tGNU Bourne Again SHell\n"
	inst := parseDpkgInstalled(dpkgRaw, map[string]struct{}{"apt": {}}, nil, map[string]struct{}{"apt": {}})
	if len(inst) != 2 || inst[0].Reason != backend.ReasonExplicit || !inst[0].Protected || !inst[1].Protected {
		t.Fatalf("unexpected parseDpkgInstalled: %+v", inst)
	}

	simRaw := `
Inst bash [5.2.15-2] (5.2.15-2+b13 Debian:12.15/oldstable [amd64])
Inst jq (1.6-2.1 Debian:12.15/oldstable [amd64])
Remv nano [7.2-1]
`
	ups, items := parseAptSimulate(simRaw)
	if len(ups) != 1 || ups[0].Key.Name != "bash" || ups[0].NewVersion != "5.2.15-2+b13" {
		t.Fatalf("unexpected updates from simulate: %+v", ups)
	}
	if len(items) != 3 || items[0].Action != "upgrade" || items[1].Action != "install" || items[2].Action != "remove" {
		t.Fatalf("unexpected simulate items: %+v", items)
	}

	policyRaw := `
Package files:
 100 /var/lib/dpkg/status
     release a=now
 500 http://deb.debian.org/debian-security bookworm-security/main amd64 Packages
     release v=12,o=Debian,a=oldstable-security,n=bookworm-security,l=Debian-Security,c=main,b=amd64
 500 http://deb.debian.org/debian bookworm/main amd64 Packages
     release v=12.15,o=Debian,a=oldstable,n=bookworm,l=Debian,c=main,b=amd64
`
	repos := parseAptPolicy(policyRaw)
	if len(repos) != 2 || repos[0].ID != "bookworm-security" || repos[1].ID != "bookworm" {
		t.Fatalf("unexpected parseAptPolicy: %+v", repos)
	}

	prefPath := filepath.Join(t.TempDir(), "99-pkgmgr.pref")
	p := NewProvider(Options{PrefPath: prefPath, Caps: backend.SystemCapabilities{HasApt: true}})
	if err := os.WriteFile(prefPath, []byte("Package: *\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	prefOut := buildAptPreferences([]string{"bookworm-security", "bookworm"})
	if !strings.Contains(prefOut, "Pin: release n=bookworm-security") || !strings.Contains(prefOut, "Pin-Priority: 990") {
		t.Fatalf("unexpected APT preferences output:\n%s", prefOut)
	}
	specs, err := p.BuildTx([]backend.TxAction{
		{Op: backend.OpRemove, RemoveFlags: "-Rns", Pkg: backend.Package{Key: backend.PkgKey{Backend: "apt", Name: "nano"}}},
		{Op: backend.OpInstall, Pkg: backend.Package{Key: backend.PkgKey{Backend: "apt", Name: "jq"}}},
	}, false, true)
	if err != nil || len(specs) != 2 {
		t.Fatalf("BuildTx failed: %+v err=%v", specs, err)
	}
	if !strings.Contains(specs[0].CommandLine(), "purge --auto-remove -y nano") {
		t.Fatalf("expected purge --auto-remove for -Rns, got %s", specs[0].CommandLine())
	}
	reSpecs, err := p.BuildReinstall([]string{"nano", "jq"}, false)
	if err != nil || len(reSpecs) != 1 || !strings.Contains(reSpecs[0].CommandLine(), "apt-get install --reinstall -y nano jq") {
		t.Fatalf("unexpected APT BuildReinstall: %+v err=%v", reSpecs, err)
	}
	if _, err := p.BuildReinstall(nil, false); err == nil {
		t.Fatalf("expected error on empty APT reinstall list")
	}
}
