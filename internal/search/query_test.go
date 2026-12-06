package search

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"testing"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

func TestParseQuery(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want ParsedQuery
	}{
		{
			name: "user example aur and size range",
			raw:  "[aur] / size: 350MB - 550MB",
			want: ParsedQuery{
				Sources: []string{"aur"},
				Sizes: []SizeFilter{{
					HasMin:   true,
					MinBytes: 350 * unitMiB,
					HasMax:   true,
					MaxBytes: 550 * unitMiB,
				}},
			},
		},
		{
			name: "size greater than",
			raw:  "size:>100MB",
			want: ParsedQuery{
				Sizes: []SizeFilter{{
					HasMin:       true,
					MinBytes:     100 * unitMiB,
					MinExclusive: true,
				}},
			},
		},
		{
			name: "size less than",
			raw:  "size:<10M",
			want: ParsedQuery{
				Sizes: []SizeFilter{{
					HasMax:       true,
					MaxBytes:     10 * unitMiB,
					MaxExclusive: true,
				}},
			},
		},
		{
			name: "size range decimal double dot",
			raw:  "size:1.5G..2G",
			want: ParsedQuery{
				Sizes: []SizeFilter{{
					HasMin:   true,
					MinBytes: int64(1.5 * float64(unitGiB)),
					HasMax:   true,
					MaxBytes: 2 * unitGiB,
				}},
			},
		},
		{
			name: "size range kb to gb",
			raw:  "size:50kb-2gb",
			want: ParsedQuery{
				Sizes: []SizeFilter{{
					HasMin:   true,
					MinBytes: 50 * unitKiB,
					HasMax:   true,
					MaxBytes: 2 * unitGiB,
				}},
			},
		},
		{
			name: "size comparison variants",
			raw:  "size:>=100mb size:<=50m size:10MB+",
			want: ParsedQuery{
				Sizes: []SizeFilter{
					{HasMin: true, MinBytes: 100 * unitMiB},
					{HasMax: true, MaxBytes: 50 * unitMiB},
					{HasMin: true, MinBytes: 10 * unitMiB},
				},
			},
		},
		{
			name: "size space between number and unit and inherited left unit",
			raw:  "size: 350 - 550 MiB",
			want: ParsedQuery{
				Sizes: []SizeFilter{{
					HasMin:   true,
					MinBytes: 350 * unitMiB,
					HasMax:   true,
					MaxBytes: 550 * unitMiB,
				}},
			},
		},
		{
			name: "repo with text",
			raw:  "repo:omarchy firefox",
			want: ParsedQuery{
				Repos: []string{"omarchy"},
				Text:  "firefox",
			},
		},
		{
			name: "repo with optional space after colon",
			raw:  "REPO: omarchy, nvim",
			want: ParsedQuery{
				Repos: []string{"omarchy"},
				Text:  "nvim",
			},
		},
		{
			name: "backend source from key-value tokens",
			raw:  "backend:aur source:flatpak from:pacman",
			want: ParsedQuery{
				Backends: []string{"aur"},
				Sources:  []string{"flatpak", "pacman"},
			},
		},
		{
			name: "installed with text",
			raw:  "@installed nvim",
			want: ParsedQuery{
				OnlyInstalled: true,
				Text:          "nvim",
			},
		},
		{
			name: "status aliases",
			raw:  "is:installed @updates is:upgradable @not-installed @orphan is:explicit @foreign",
			want: ParsedQuery{
				OnlyInstalled:  true,
				OnlyUpgradable: true,
				OnlyNotInst:    true,
				OnlyOrphan:     true,
				OnlyExplicit:   true,
				OnlyForeign:    true,
			},
		},
		{
			name: "tight slash and comma separators",
			raw:  "[aur]/size:100M..500M, @explicit/yay",
			want: ParsedQuery{
				Sources: []string{"aur"},
				Sizes: []SizeFilter{{
					HasMin:   true,
					MinBytes: 100 * unitMiB,
					HasMax:   true,
					MaxBytes: 500 * unitMiB,
				}},
				OnlyExplicit: true,
				Text:         "yay",
			},
		},
		{
			name: "preserve slash inside regular text token",
			raw:  "c/c++ [extra]",
			want: ParsedQuery{
				Sources: []string{"extra"},
				Text:    "c/c++",
			},
		},
		{
			name: "partial live typing bracket and size colon",
			raw:  "[aur] / size:",
			want: ParsedQuery{
				Sources: []string{"aur"},
			},
		},
		{
			name: "partial live typing unclosed bracket",
			raw:  "[aur",
			want: ParsedQuery{},
		},
		{
			name: "partial live typing single open bracket",
			raw:  "[",
			want: ParsedQuery{},
		},
		{
			name: "partial live typing empty brackets",
			raw:  "[] [  ] firefox",
			want: ParsedQuery{
				Text: "firefox",
			},
		},
		{
			name: "partial live typing unclosed bracket before slash and size",
			raw:  "[aur / size: 10M+",
			want: ParsedQuery{
				Sizes: []SizeFilter{{
					HasMin:   true,
					MinBytes: 10 * unitMiB,
				}},
			},
		},
		{
			name: "partial live typing bare size number without unit",
			raw:  "[aur] / size: 350",
			want: ParsedQuery{
				Sources: []string{"aur"},
			},
		},
		{
			name: "partial live typing size partial MiB unit",
			raw:  "size: 350Mi",
			want: ParsedQuery{},
		},
		{
			name: "partial live typing size trailing decimal dot",
			raw:  "size: 1.",
			want: ParsedQuery{},
		},
		{
			name: "partial live typing size range missing upper bound",
			raw:  "[aur] / size: 350MB - ",
			want: ParsedQuery{
				Sources: []string{"aur"},
				Sizes: []SizeFilter{{
					HasMin:   true,
					MinBytes: 350 * unitMiB,
				}},
			},
		},
		{
			name: "partial live typing size range upper bound without unit",
			raw:  "[aur] / size: 350MB - 550",
			want: ParsedQuery{
				Sources: []string{"aur"},
				Sizes: []SizeFilter{{
					HasMin:   true,
					MinBytes: 350 * unitMiB,
				}},
			},
		},
		{
			name: "partial live typing size range trailing dot for double dot",
			raw:  "size: 1.5G.",
			want: ParsedQuery{
				Sizes: []SizeFilter{{
					HasMin:   true,
					MinBytes: int64(1.5 * float64(unitGiB)),
				}},
			},
		},
		{
			name: "partial live typing status and key-value prefixes",
			raw:  "@inst is:up repo: [omarchy] nvim",
			want: ParsedQuery{
				Sources: []string{"omarchy"},
				Text:    "nvim",
			},
		},
		{
			name: "size overflow clamps safely to MaxInt64",
			raw:  "size:>999999999999999GB",
			want: ParsedQuery{
				Sizes: []SizeFilter{{
					HasMin:       true,
					MinBytes:     math.MaxInt64,
					MinExclusive: true,
				}},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseQuery(tc.raw)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("ParseQuery(%q)\n got: %#v\nwant: %#v", tc.raw, got, tc.want)
			}
		})
	}
}

func TestSearchInlineFiltersIntegration(t *testing.T) {
	pkgs := []backend.Package{
		{
			Key:           backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "android-studio"},
			Description:   "Official Android IDE",
			InstalledSize: 450 * unitMiB,
			DownloadSize:  390 * unitMiB,
			RepoPriority:  1000,
		},
		{
			Key:           backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "jetbrains-toolbox"},
			Description:   "Manage JetBrains tools",
			InstalledSize: 350 * unitMiB,
			DownloadSize:  120 * unitMiB,
			RepoPriority:  1000,
		},
		{
			Key:           backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "huge-game-bin"},
			Description:   "Large AUR game",
			InstalledSize: 1600 * unitMiB, // ~1.56 GiB
			DownloadSize:  900 * unitMiB,
			RepoPriority:  1000,
		},
		{
			Key:           backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"},
			Description:   "AUR helper",
			InstalledSize: 9 * unitMiB,
			DownloadSize:  3 * unitMiB,
			Installed:     true,
			Foreign:       true,
			Reason:        backend.ReasonExplicit,
			RepoPriority:  1000,
		},
		{
			Key:           backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "aur-unknown-size"},
			Description:   "AUR pkg without precomputed size",
			InstalledSize: 0,
			DownloadSize:  0,
			RepoPriority:  1000,
		},
		{
			Key:           backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"},
			Description:   "Omarchy Firefox",
			InstalledSize: 400 * unitMiB,
			DownloadSize:  86 * unitMiB,
			Installed:     true,
			Upgradable:    true,
			Reason:        backend.ReasonExplicit,
			RepoPriority:  0,
		},
		{
			Key:           backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "neovim"},
			Description:   "Vim-fork editor",
			InstalledSize: 32 * unitMiB,
			DownloadSize:  7 * unitMiB,
			Installed:     true,
			Reason:        backend.ReasonExplicit,
			RepoPriority:  2,
		},
		{
			Key:           backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "orphan-lib"},
			Description:   "Unused library",
			InstalledSize: 5 * unitMiB,
			Installed:     true,
			Orphan:        true,
			Reason:        backend.ReasonDependency,
			RepoPriority:  1,
		},
		{
			Key:          backend.PkgKey{Backend: "pacman", Repo: "multilib", Scope: "system", Name: "steam"},
			Description:  "Valve digital distribution",
			DownloadSize: 4 * unitMiB,
			RepoPriority: 3,
		},
		{
			Key:           backend.PkgKey{Backend: "flatpak", Repo: "flathub (user)", Scope: "user", Name: "org.gimp.GIMP"},
			Description:   "GNU Image Manipulation Program",
			InstalledSize: 520 * unitMiB,
			RepoPriority:  950,
		},
		{
			Key:          backend.PkgKey{Backend: "snap", Repo: "snap", Scope: "system", Name: "code"},
			Description:  "Visual Studio Code",
			DownloadSize: 180 * unitMiB,
			RepoPriority: 960,
		},
		{
			Key:           backend.PkgKey{Backend: "apt", Repo: "main", Scope: "system", Name: "apt-utils"},
			Description:   "APT utility programs",
			InstalledSize: 2 * unitMiB,
			RepoPriority:  1,
		},
		{
			Key:           backend.PkgKey{Backend: "dnf", Repo: "fedora", Scope: "system", Name: "dnf-plugins"},
			Description:   "DNF plugins",
			InstalledSize: 1 * unitMiB,
			RepoPriority:  1,
		},
		{
			Key:           backend.PkgKey{Backend: "zypper", Repo: "repo-oss", Scope: "system", Name: "yast2"},
			Description:   "openSUSE setup tool",
			InstalledSize: 15 * unitMiB,
			RepoPriority:  1,
		},
		{
			Key:           backend.PkgKey{Backend: "apk", Repo: "alpine", Scope: "system", Name: "busybox"},
			Description:   "Size optimized toolbox",
			InstalledSize: 800 * unitKiB,
			RepoPriority:  1,
		},
	}

	idx := NewIndex(pkgs)
	ctx := context.Background()

	names := func(matches []Match) []string {
		out := make([]string, len(matches))
		for i, m := range matches {
			out[i] = pkgs[m.Index].Key.Name
		}
		return out
	}

	t.Run("aur and size range filter-only sorted", func(t *testing.T) {
		got := names(idx.Search(ctx, "[aur] / size: 350MB - 550MB", FilterOptions{}))
		want := []string{"android-studio", "jetbrains-toolbox"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("size greater than excludes equal and zero-size", func(t *testing.T) {
		// 350*MiB (jetbrains-toolbox) must be excluded by strict >; 0-size must fail closed.
		got := names(idx.Search(ctx, "[aur] size:>350MB", FilterOptions{}))
		want := []string{"android-studio", "huge-game-bin"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("size less than fails closed for zero-size", func(t *testing.T) {
		got := names(idx.Search(ctx, "size:<10M", FilterOptions{}))
		// Should NOT include aur-unknown-size (0 size)!
		for _, n := range got {
			if n == "aur-unknown-size" {
				t.Fatalf("zero-size package must fail closed under size:<10M, got %v", got)
			}
		}
		want := []string{"apt-utils", "busybox", "dnf-plugins", "orphan-lib", "steam", "yay-bin"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("size 1.5G..2G", func(t *testing.T) {
		got := names(idx.Search(ctx, "size:1.5G..2G", FilterOptions{}))
		want := []string{"huge-game-bin"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("repo:omarchy firefox", func(t *testing.T) {
		got := names(idx.Search(ctx, "repo:omarchy firefox", FilterOptions{}))
		want := []string{"firefox"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("@installed nvim", func(t *testing.T) {
		got := names(idx.Search(ctx, "@installed nvim", FilterOptions{}))
		want := []string{"neovim"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("all bracket tags for backends and repos", func(t *testing.T) {
		cases := []struct {
			query string
			want  []string
		}{
			{"[omarchy]", []string{"firefox"}},
			{"[extra]", []string{"neovim"}},
			{"[core]", []string{"orphan-lib"}},
			{"[multilib]", []string{"steam"}},
			{"[flathub]", []string{"org.gimp.GIMP"}},
			{"[flatpak]", []string{"org.gimp.GIMP"}},
			{"[snap]", []string{"code"}},
			{"[apt]", []string{"apt-utils"}},
			{"[dnf]", []string{"dnf-plugins"}},
			{"[zypper]", []string{"yast2"}},
			{"[apk]", []string{"busybox"}},
			{"[pacman]", []string{"firefox", "neovim", "orphan-lib", "steam"}},
			{"[core] [extra]", []string{"neovim", "orphan-lib"}},
		}
		for _, tc := range cases {
			got := names(idx.Search(ctx, tc.query, FilterOptions{}))
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("query %q: got %v, want %v", tc.query, got, tc.want)
			}
		}
	})

	t.Run("status filters", func(t *testing.T) {
		if got := names(idx.Search(ctx, "@updates", FilterOptions{})); !reflect.DeepEqual(got, []string{"firefox"}) {
			t.Fatalf("@updates got %v", got)
		}
		if got := names(idx.Search(ctx, "is:upgradable", FilterOptions{})); !reflect.DeepEqual(got, []string{"firefox"}) {
			t.Fatalf("is:upgradable got %v", got)
		}
		if got := names(idx.Search(ctx, "@orphan", FilterOptions{})); !reflect.DeepEqual(got, []string{"orphan-lib"}) {
			t.Fatalf("@orphan got %v", got)
		}
		if got := names(idx.Search(ctx, "is:orphan", FilterOptions{})); !reflect.DeepEqual(got, []string{"orphan-lib"}) {
			t.Fatalf("is:orphan got %v", got)
		}
		if got := names(idx.Search(ctx, "@foreign", FilterOptions{})); !reflect.DeepEqual(got, []string{"yay-bin"}) {
			t.Fatalf("@foreign got %v", got)
		}
		if got := names(idx.Search(ctx, "is:explicit [pacman]", FilterOptions{})); !reflect.DeepEqual(got, []string{"firefox", "neovim"}) {
			t.Fatalf("is:explicit [pacman] got %v", got)
		}
		if got := names(idx.Search(ctx, "@not-installed [pacman]", FilterOptions{})); !reflect.DeepEqual(got, []string{"steam"}) {
			t.Fatalf("@not-installed [pacman] got %v", got)
		}
	})

	t.Run("combines with FilterOptions via AND", func(t *testing.T) {
		// Chip selected "pacman" backend, user adds inline "[omarchy]"
		got := names(idx.Search(ctx, "[omarchy]", FilterOptions{Backend: "pacman"}))
		if !reflect.DeepEqual(got, []string{"firefox"}) {
			t.Fatalf("pacman + [omarchy] got %v", got)
		}
		// Chip selected "omarchy" repo, user adds inline "[aur]" -> disjoint AND -> empty
		gotEmpty := names(idx.Search(ctx, "[aur]", FilterOptions{Repo: "omarchy"}))
		if len(gotEmpty) != 0 {
			t.Fatalf("omarchy + [aur] expected empty, got %v", gotEmpty)
		}
		// Chip selected OnlyInstalled, user adds size:>100MB
		gotInstLarge := names(idx.Search(ctx, "size:>100MB", FilterOptions{OnlyInstalled: true}))
		if !reflect.DeepEqual(gotInstLarge, []string{"firefox"}) {
			t.Fatalf("OnlyInstalled + size:>100MB got %v", gotInstLarge)
		}
	})

	t.Run("size uses max of InstalledSize and DownloadSize", func(t *testing.T) {
		// firefox: InstalledSize=400M, DownloadSize=86M -> effective size is 400M.
		if got := names(idx.Search(ctx, "[omarchy] size:350M..450M", FilterOptions{})); !reflect.DeepEqual(got, []string{"firefox"}) {
			t.Fatalf("expected firefox via InstalledSize=400M, got %v", got)
		}
		// code (snap): InstalledSize=0, DownloadSize=180M -> effective size is 180M.
		if got := names(idx.Search(ctx, "[snap] size:150M..200M", FilterOptions{})); !reflect.DeepEqual(got, []string{"code"}) {
			t.Fatalf("expected code via DownloadSize=180M, got %v", got)
		}
	})

	t.Run("key-value repo backend source from combinations", func(t *testing.T) {
		if got := names(idx.Search(ctx, "backend:pacman repo:extra", FilterOptions{})); !reflect.DeepEqual(got, []string{"neovim"}) {
			t.Fatalf("backend:pacman repo:extra got %v", got)
		}
		if got := names(idx.Search(ctx, "repo:omarchy repo:core", FilterOptions{})); !reflect.DeepEqual(got, []string{"firefox", "orphan-lib"}) {
			t.Fatalf("repo:omarchy repo:core OR got %v", got)
		}
		if got := names(idx.Search(ctx, "source:omarchy", FilterOptions{})); !reflect.DeepEqual(got, []string{"firefox"}) {
			t.Fatalf("source:omarchy got %v", got)
		}
		if got := names(idx.Search(ctx, "from:snap", FilterOptions{})); !reflect.DeepEqual(got, []string{"code"}) {
			t.Fatalf("from:snap got %v", got)
		}
		if got := names(idx.Search(ctx, "repo: flathub", FilterOptions{})); !reflect.DeepEqual(got, []string{"org.gimp.GIMP"}) {
			t.Fatalf("repo: flathub got %v", got)
		}
	})

	t.Run("case sensitivity only considers fuzzy text not uppercase filter tokens", func(t *testing.T) {
		got := names(idx.Search(ctx, "[OMARCHY] / SIZE: >100MB firefox", FilterOptions{}))
		if !reflect.DeepEqual(got, []string{"firefox"}) {
			t.Fatalf("uppercase filter with lowercase text got %v", got)
		}
	})

	t.Run("partial live typing states never crash or drop filter cleanly", func(t *testing.T) {
		gotIncompleteSize := names(idx.Search(ctx, "[aur] / size:", FilterOptions{}))
		wantAUR := []string{"android-studio", "aur-unknown-size", "huge-game-bin", "jetbrains-toolbox", "yay-bin"}
		if !reflect.DeepEqual(gotIncompleteSize, wantAUR) {
			t.Fatalf("[aur] / size: got %v, want %v", gotIncompleteSize, wantAUR)
		}

		gotPartialRange := names(idx.Search(ctx, "[aur] / size: 350MB - ", FilterOptions{}))
		wantGTE350 := []string{"android-studio", "huge-game-bin", "jetbrains-toolbox"}
		if !reflect.DeepEqual(gotPartialRange, wantGTE350) {
			t.Fatalf("[aur] / size: 350MB -  got %v, want %v", gotPartialRange, wantGTE350)
		}

		gotPartialBracket := names(idx.Search(ctx, "[aur", FilterOptions{}))
		if len(gotPartialBracket) != len(pkgs) {
			t.Fatalf("[aur partial bracket expected all %d pkgs, got %d", len(pkgs), len(gotPartialBracket))
		}
	})
}

func BenchmarkParseQuery(b *testing.B) {
	queries := []string{
		"firefox",
		"[aur] / size: 350MB - 550MB",
		"repo:omarchy / @installed / size:>100MB nvim",
	}
	for _, q := range queries {
		b.Run(q, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				_ = ParseQuery(q)
			}
		})
	}
}

func BenchmarkSearch150kInlineFilter(b *testing.B) {
	pkgs := make([]backend.Package, 150000)
	for i := range pkgs {
		repo := "extra"
		bk := "pacman"
		if i%3 == 0 {
			repo = "aur"
			bk = "aur"
		}
		pkgs[i] = backend.Package{
			Key:           backend.PkgKey{Backend: bk, Repo: repo, Scope: "system", Name: fmt.Sprintf("pkg-sample-%06d", i)},
			Description:   "Sample benchmark package entry",
			InstalledSize: int64((i%600)+50) * unitMiB,
			RepoPriority:  i % 4,
		}
	}
	idx := NewIndex(pkgs)
	ctx := context.Background()

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = idx.Search(ctx, "[aur] / size: 350MB - 550MB sample042", FilterOptions{})
	}
}
