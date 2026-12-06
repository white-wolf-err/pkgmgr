package dnf

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

func TestDNFParsersAndRepoPriority(t *testing.T) {
	rqRaw := "fedora\t0ad\t0.28.0-7.fc45\t5766708\t19161274\tx86_64\tCross-Platform RTS Game\n" +
		"updates\tjq\t1.8.1-1.fc45\t210000\t450000\tx86_64\tCLI JSON processor\n"
	pkgs := parseRepoquery(rqRaw, map[string]int{"fedora": 1, "updates": 2})
	if len(pkgs) != 2 || pkgs[0].Key.Repo != "fedora" || pkgs[0].DownloadSize != 5766708 {
		t.Fatalf("unexpected parseRepoquery: %+v", pkgs)
	}

	rpmRaw := "bash\t5.3.15-2.fc45\t8900000\tx86_64\tThe GNU Bourne Again shell\n"
	inst := parseRpmInstalled(rpmRaw, map[string]struct{}{"bash": {}}, nil, map[string]string{"bash": "Core shell"})
	if len(inst) != 1 || inst[0].Reason != backend.ReasonExplicit {
		t.Fatalf("unexpected parseRpmInstalled: %+v", inst)
	}

	updRaw := "jq.x86_64                               1.8.2-1.fc45                   updates\n"
	ups := parseCheckUpdate(updRaw, map[string]string{"jq": "1.8.1-1.fc45"})
	if len(ups) != 1 || ups[0].Key.Name != "jq" || ups[0].CurrentVersion != "1.8.1-1.fc45" || ups[0].NewVersion != "1.8.2-1.fc45" {
		t.Fatalf("unexpected parseCheckUpdate: %+v", ups)
	}

	infoRaw := `
Installed packages
Name            : bash
Epoch           : 0
Version         : 5.3.15
Release         : 2.fc45
Architecture    : x86_64
Installed size  : 8.5 MiB
Summary         : The GNU Bourne Again shell
URL             : https://www.gnu.org/software/bash
License         : GPL-3.0-or-later
`
	info := parseDnfInfo(infoRaw, backend.Package{Key: backend.PkgKey{Backend: "dnf", Repo: "fedora", Name: "bash"}})
	if !info.DetailLoaded || info.Version != "5.3.15-2.fc45" || info.InstalledSize == 0 {
		t.Fatalf("unexpected parseDnfInfo: %+v", info)
	}

	dir := t.TempDir()
	repoFile := filepath.Join(dir, "fedora.repo")
	orig := "[fedora]\nname=Fedora\nbaseurl=https://example.org/fedora\nenabled=1\n\n[updates]\nname=Updates\nbaseurl=https://example.org/updates\nenabled=1\npriority=99\n"
	if err := os.WriteFile(repoFile, []byte(orig), 0o644); err != nil {
		t.Fatal(err)
	}
	p := NewProvider(Options{ReposDir: dir, Caps: backend.SystemCapabilities{HasDnf: true, DnfBinary: "dnf5"}})
	diff, err := p.PreviewReorder(context.Background(), []string{"updates", "fedora"})
	if err != nil || !strings.Contains(diff.UnifiedDiff, "priority=10") {
		t.Fatalf("PreviewReorder failed: err=%v diff=%+v", err, diff)
	}
	if err := p.ApplyReorder(context.Background(), diff); err != nil {
		t.Fatalf("ApplyReorder failed: %v", err)
	}
	updated, _ := os.ReadFile(repoFile)
	if !strings.Contains(string(updated), "priority=10") || !strings.Contains(string(updated), "priority=20") {
		t.Fatalf("expected priority=10 and priority=20 written:\n%s", string(updated))
	}

	// Verify DNF5 vendor /usr/share/dnf5/repos.d + /etc/dnf/repos.override.d flow.
	root := t.TempDir()
	etcDir := filepath.Join(root, "yum.repos.d")
	vendorDir := filepath.Join(root, "usr", "share", "dnf5", "repos.d")
	ovDir := filepath.Join(root, "repos.override.d")
	_ = os.MkdirAll(etcDir, 0o755)
	_ = os.MkdirAll(vendorDir, 0o755)
	_ = os.WriteFile(filepath.Join(vendorDir, "fedora.repo"), []byte("[fedora]\nname=Fedora\nenabled=1\n\n[updates]\nname=Updates\nenabled=1\n"), 0o644)

	p5 := NewProvider(Options{
		ReposDirs:   []string{etcDir, vendorDir},
		OverrideDir: ovDir,
		Caps:        backend.SystemCapabilities{HasDnf: true, DnfBinary: "dnf5"},
	})
	repos, err := p5.ListRepos(context.Background())
	if err != nil || len(repos) != 2 {
		t.Fatalf("DNF5 ListRepos failed: %+v err=%v", repos, err)
	}
	d5, err := p5.PreviewReorder(context.Background(), []string{"updates", "fedora"})
	if err != nil || !strings.Contains(d5.UnifiedDiff, "priority=10") {
		t.Fatalf("DNF5 PreviewReorder failed: %+v err=%v", d5, err)
	}
	if err := p5.ApplyReorder(context.Background(), d5); err != nil {
		t.Fatalf("DNF5 ApplyReorder failed: %v", err)
	}
	reposAfter, err := p5.ListRepos(context.Background())
	if err != nil || len(reposAfter) != 2 || reposAfter[0].ID != "updates" || reposAfter[1].ID != "fedora" {
		t.Fatalf("expected updates then fedora after DNF5 override apply, got: %+v err=%v", reposAfter, err)
	}
	reSpecs, err := p5.BuildReinstall([]string{"bash", "jq"}, false)
	if err != nil || len(reSpecs) != 1 || !strings.Contains(reSpecs[0].CommandLine(), "dnf5 reinstall -y bash jq") {
		t.Fatalf("unexpected DNF BuildReinstall: %+v err=%v", reSpecs, err)
	}
	rpmParsed := parseRpmInstalled("gpg-pubkey\t6d45bfc5-64ed\t0\t(none)\tgpg key\nbash\t5.3.0-1\t8000\tx86_64\tBourne Again shell\n", nil, nil, nil)
	if len(rpmParsed) != 1 || rpmParsed[0].Key.Name != "bash" {
		t.Fatalf("expected gpg-pubkey skipped in parseRpmInstalled, got %+v", rpmParsed)
	}
}
