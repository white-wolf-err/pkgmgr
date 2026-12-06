package flatpak

import (
	"context"
	"strings"
	"testing"

	"github.com/white-wolf-err/rig/internal/backend"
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

	remotes := parseRemotes("flathub\tFlathub\thttps://dl.flathub.org/repo/\tuser\t10\nfedora\tFedora\toci+https://registry.fedoraproject.org\tsystem,disabled\t1\ncustom\tCustom\thttps://example.org/repo\tno-user-prompt,system\t5\n")
	if len(remotes) != 3 || remotes[0].Priority != 10 || remotes[0].Scope != "user" || !remotes[1].Disabled || remotes[2].Scope != "system" {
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

	// Flatpak orphan/cache cleanup checks --user and --system independently and enforces NeedsRoot when DBus absent.
	pUserSys := NewProvider(Options{
		Caps: backend.SystemCapabilities{HasFlatpak: true, DBusAvailable: false},
		RunCmd: func(_ context.Context, _ []string, _ string, args ...string) (string, string, int, error) {
			joined := strings.Join(args, " ")
			if strings.Contains(joined, "--user") {
				return "com.github.tchx84.Flatseal\n", "", 0, nil
			}
			if strings.Contains(joined, "--system") {
				return "org.gnome.Platform\n", "", 0, nil
			}
			return "", "", 1, nil
		},
	})
	fpSpecs, err := pUserSys.BuildCleanupOrphans(nil, false)
	if err != nil || len(fpSpecs) != 2 {
		t.Fatalf("expected user + system flatpak cleanup specs, got %+v err=%v", fpSpecs, err)
	}
	if !strings.Contains(fpSpecs[0].CommandLine(), "uninstall --unused --user") || fpSpecs[0].NeedsRoot {
		t.Fatalf("unexpected user flatpak spec: %+v", fpSpecs[0])
	}
	if !strings.Contains(fpSpecs[1].CommandLine(), "uninstall --unused --system") {
		t.Fatalf("unexpected system flatpak spec: %+v", fpSpecs[1])
	}
	fpCacheSpecs, err := pUserSys.BuildCleanupCacheMode(backend.CacheCleanFull, false)
	if err != nil || len(fpCacheSpecs) != 2 {
		t.Fatalf("expected cache cleanup to mirror unused runtime cleanup, got %+v err=%v", fpCacheSpecs, err)
	}

	pEmpty := NewProvider(Options{
		Caps: backend.SystemCapabilities{HasFlatpak: true},
		RunCmd: func(_ context.Context, _ []string, _ string, _ ...string) (string, string, int, error) {
			return "", "", 0, nil
		},
	})
	if _, err := pEmpty.BuildCleanupOrphans(nil, false); err == nil || !strings.Contains(err.Error(), "no installed Flatpak") {
		t.Fatalf("expected actionable error when no flatpak apps/runtimes exist, got err=%v", err)
	}
}

func TestFlatpakRunCmdInspectScopeIsolationAndReorder(t *testing.T) {
	ctx := context.Background()
	var cmds []string
	p := NewProvider(Options{
		Caps: backend.SystemCapabilities{HasFlatpak: true, DBusAvailable: true},
		RunCmd: func(_ context.Context, _ []string, name string, args ...string) (string, string, int, error) {
			joined := name + " " + strings.Join(args, " ")
			cmds = append(cmds, joined)
			switch {
			case strings.Contains(joined, "remotes --show-disabled"):
				return "fedora\tFedora\toci+https://fedoraproject.org\tsystem\t1\nflathub\tFlathub\thttps://dl.flathub.org/repo/\tuser\t10\n", "", 0, nil
			case strings.Contains(joined, "remote-ls --user --app --columns=origin:full,application"):
				return "flathub\torg.mozilla.firefox\tFirefox\t162.0\tstable\tBrowser\t92\u00a0MB\t350\u00a0MB\n", "", 0, nil
			case strings.Contains(joined, "remote-ls --system --app --columns=origin:full,application"):
				return "fedora\torg.mozilla.firefox\tFirefox\t161.0\tstable\tBrowser\t92\u00a0MB\t350\u00a0MB\n", "", 0, nil
			case strings.Contains(joined, "flatpak list --app"):
				return "flathub\torg.mozilla.firefox\tFirefox\t161.0\tstable\tuser\t350\u00a0MB\tBrowser\n" +
					"fedora\torg.mozilla.firefox\tFirefox\t161.0\tstable\tsystem\t350\u00a0MB\tBrowser\n", "", 0, nil
			case strings.Contains(joined, "remote-ls --updates --app --user"):
				return "flathub\torg.mozilla.firefox\tFirefox\t162.0\tstable\n", "", 0, nil
			case strings.Contains(joined, "remote-ls --updates --app --system"):
				return "", "", 0, nil
			case strings.Contains(joined, "remote-info --user flathub com.github.tchx84.Flatseal"):
				return "Flatseal\nID: com.github.tchx84.Flatseal\nVersion: 2.4.2\nDownload Size: 930.5 kB\nRuntime: org.gnome.Platform/x86_64/50\nSdk: org.gnome.Sdk/x86_64/50\n", "", 0, nil
			case strings.Contains(joined, "flatpak info --user com.github.tchx84.Flatseal"):
				return "Flatseal\nID: com.github.tchx84.Flatseal\nVersion: 2.4.1\nInstalled Size: 1.4 MB\nRuntime: org.gnome.Platform/x86_64/50\nSdk: org.gnome.Sdk/x86_64/50\n", "", 0, nil
			default:
				return "", "", 0, nil
			}
		},
	})

	// 1. Inspect must not duplicate Runtime/Sdk and must keep remote Version alongside InstalledVersion.
	insp, err := p.Inspect(ctx, backend.PkgKey{Backend: "flatpak", Repo: "flathub", Scope: "user", Name: "com.github.tchx84.Flatseal"})
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	if insp.Version != "2.4.2" || insp.InstalledVersion != "2.4.1" {
		t.Fatalf("expected remote Version=2.4.2 and InstalledVersion=2.4.1, got %+v", insp)
	}
	if len(insp.DependsOn) != 1 || len(insp.MakeDepends) != 1 {
		t.Fatalf("expected deduplicated Runtime/Sdk slices, got DependsOn=%v MakeDepends=%v", insp.DependsOn, insp.MakeDepends)
	}

	// 2. Scope isolation: user update must NOT flag system installation as Upgradable.
	avail, err := p.ListAvailable(ctx)
	if err != nil || len(avail) != 2 {
		t.Fatalf("ListAvailable failed: len=%d err=%v", len(avail), err)
	}
	if !avail[0].Upgradable || avail[1].Upgradable {
		t.Fatalf("expected only user scope Upgradable, got user=%v system=%v", avail[0].Upgradable, avail[1].Upgradable)
	}

	// 3. Sorted remotes + unchanged order produces empty diff; swapped order runs remote-modify via RunCmd.
	unchanged, err := p.PreviewReorder(ctx, []string{"flathub (user)", "fedora (system)"})
	if err != nil || unchanged.UnifiedDiff != "" {
		t.Fatalf("expected empty diff when remote order unchanged, got diff=%q err=%v", unchanged.UnifiedDiff, err)
	}
	if err := p.ApplyReorder(ctx, unchanged); err != nil {
		t.Fatalf("ApplyReorder unchanged failed: %v", err)
	}
	for _, c := range cmds {
		if strings.Contains(c, "remote-modify") {
			t.Fatalf("unexpected remote-modify on unchanged order: %s", c)
		}
	}

	swapped, err := p.PreviewReorder(ctx, []string{"fedora (system)", "flathub (user)"})
	if err != nil || swapped.UnifiedDiff == "" {
		t.Fatalf("expected non-empty diff on reorder, got diff=%q err=%v", swapped.UnifiedDiff, err)
	}
	if err := p.ApplyReorder(ctx, swapped); err != nil {
		t.Fatalf("ApplyReorder swapped failed: %v", err)
	}
	modCount := 0
	for _, c := range cmds {
		if strings.Contains(c, "remote-modify") {
			modCount++
		}
	}
	if modCount != 2 {
		t.Fatalf("expected 2 flatpak remote-modify calls via RunCmd, got %d (%v)", modCount, cmds)
	}
}
