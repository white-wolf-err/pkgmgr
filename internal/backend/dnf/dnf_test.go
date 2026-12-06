package dnf

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/white-wolf-err/rig/internal/backend"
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
	orphSpecs, err := p5.BuildCleanupOrphans(nil, false)
	if err != nil || len(orphSpecs) != 1 || !strings.Contains(orphSpecs[0].CommandLine(), "dnf5 autoremove -y") {
		t.Fatalf("unexpected DNF BuildCleanupOrphans: %+v err=%v", orphSpecs, err)
	}
	smartSpecs, err := p5.BuildCleanupCacheMode(backend.CacheCleanSmart, false)
	if err != nil || len(smartSpecs) != 1 || !strings.Contains(smartSpecs[0].CommandLine(), "dnf5 clean packages") {
		t.Fatalf("unexpected DNF smart cache clean: %+v err=%v", smartSpecs, err)
	}
	fullSpecs, err := p5.BuildCleanupCacheMode(backend.CacheCleanFull, false)
	if err != nil || len(fullSpecs) != 1 || !strings.Contains(fullSpecs[0].CommandLine(), "dnf5 clean all") {
		t.Fatalf("unexpected DNF full cache clean: %+v err=%v", fullSpecs, err)
	}
}

type stubDnfBackupStore struct {
	dir     string
	entries []backend.BackupEntry
	data    map[string][]byte
}

func (s *stubDnfBackupStore) SaveBackupSnapshot(targetPath, summary string, _ int) (string, string, error) {
	raw, err := os.ReadFile(targetPath)
	if err != nil {
		return "", "", err
	}
	if s.data == nil {
		s.data = make(map[string][]byte)
	}
	id := "bk-" + filepath.Base(targetPath) + "-" + strings.ReplaceAll(summary, " ", "_")
	if _, dup := s.data[id]; dup {
		id += "-2"
	}
	s.data[id] = raw
	s.entries = append([]backend.BackupEntry{{ID: id, TargetPath: targetPath, Summary: summary}}, s.entries...)
	return id, s.dir, nil
}
func (s *stubDnfBackupStore) BackupsDir() string                          { return s.dir }
func (s *stubDnfBackupStore) ListBackups() ([]backend.BackupEntry, error) { return s.entries, nil }
func (s *stubDnfBackupStore) LoadBackupBytes(id string) (backend.BackupEntry, []byte, error) {
	for _, e := range s.entries {
		if e.ID == id {
			return e, s.data[id], nil
		}
	}
	return backend.BackupEntry{}, nil, os.ErrNotExist
}

func TestDNFInfoSPDXOfflineInspectAndInitialBackupRollback(t *testing.T) {
	multiArchInfo := `
Installed packages
Name           : jq
Epoch          : 0
Version        : 1.8.2
Release        : 4.fc45
Architecture   : x86_64
Installed size : 472.4 KiB
Summary        : Command-line JSON processor
License        : MIT AND ICU AND CC-BY-3.0

Available packages
Name           : jq
Epoch          : 0
Version        : 1.8.2
Release        : 5.fc45
Architecture   : i686
Download size  : 234.5 KiB
Installed size : 519.1 KiB
Repository     : fedora
Summary        : Command-line JSON processor
License        : MIT AND ICU AND CC-BY-3.0

Name           : jq
Epoch          : 0
Version        : 1.8.2
Release        : 5.fc45
Architecture   : x86_64
Download size  : 222.4 KiB
Installed size : 472.4 KiB
Repository     : fedora
Summary        : Command-line JSON processor
License        : MIT AND ICU AND CC-BY-3.0
`
	parsed := parseDnfInfo(multiArchInfo, backend.Package{Key: backend.PkgKey{Backend: "dnf", Name: "jq"}})
	if !parsed.Installed || parsed.InstalledVersion != "1.8.2-4.fc45" || parsed.Version != "1.8.2-5.fc45" || parsed.DownloadSize <= 0 {
		t.Fatalf("unexpected isolated Installed/Available parseDnfInfo: %+v", parsed)
	}
	if len(parsed.Licenses) != 1 || parsed.Licenses[0] != "MIT AND ICU AND CC-BY-3.0" {
		t.Fatalf("expected preserved SPDX expression, got %#v", parsed.Licenses)
	}

	// Offline Inspect falls back cleanly to rpm -q --qf %{EVR} without setting NEVRA.
	pOffline := NewProvider(Options{
		Caps: backend.SystemCapabilities{HasDnf: true, DnfBinary: "dnf5", HasRpm: true},
		RunCmd: func(_ context.Context, _ []string, name string, args ...string) (string, string, int, error) {
			joined := strings.Join(args, " ")
			switch {
			case name == "dnf5" && strings.Contains(joined, "info"):
				return "", "Cache-only error", 1, nil
			case name == "rpm" && strings.Contains(joined, "-q --qf"):
				return "5.3.15-2.fc45\t8900000\tx86_64\tGPL-3.0-or-later\thttps://gnu.org\tFedora\tBourne Again shell\n", "", 0, nil
			case name == "rpm" && strings.Contains(joined, "-ql"):
				return "/usr/bin/bash\n", "", 0, nil
			default:
				return "", "", 0, nil
			}
		},
	})
	bashInfo, err := pOffline.Inspect(context.Background(), backend.PkgKey{Backend: "dnf", Repo: "fedora", Name: "bash"})
	if err != nil || !bashInfo.DetailLoaded || !bashInfo.Installed || bashInfo.InstalledVersion != "5.3.15-2.fc45" {
		t.Fatalf("expected offline rpm fallback with EVR InstalledVersion, got %+v err=%v", bashInfo, err)
	}

	// DNF5 single-file override backup & rollback on initial reorder.
	root := t.TempDir()
	etcDir := filepath.Join(root, "yum.repos.d")
	vendorDir := filepath.Join(root, "usr", "share", "dnf5", "repos.d")
	ovDir := filepath.Join(root, "repos.override.d")
	_ = os.MkdirAll(etcDir, 0o755)
	_ = os.MkdirAll(vendorDir, 0o755)
	_ = os.WriteFile(filepath.Join(etcDir, "thirdparty.repo"), []byte("[thirdparty]\nname=3P\nenabled=1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(vendorDir, "fedora.repo"), []byte("[fedora]\nname=Fedora\nenabled=1\n"), 0o644)

	bk := &stubDnfBackupStore{dir: t.TempDir()}
	p5 := NewProvider(Options{
		ReposDirs:    []string{etcDir, vendorDir},
		OverrideDir:  ovDir,
		HistoryStore: bk,
		Caps:         backend.SystemCapabilities{HasDnf: true, DnfBinary: "dnf5"},
	})
	diff, err := p5.PreviewReorder(context.Background(), []string{"thirdparty", "fedora"})
	if err != nil || !strings.Contains(diff.TargetPath, "99-rig.repo") {
		t.Fatalf("expected single 99-rig.repo TargetPath on DNF5, got %+v err=%v", diff, err)
	}
	if err := p5.ApplyReorder(context.Background(), diff); err != nil {
		t.Fatalf("ApplyReorder failed: %v", err)
	}
	bks, _ := p5.ListBackups(context.Background())
	if len(bks) != 1 {
		t.Fatalf("expected 1 backup snapshot on initial DNF5 reorder, got %+v", bks)
	}
	if err := p5.RollbackBackup(context.Background(), bks[0].ID); err != nil {
		t.Fatalf("RollbackBackup failed: %v", err)
	}
	ovContent, _ := os.ReadFile(filepath.Join(ovDir, "99-rig.repo"))
	if strings.Contains(string(ovContent), "priority=") {
		t.Fatalf("expected rollback to restore clean baseline without priority overrides:\n%s", string(ovContent))
	}
}
