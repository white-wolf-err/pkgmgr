package search

import (
	"context"
	"fmt"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

func TestIndexSearchAlphabeticalAndPreferredRepo(t *testing.T) {
	pkgs := []backend.Package{
		{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "neovim"}, RepoPriority: 2, Description: "Vim-fork editor"},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firefox"}, RepoPriority: 2, Description: "Fast web browser"},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, RepoPriority: 0, Installed: true, Reason: backend.ReasonExplicit, Description: "Omarchy Firefox"},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "aether"}, RepoPriority: 0, Description: "Theme manager"},
	}

	idx := NewIndex(pkgs)

	// Empty query must sort alphabetically (aether -> firefox -> neovim),
	// with overlapping firefox ordered by RepoPriority (omarchy before extra).
	all := idx.Search(context.Background(), "", FilterOptions{})
	if len(all) != 4 {
		t.Fatalf("expected 4 packages, got %d", len(all))
	}
	if pkgs[all[0].Index].Key.Name != "aether" ||
		pkgs[all[1].Index].Key.Name != "firefox" || pkgs[all[1].Index].Key.Repo != "omarchy" ||
		pkgs[all[2].Index].Key.Name != "firefox" || pkgs[all[2].Index].Key.Repo != "extra" ||
		pkgs[all[3].Index].Key.Name != "neovim" {
		t.Fatalf("unexpected alphabetical/priority order: %+v", []string{
			pkgs[all[0].Index].Key.String(),
			pkgs[all[1].Index].Key.String(),
			pkgs[all[2].Index].Key.String(),
			pkgs[all[3].Index].Key.String(),
		})
	}

	matches := idx.Search(context.Background(), "firefox", FilterOptions{})
	if len(matches) != 2 || pkgs[matches[0].Index].Key.Repo != "omarchy" {
		t.Fatalf("expected omarchy/firefox first on query, got %+v", matches)
	}

	onlyInst := idx.Search(context.Background(), "", FilterOptions{OnlyInstalled: true})
	if len(onlyInst) != 1 || pkgs[onlyInst[0].Index].Key.Name != "firefox" {
		t.Fatalf("expected 1 installed package, got %d", len(onlyInst))
	}

	notInst := idx.Search(context.Background(), "", FilterOptions{OnlyNotInst: true})
	if len(notInst) != 3 {
		t.Fatalf("expected 3 not-installed packages, got %d", len(notInst))
	}

	// Secondary catalogs (prio >= 900, e.g. AUR) appear after primary repos when
	// browsing All without a query, but still sort alphabetically under Repo="aur".
	withAUR := append(pkgs, backend.Package{
		Key:          backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "010editor"},
		RepoPriority: 1000,
	})
	idx2 := NewIndex(withAUR)
	allWithAUR := idx2.Search(context.Background(), "", FilterOptions{})
	if withAUR[allWithAUR[0].Index].Key.Name != "aether" || withAUR[allWithAUR[len(allWithAUR)-1].Index].Key.Name != "010editor" {
		t.Fatalf("expected primary OS repo first and AUR after in All view, got first=%s last=%s",
			withAUR[allWithAUR[0].Index].Key.Name, withAUR[allWithAUR[len(allWithAUR)-1].Index].Key.Name)
	}
	onlyAUR := idx2.Search(context.Background(), "", FilterOptions{Repo: "aur"})
	if len(onlyAUR) != 1 || withAUR[onlyAUR[0].Index].Key.Name != "010editor" {
		t.Fatalf("expected explicit aur repo filter to return 010editor, got %+v", onlyAUR)
	}

	descMatch := idx.Search(context.Background(), "vim-fork", FilterOptions{})
	if len(descMatch) != 1 || pkgs[descMatch[0].Index].Key.Name != "neovim" {
		t.Fatalf("expected description match for neovim, got %#v", descMatch)
	}
}

func BenchmarkSearch150k(b *testing.B) {
	pkgs := make([]backend.Package, 150000)
	for i := range pkgs {
		pkgs[i] = backend.Package{
			Key:          backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: fmt.Sprintf("pkg-sample-%06d", i)},
			Description:  "Sample benchmark package entry",
			RepoPriority: i % 4,
		}
	}
	idx := NewIndex(pkgs)
	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = idx.Search(ctx, "sample042", FilterOptions{})
	}
}

func TestSearchBackendFilter(t *testing.T) {
	idx := NewIndex([]backend.Package{
		{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Name: "bash"}, RepoPriority: 1},
		{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Name: "yay-bin"}, RepoPriority: 1000},
		{Key: backend.PkgKey{Backend: "flatpak", Repo: "flathub", Scope: "user", Name: "org.mozilla.firefox"}, RepoPriority: 950},
	})
	matches := idx.Search(context.Background(), "", FilterOptions{Backend: "flatpak"})
	if len(matches) != 1 || matches[0].Index != 2 {
		t.Fatalf("expected only flatpak backend match, got %+v", matches)
	}
}

func TestSearchPrioritizeZeroPrio(t *testing.T) {
	pkgs := []backend.Package{
		{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Name: "0ad"}, RepoPriority: 2},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Name: "bash"}, RepoPriority: 1},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Name: "1password"}, RepoPriority: 0},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Name: "zeta"}, RepoPriority: 0},
		{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Name: "010editor"}, RepoPriority: 1000},
	}
	idx := NewIndex(pkgs)

	// Without PrioritizeZeroPrio (e.g. "auto"), primary repos sort alphabetically.
	autoAll := idx.Search(context.Background(), "", FilterOptions{})
	if pkgs[autoAll[0].Index].Key.Name != "0ad" {
		t.Fatalf("expected 0ad first in auto mode, got %s", pkgs[autoAll[0].Index].Key.String())
	}

	// With PrioritizeZeroPrio (explicit PreferredRepo), repoPrio==0 comes first,
	// followed by other primary repos, followed by secondary repos (>= 900).
	prefAll := idx.Search(context.Background(), "", FilterOptions{PrioritizeZeroPrio: true})
	got := make([]string, len(prefAll))
	for i, m := range prefAll {
		got[i] = pkgs[m.Index].Key.Repo + "/" + pkgs[m.Index].Key.Name
	}
	want := []string{"omarchy/1password", "omarchy/zeta", "extra/0ad", "core/bash", "aur/010editor"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order mismatch at %d: got %v want %v", i, got, want)
		}
	}
}
