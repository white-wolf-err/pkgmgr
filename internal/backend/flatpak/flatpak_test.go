package flatpak

import (
	"context"
	"strings"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

func TestFlatpakParsersRealFixtures(t *testing.T) {
	lsRaw := "flathub\tcom.github.tchx84.Flatseal\tFlatseal\t2.4.1\tstable\tManage Flatpak permissions\t930.5\u00a0kB\t1.4\u00a0MB\n" +
		"flathub\torg.mozilla.firefox\tFirefox\t160.0\tstable\tFast, Private & Safe Web Browser\t92.1\u00a0MB\t350.4\u00a0MB\n"
	avail := parseRemoteLs(lsRaw, "user", map[string]int{"flathub:user": 0})
	if len(avail) != 2 || avail[0].Key.Repo != "flathub" || avail[0].Key.Scope != "user" || avail[0].DownloadSize == 0 || avail[1].InstalledSize == 0 {
		t.Fatalf("unexpected parseRemoteLs: %+v", avail)
	}
	if !strings.Contains(avail[0].Description, "Flatseal") {
		t.Fatalf("expected display name merged into description: %q", avail[0].Description)
	}

	instRaw := "flathub\tcom.github.tchx84.Flatseal\tFlatseal\t2.4.1\tstable\tuser\t1.4\u00a0MB\tManage Flatpak permissions\n"
	inst := parseInstalledList(instRaw)
	if len(inst) != 1 || !inst[0].Installed || inst[0].Key.Scope != "user" {
		t.Fatalf("unexpected parseInstalledList: %+v", inst)
	}

	updRaw := "flathub\torg.mozilla.firefox\tfirefox\t\tstable\n"
	ups := parseUpdateList(updRaw, "user", map[string]string{"org.mozilla.firefox": "160.0"})
	if len(ups) != 1 || ups[0].CurrentVersion != "160.0" || ups[0].NewVersion != "latest (stable)" {
		t.Fatalf("unexpected parseUpdateList: %+v", ups)
	}

	infoRaw := `
Flatseal - Manage Flatpak permissions

            ID: com.github.tchx84.Flatseal
           Ref: app/com.github.tchx84.Flatseal/x86_64/stable
          Arch: x86_64
        Branch: stable
       Version: 2.4.1
       License: GPL-3.0-or-later
        Origin: flathub
  Installation: user
Installed Size: 1.4 MB
       Runtime: org.gnome.Platform/x86_64/50
           Sdk: org.gnome.Sdk/x86_64/50
        Commit: ef9fe38e9cb96c170ea579fe1bbf8c76011255d4962d7fc4b3aa4e0a6063f8ae
`
	parsed := parseInfo(infoRaw, backend.Package{Key: backend.PkgKey{Backend: "flatpak", Repo: "flathub", Scope: "user", Name: "com.github.tchx84.Flatseal"}, Installed: true})
	if !parsed.DetailLoaded || parsed.Architecture != "x86_64" || len(parsed.DependsOn) != 1 {
		t.Fatalf("unexpected parseInfo: %+v", parsed)
	}

	remotes := parseRemotes("flathub\tFlathub\thttps://dl.flathub.org/repo/\tuser\t10\nfedora\tFedora\toci+https://registry.fedoraproject.org\tsystem,disabled\t1\n")
	if len(remotes) != 2 || remotes[0].Priority != 10 || remotes[0].Scope != "user" || !remotes[1].Disabled {
		t.Fatalf("unexpected parseRemotes: %+v", remotes)
	}
}

func TestFlatpakBuildTx(t *testing.T) {
	p := NewProvider(Options{Caps: backend.SystemCapabilities{HasFlatpak: true, DBusAvailable: true}})
	specs, err := p.BuildTx([]backend.TxAction{
		{Op: backend.OpInstall, Pkg: backend.Package{Key: backend.PkgKey{Backend: "flatpak", Repo: "flathub", Scope: "user", Name: "com.github.tchx84.Flatseal"}}},
		{Op: backend.OpRemove, RemoveFlags: "-Rns", Pkg: backend.Package{Key: backend.PkgKey{Backend: "flatpak", Repo: "flathub", Scope: "user", Name: "org.mozilla.firefox"}}},
	}, false, true)
	if err != nil || len(specs) != 2 {
		t.Fatalf("BuildTx failed: len=%d err=%v", len(specs), err)
	}
	if !strings.Contains(specs[0].CommandLine(), "install --user --noninteractive -y flathub com.github.tchx84.Flatseal") {
		t.Fatalf("unexpected install cmd: %s", specs[0].CommandLine())
	}
	if !strings.Contains(specs[1].CommandLine(), "uninstall --user --noninteractive -y --delete-data org.mozilla.firefox") {
		t.Fatalf("unexpected remove cmd: %s", specs[1].CommandLine())
	}
	if !p.Available(context.Background()) {
		t.Fatalf("expected flatpak Available=true")
	}
}
