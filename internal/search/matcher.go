// Package search implements sharded parallel fuzzy matching backed by
// fzf's FuzzyMatchV2 algorithm with precomputed character slices and cancellation.
package search

import (
	"context"
	"runtime"
	"sort"
	"strings"
	"sync"
	"unicode"

	"github.com/junegunn/fzf/src/algo"
	"github.com/junegunn/fzf/src/util"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

// FilterOptions restricts search results by repository, backend, or installation state.
type FilterOptions struct {
	Repo               string
	Backend            string
	OnlyInstalled      bool
	OnlyNotInst        bool
	OnlyExplicit       bool
	OnlyDeps           bool
	OnlyForeign        bool
	OnlyUpgradable     bool
	OnlyOrphan         bool
	PrioritizeZeroPrio bool
}

// Match represents one matched package index along with match score and highlight positions.
type Match struct {
	Index     int
	Score     int
	Positions []int
}

type precomputedItem struct {
	nameChars util.Chars
	nameLower string
	descLower string
	nameLen   int
	repoPrio  int
	name      string
}

// Index holds a precomputed immutable snapshot of packages for fast parallel search.
type Index struct {
	pkgs  []backend.Package
	items []precomputedItem
}

// NewIndex builds a search Index from pkgs. Callers must not mutate pkgs afterward.
func NewIndex(pkgs []backend.Package) *Index {
	items := make([]precomputedItem, len(pkgs))
	for i, p := range pkgs {
		items[i] = precomputedItem{
			nameChars: util.ToChars([]byte(p.Key.Name)),
			nameLower: strings.ToLower(p.Key.Name),
			descLower: strings.ToLower(p.Description),
			nameLen:   len(p.Key.Name),
			repoPrio:  p.RepoPriority,
			name:      p.Key.Name,
		}
	}
	return &Index{pkgs: pkgs, items: items}
}

// Len returns the number of indexed packages.
func (idx *Index) Len() int {
	if idx == nil {
		return 0
	}
	return len(idx.pkgs)
}

// Search matches query against the indexed packages in parallel across CPU shards.
// Structured inline filters in query (e.g. "[aur] / size: 350MB - 550MB") are
// parsed and combined via AND with opts. Returned positions correspond to character
// offsets within Package.Key.Name.
func (idx *Index) Search(ctx context.Context, query string, opts FilterOptions) []Match {
	if idx == nil || len(idx.pkgs) == 0 {
		return nil
	}

	pq := ParseQuery(query)
	text := pq.Text
	hasInline := pq.HasFilters()
	hasSourceFilter := opts.Repo != "" || opts.Backend != "" || pq.HasSourceFilter()

	if text == "" {
		return idx.filterOnly(ctx, opts, pq, hasInline, hasSourceFilter)
	}

	caseSensitive := hasUpper(text)
	if !caseSensitive {
		text = strings.ToLower(text)
	}
	pattern := []rune(text)
	queryLower := strings.ToLower(text)

	workers := max(1, runtime.NumCPU())
	if len(idx.pkgs) < 512 {
		workers = 1
	}

	chunkSize := (len(idx.pkgs) + workers - 1) / workers
	shardResults := make([][]Match, workers)
	var wg sync.WaitGroup

	for w := 0; w < workers; w++ {
		start := w * chunkSize
		if start >= len(idx.pkgs) {
			break
		}
		end := min(len(idx.pkgs), start+chunkSize)

		wg.Add(1)
		go func(shard, lo, hi int) {
			defer wg.Done()
			slab := util.MakeSlab(16*1024, 2048)
			local := make([]Match, 0, 64)

			for i := lo; i < hi; i++ {
				if i&255 == 0 && ctx.Err() != nil {
					return
				}
				if !matchesFilter(idx.pkgs[i], opts) {
					continue
				}
				if hasInline && !pq.Matches(idx.pkgs[i]) {
					continue
				}

				chars := idx.items[i].nameChars
				res, pos := algo.FuzzyMatchV2(caseSensitive, true, true, &chars, pattern, true, slab)
				if res.Start >= 0 {
					var positions []int
					if pos != nil {
						positions = *pos
					}
					local = append(local, Match{
						Index:     i,
						Score:     res.Score,
						Positions: positions,
					})
					continue
				}

				// Fallback substring check on description at lower rank so functional queries
				// (e.g. "terminal" or "json") still discover packages smoothly.
				if strings.Contains(idx.items[i].descLower, queryLower) {
					local = append(local, Match{
						Index: i,
						Score: 1,
					})
				}
			}
			shardResults[shard] = local
		}(w, start, end)
	}
	wg.Wait()

	if ctx.Err() != nil {
		return nil
	}

	total := 0
	for _, s := range shardResults {
		total += len(s)
	}
	out := make([]Match, 0, total)
	for _, s := range shardResults {
		out = append(out, s...)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		pi, pj := idx.items[out[i].Index], idx.items[out[j].Index]
		if opts.PrioritizeZeroPrio && !hasSourceFilter {
			prefI := pi.repoPrio == 0
			prefJ := pj.repoPrio == 0
			if prefI != prefJ {
				return prefI
			}
		}
		if pi.nameLower == pj.nameLower && pi.repoPrio != pj.repoPrio {
			return pi.repoPrio < pj.repoPrio
		}
		if pi.nameLen != pj.nameLen {
			return pi.nameLen < pj.nameLen
		}
		if pi.nameLower != pj.nameLower {
			return pi.nameLower < pj.nameLower
		}
		if pi.repoPrio != pj.repoPrio {
			return pi.repoPrio < pj.repoPrio
		}
		return pi.name < pj.name
	})
	return out
}

func (idx *Index) filterOnly(ctx context.Context, opts FilterOptions, pq ParsedQuery, hasInline, hasSourceFilter bool) []Match {
	out := make([]Match, 0, len(idx.pkgs))
	for i, pkg := range idx.pkgs {
		if i&511 == 0 && ctx.Err() != nil {
			return nil
		}
		if !matchesFilter(pkg, opts) {
			continue
		}
		if hasInline && !pq.Matches(pkg) {
			continue
		}
		out = append(out, Match{Index: i})
	}
	sort.Slice(out, func(i, j int) bool {
		pi, pj := idx.items[out[i].Index], idx.items[out[j].Index]
		// When browsing all sources without an explicit repo filter, show an
		// explicitly preferred repository (repoPrio == 0) first, then primary OS
		// repositories, then secondary catalogs (AUR/Flatpak/Snap, prio >= 900).
		if !hasSourceFilter {
			if opts.PrioritizeZeroPrio {
				prefI := pi.repoPrio == 0
				prefJ := pj.repoPrio == 0
				if prefI != prefJ {
					return prefI
				}
			}
			secI := pi.repoPrio >= 900
			secJ := pj.repoPrio >= 900
			if secI != secJ {
				return !secI
			}
		}
		if pi.nameLower != pj.nameLower {
			return pi.nameLower < pj.nameLower
		}
		if pi.name != pj.name {
			return pi.name < pj.name
		}
		return pi.repoPrio < pj.repoPrio
	})
	return out
}

func matchesFilter(pkg backend.Package, opts FilterOptions) bool {
	if opts.Repo != "" && !strings.EqualFold(pkg.Key.Repo, opts.Repo) && !strings.EqualFold(stripRepoScope(pkg.Key.Repo), opts.Repo) {
		return false
	}
	if opts.Backend != "" && !strings.EqualFold(pkg.Key.Backend, opts.Backend) {
		return false
	}
	if opts.OnlyInstalled && !pkg.Installed {
		return false
	}
	if opts.OnlyNotInst && pkg.Installed {
		return false
	}
	if opts.OnlyExplicit && pkg.Reason != backend.ReasonExplicit {
		return false
	}
	if opts.OnlyDeps && pkg.Reason != backend.ReasonDependency {
		return false
	}
	if opts.OnlyForeign && !pkg.Foreign {
		return false
	}
	if opts.OnlyUpgradable && !pkg.Upgradable {
		return false
	}
	if opts.OnlyOrphan && !pkg.Orphan {
		return false
	}
	return true
}

func hasUpper(s string) bool {
	for _, r := range s {
		if unicode.IsUpper(r) {
			return true
		}
	}
	return false
}
