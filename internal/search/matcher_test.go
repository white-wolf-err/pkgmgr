package search

import (
	"context"
	"fmt"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

func TestIndexSearchPriorityAndFilters(t *testing.T) {
	pkgs := []backend.Package{
		{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firefox"}, RepoPriority: 2, Description: "Fast web browser"},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, RepoPriority: 0, Installed: true, Reason: backend.ReasonExplicit, Description: "Omarchy Firefox"},
		{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "neovim"}, RepoPriority: 1, Description: "Vim-fork editor"},
	}

	idx := NewIndex(pkgs)
	matches := idx.Search(context.Background(), "firefox", FilterOptions{})
	if len(matches) != 2 {
		t.Fatalf("expected 2 firefox matches, got %d", len(matches))
	}
	if pkgs[matches[0].Index].Key.Repo != "omarchy" {
		t.Fatalf("expected higher-priority repo omarchy first, got %q", pkgs[matches[0].Index].Key.Repo)
	}

	notInst := idx.Search(context.Background(), "", FilterOptions{OnlyNotInst: true})
	if len(notInst) != 2 {
		t.Fatalf("expected 2 not-installed packages, got %d", len(notInst))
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
