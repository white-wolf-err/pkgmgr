package apt

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/white-wolf-err/rig/internal/backend"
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

	prefPath := filepath.Join(t.TempDir(), "99-rig.pref")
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

	// APT orphan simulation + smart/full cache cleanup modes.
	orphanSpecs, err := p.BuildCleanupOrphans(nil, false)
	if err != nil || len(orphanSpecs) != 1 || !strings.Contains(orphanSpecs[0].CommandLine(), "apt-get autoremove -y") {
		t.Fatalf("unexpected APT BuildCleanupOrphans: %+v err=%v", orphanSpecs, err)
	}
	smartCache, err := p.BuildCleanupCacheMode(backend.CacheCleanSmart, false)
	if err != nil || len(smartCache) != 1 || !strings.Contains(smartCache[0].CommandLine(), "apt-get autoclean -y") {
		t.Fatalf("unexpected APT smart cache clean: %+v err=%v", smartCache, err)
	}
	fullCache, err := p.BuildCleanupCacheMode(backend.CacheCleanFull, false)
	if err != nil || len(fullCache) != 1 || !strings.Contains(fullCache[0].CommandLine(), "apt-get clean") {
		t.Fatalf("unexpected APT full cache clean: %+v err=%v", fullCache, err)
	}

	pMock := NewProvider(Options{
		Caps: backend.SystemCapabilities{HasApt: true, HasAptMark: true},
		RunCmd: func(_ context.Context, _ []string, name string, args ...string) (string, string, int, error) {
			joined := strings.Join(args, " ")
			switch {
			case name == "dpkg-query":
				return "libunused\t1.0\t128\tamd64\tno\tinstall ok installed\tUnused lib\nbash\t5.2\t7000\tamd64\tyes\tinstall ok installed\tShell\n", "", 0, nil
			case name == "apt-mark" && joined == "showauto":
				return "libunused\n", "", 0, nil
			case name == "apt-mark" && joined == "showmanual":
				return "bash\n", "", 0, nil
			case name == "apt-get" && strings.Contains(joined, "autoremove"):
				return "Remv libunused:amd64 [1.0]\n", "", 0, nil
			default:
				return "", "", 0, nil
			}
		},
	})
	instLive, err := pMock.ListInstalled(context.Background())
	if err != nil || len(instLive) != 2 || !instLive[0].Orphan || instLive[1].Orphan {
		t.Fatalf("expected multiarch Remv libunused:amd64 marked Orphan=true in ListInstalled, got %+v err=%v", instLive, err)
	}
}

type stubBackupStore struct {
	dir     string
	entries []backend.BackupEntry
	data    map[string][]byte
}

func (s *stubBackupStore) SaveBackupSnapshot(targetPath, summary string, _ int) (string, string, error) {
	raw, err := os.ReadFile(targetPath)
	if err != nil {
		return "", "", err
	}
	if s.data == nil {
		s.data = make(map[string][]byte)
	}
	id := "bk-" + strings.ReplaceAll(summary, " ", "_")
	if _, dup := s.data[id]; dup {
		id += "-2"
	}
	s.data[id] = raw
	s.entries = append([]backend.BackupEntry{{ID: id, TargetPath: targetPath, Summary: summary}}, s.entries...)
	return id, s.dir, nil
}
func (s *stubBackupStore) BackupsDir() string                          { return s.dir }
func (s *stubBackupStore) ListBackups() ([]backend.BackupEntry, error) { return s.entries, nil }
func (s *stubBackupStore) LoadBackupBytes(id string) (backend.BackupEntry, []byte, error) {
	for _, e := range s.entries {
		if e.ID == id {
			return e, s.data[id], nil
		}
	}
	return backend.BackupEntry{}, nil, os.ErrNotExist
}

func TestAPTUbuntuSuitesNewestVersionDryRunAndInitialBackup(t *testing.T) {
	ubuntuPolicy := `Package files:
 100 /var/lib/dpkg/status
     release a=now
 500 http://security.ubuntu.com/ubuntu noble-security/main amd64 Packages
     release v=24.04,o=Ubuntu,a=noble-security,n=noble,l=Ubuntu,c=main,b=amd64
 100 http://archive.ubuntu.com/ubuntu noble-backports/main amd64 Packages
     release v=24.04,o=Ubuntu,a=noble-backports,n=noble,l=Ubuntu,c=main,b=amd64
 500 http://archive.ubuntu.com/ubuntu noble-updates/main amd64 Packages
     release v=24.04,o=Ubuntu,a=noble-updates,n=noble,l=Ubuntu,c=main,b=amd64
 500 http://archive.ubuntu.com/ubuntu noble/main amd64 Packages
     release v=24.04,o=Ubuntu,a=noble,n=noble,l=Ubuntu,c=main,b=amd64
 500 https://download.docker.com/linux/ubuntu noble/stable amd64 Packages
     release o=Docker,a=noble,n=noble,l=Docker CE,c=stable,b=amd64
`
	repos := parseAptPolicy(ubuntuPolicy)
	if len(repos) != 5 {
		t.Fatalf("expected 5 distinct Ubuntu+Docker repos (not collapsed to 1 noble), got %d: %+v", len(repos), repos)
	}

	// Verify parseDumpAvail keeps newest version even when apt-cache show prints newest first and older second.
	showNewestFirst := `Package: jq
Version: 1.6-2.1+deb12u3
Installed-Size: 120
Section: utils
Size: 64000
Description: JSON tool

Package: jq
Version: 1.6-2.1+deb12u2
Installed-Size: 111
Section: utils
Size: 62500
Description: JSON tool
`
	parsed := parseDumpAvail(showNewestFirst, nil)
	if len(parsed) != 1 || parsed[0].Version != "1.6-2.1+deb12u3" {
		t.Fatalf("expected newest version 1.6-2.1+deb12u3 kept over older stanza, got %+v", parsed)
	}
	if compareDebVersions("1:1.0", "2.0") <= 0 || compareDebVersions("1.0~rc1", "1.0") >= 0 {
		t.Fatalf("deb version epoch/tilde comparison failed")
	}

	prefPath := filepath.Join(t.TempDir(), "99-rig.pref")
	bkStore := &stubBackupStore{dir: t.TempDir()}
	p := NewProvider(Options{
		PrefPath:     prefPath,
		HistoryStore: bkStore,
		Caps:         backend.SystemCapabilities{HasApt: true, HasAptMark: true},
		RunCmd: func(_ context.Context, _ []string, name string, args ...string) (string, string, int, error) {
			joined := strings.Join(args, " ")
			switch {
			case name == "apt-cache" && joined == "policy":
				return ubuntuPolicy, "", 0, nil
			case name == "apt-cache" && strings.HasPrefix(joined, "show "):
				return showNewestFirst, "", 0, nil
			case name == "apt-get" && (strings.Contains(joined, "purge --auto-remove") || strings.Contains(joined, "remove --auto-remove")):
				return "Remv jq [1.6-2.1+deb12u3]\nRemv libjq1 [1.6-2.1+deb12u3]\n", "", 0, nil
			case name == "dpkg-query" && strings.Contains(joined, "${Installed-Size}"):
				return "jq\t120\nlibjq1\t200\n", "", 0, nil
			default:
				return "", "", 0, nil
			}
		},
	})

	dry, err := p.DryRun(context.Background(), []backend.TxAction{{
		Op:          backend.OpRemove,
		RemoveFlags: "-Rns",
		Pkg:         backend.Package{Key: backend.PkgKey{Backend: "apt", Name: "jq"}},
	}}, false)
	if err != nil || len(dry.Items) != 2 || dry.NetInstalledDeltaBytes != -(120+200)*1024 {
		t.Fatalf("expected --auto-remove DryRun with 2 items and -320 KiB delta, got %+v err=%v", dry, err)
	}

	diff, err := p.PreviewReorder(context.Background(), []string{"noble-updates", "noble-security", "noble (Ubuntu)", "noble (Docker)", "noble-backports"})
	if err != nil || !strings.Contains(string(diff.NewContent), "Pin: release a=noble-updates,n=noble") {
		t.Fatalf("expected disambiguated Pin expression in PreviewReorder, got %+v err=%v", diff, err)
	}
	if err := p.ApplyReorder(context.Background(), diff); err != nil {
		t.Fatalf("ApplyReorder failed: %v", err)
	}
	bks, _ := p.ListBackups(context.Background())
	if len(bks) != 1 {
		t.Fatalf("expected initial baseline backup recorded on first 99-rig.pref creation, got %+v", bks)
	}
	if err := p.RollbackBackup(context.Background(), bks[0].ID); err != nil {
		t.Fatalf("RollbackBackup failed: %v", err)
	}
	restored, _ := os.ReadFile(prefPath)
	if strings.Contains(string(restored), "Pin-Priority:") {
		t.Fatalf("expected rollback to restore clean comment-only baseline, got:\n%s", string(restored))
	}
}
