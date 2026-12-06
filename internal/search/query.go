package search

import (
	"math"
	"strconv"
	"strings"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

const (
	unitB   int64 = 1
	unitKiB int64 = 1024
	unitMiB int64 = 1024 * 1024
	unitGiB int64 = 1024 * 1024 * 1024
	unitTiB int64 = 1024 * 1024 * 1024 * 1024
)

// SizeFilter constrains package size evaluated against max(InstalledSize, DownloadSize).
// When active, packages whose effective size is <= 0 fail closed.
type SizeFilter struct {
	HasMin       bool
	MinBytes     int64
	MinExclusive bool
	HasMax       bool
	MaxBytes     int64
	MaxExclusive bool
}

// Matches reports whether sizeBytes satisfies the size constraint.
// Packages with unknown/zero size (sizeBytes <= 0) always fail closed when a bound is active.
func (sf SizeFilter) Matches(sizeBytes int64) bool {
	if !sf.HasMin && !sf.HasMax {
		return true
	}
	if sizeBytes <= 0 {
		return false
	}
	if sf.HasMin {
		if sf.MinExclusive {
			if sizeBytes <= sf.MinBytes {
				return false
			}
		} else if sizeBytes < sf.MinBytes {
			return false
		}
	}
	if sf.HasMax {
		if sf.MaxExclusive {
			if sizeBytes >= sf.MaxBytes {
				return false
			}
		} else if sizeBytes > sf.MaxBytes {
			return false
		}
	}
	return true
}

// ParsedQuery holds structured inline filters and the remaining fuzzy text query.
type ParsedQuery struct {
	Text           string
	Repos          []string
	Backends       []string
	Sources        []string
	Sizes          []SizeFilter
	OnlyInstalled  bool
	OnlyNotInst    bool
	OnlyUpgradable bool
	OnlyOrphan     bool
	OnlyExplicit   bool
	OnlyForeign    bool
	OnlyDeps       bool
}

// HasFilters reports whether any inline filter constraint is active.
func (pq ParsedQuery) HasFilters() bool {
	return len(pq.Repos) > 0 ||
		len(pq.Backends) > 0 ||
		len(pq.Sources) > 0 ||
		len(pq.Sizes) > 0 ||
		pq.OnlyInstalled ||
		pq.OnlyNotInst ||
		pq.OnlyUpgradable ||
		pq.OnlyOrphan ||
		pq.OnlyExplicit ||
		pq.OnlyForeign ||
		pq.OnlyDeps
}

// HasSourceFilter reports whether any inline repo, backend, or source filter is present.
func (pq ParsedQuery) HasSourceFilter() bool {
	return len(pq.Repos) > 0 || len(pq.Backends) > 0 || len(pq.Sources) > 0
}

// Matches reports whether pkg satisfies all inline filters in pq.
func (pq ParsedQuery) Matches(pkg backend.Package) bool {
	if pq.OnlyInstalled && !pkg.Installed {
		return false
	}
	if pq.OnlyNotInst && pkg.Installed {
		return false
	}
	if pq.OnlyUpgradable && !pkg.Upgradable {
		return false
	}
	if pq.OnlyOrphan && !pkg.Orphan {
		return false
	}
	if pq.OnlyExplicit && pkg.Reason != backend.ReasonExplicit {
		return false
	}
	if pq.OnlyForeign && !pkg.Foreign {
		return false
	}
	if pq.OnlyDeps && pkg.Reason != backend.ReasonDependency {
		return false
	}
	if len(pq.Backends) > 0 && !matchesAnyFold(pkg.Key.Backend, pq.Backends) {
		return false
	}
	if len(pq.Repos) > 0 || len(pq.Sources) > 0 {
		strippedRepo := stripRepoScope(pkg.Key.Repo)
		matched := false
		for _, r := range pq.Repos {
			if strings.EqualFold(pkg.Key.Repo, r) || strings.EqualFold(strippedRepo, r) {
				matched = true
				break
			}
		}
		if !matched {
			for _, src := range pq.Sources {
				if strings.EqualFold(pkg.Key.Backend, src) ||
					strings.EqualFold(pkg.Key.Repo, src) ||
					strings.EqualFold(strippedRepo, src) {
					matched = true
					break
				}
			}
		}
		if !matched {
			return false
		}
	}
	if len(pq.Sizes) > 0 {
		sz := effectivePackageSize(pkg)
		for _, sf := range pq.Sizes {
			if !sf.Matches(sz) {
				return false
			}
		}
	}
	return true
}

func matchesAnyFold(val string, candidates []string) bool {
	for _, c := range candidates {
		if strings.EqualFold(val, c) {
			return true
		}
	}
	return false
}

func effectivePackageSize(pkg backend.Package) int64 {
	if pkg.InstalledSize > pkg.DownloadSize {
		return pkg.InstalledSize
	}
	return pkg.DownloadSize
}

func stripRepoScope(repo string) string {
	r := strings.TrimSpace(repo)
	lower := strings.ToLower(r)
	for _, suf := range []string{" (user)", " (system)"} {
		if strings.HasSuffix(lower, suf) {
			return strings.TrimSpace(r[:len(r)-len(suf)])
		}
	}
	return r
}

// ParseQuery extracts structured inline filters and remaining fuzzy text from raw.
// It is forgiving of incomplete live-typing states such as "[", "[aur", "size:",
// "size: 350", or "size: 350MB - ".
func ParseQuery(raw string) ParsedQuery {
	var pq ParsedQuery
	var textTokens []string

	s := raw
	n := len(s)
	i := 0

	for i < n {
		// Skip whitespace, commas, and clause-separating slashes.
		for i < n && (isSpaceOrComma(s[i]) || s[i] == '/') {
			i++
		}
		if i >= n {
			break
		}

		// Bracketed repo/backend tag: [aur], [omarchy], [flathub], etc.
		if s[i] == '[' {
			tag, next, ok := parseBracketTag(s, i)
			if ok && tag != "" {
				pq.Sources = append(pq.Sources, strings.ToLower(tag))
			}
			i = next
			continue
		}

		// @status flag tokens: @installed, @updates, @not-installed, @orphan, etc.
		if s[i] == '@' {
			next, consumed := parseAtStatus(s, i, &pq)
			if consumed {
				i = next
				continue
			}
		}

		// Key-value filter tokens: size:, repo:, backend:, source:, from:, is:
		switch {
		case matchPrefixFold(s, i, "size:"):
			sf, hasFilter, next := parseSizeClause(s, i+len("size:"))
			if hasFilter {
				pq.Sizes = append(pq.Sizes, sf)
			}
			i = next
			continue

		case matchPrefixFold(s, i, "repo:"):
			val, next, ok := parseKeyValueWord(s, i+len("repo:"))
			if ok {
				pq.Repos = append(pq.Repos, strings.ToLower(val))
			}
			i = next
			continue

		case matchPrefixFold(s, i, "backend:"):
			val, next, ok := parseKeyValueWord(s, i+len("backend:"))
			if ok {
				pq.Backends = append(pq.Backends, strings.ToLower(val))
			}
			i = next
			continue

		case matchPrefixFold(s, i, "source:"):
			val, next, ok := parseKeyValueWord(s, i+len("source:"))
			if ok {
				pq.Sources = append(pq.Sources, strings.ToLower(val))
			}
			i = next
			continue

		case matchPrefixFold(s, i, "from:"):
			val, next, ok := parseKeyValueWord(s, i+len("from:"))
			if ok {
				pq.Sources = append(pq.Sources, strings.ToLower(val))
			}
			i = next
			continue

		case matchPrefixFold(s, i, "is:"):
			next := parseIsStatus(s, i+len("is:"), &pq)
			i = next
			continue
		}

		// Plain fuzzy text word. Stop before whitespace, commas, '[', or '/'
		// when '/' separates a trailing filter or end-of-clause.
		start := i
		for i < n && !isSpaceOrComma(s[i]) && s[i] != '[' {
			if s[i] == '/' {
				if isSlashFilterBoundary(s, i+1) {
					break
				}
			}
			i++
		}
		if i > start {
			textTokens = append(textTokens, s[start:i])
		}
	}

	if len(textTokens) > 0 {
		pq.Text = strings.Join(textTokens, " ")
	}
	return pq
}

func isSpaceOrComma(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == ','
}

func isHorizSpace(b byte) bool {
	return b == ' ' || b == '\t'
}

func skipHorizSpace(s string, pos int) int {
	for pos < len(s) && isHorizSpace(s[pos]) {
		pos++
	}
	return pos
}

func isSlashFilterBoundary(s string, afterSlash int) bool {
	if afterSlash >= len(s) {
		return true
	}
	b := s[afterSlash]
	return isSpaceOrComma(b) || b == '/' || b == '[' || b == '@' || startsWithFilterKey(s, afterSlash)
}

func startsWithFilterKey(s string, pos int) bool {
	return matchPrefixFold(s, pos, "size:") ||
		matchPrefixFold(s, pos, "repo:") ||
		matchPrefixFold(s, pos, "backend:") ||
		matchPrefixFold(s, pos, "source:") ||
		matchPrefixFold(s, pos, "from:") ||
		matchPrefixFold(s, pos, "is:")
}

func matchPrefixFold(s string, pos int, prefix string) bool {
	if pos+len(prefix) > len(s) {
		return false
	}
	return strings.EqualFold(s[pos:pos+len(prefix)], prefix)
}

func parseBracketTag(s string, pos int) (tag string, next int, ok bool) {
	n := len(s)
	firstSpace := -1
	for j := pos + 1; j < n; j++ {
		switch s[j] {
		case ']':
			return strings.TrimSpace(s[pos+1 : j]), j + 1, true
		case '[', ',', '/', '\n', '\r':
			// Unclosed bracket before another separator/bracket: ignore incomplete tag cleanly.
			if firstSpace >= 0 {
				return "", firstSpace, false
			}
			return "", j, false
		case ' ', '\t':
			if firstSpace < 0 {
				firstSpace = j
			}
		}
	}
	// Unclosed bracket at end of input (e.g. "[" or "[aur" while typing live).
	if firstSpace >= 0 {
		return "", firstSpace, false
	}
	return "", n, false
}

var statusKeywords = []string{
	"installed",
	"updates",
	"upgradable",
	"update",
	"not-installed",
	"uninstalled",
	"orphan",
	"orphans",
	"explicit",
	"foreign",
	"dep",
	"deps",
	"dependency",
}

func applyStatusKeyword(kw string, pq *ParsedQuery) bool {
	switch kw {
	case "installed":
		pq.OnlyInstalled = true
		return true
	case "updates", "upgradable", "update":
		pq.OnlyUpgradable = true
		return true
	case "not-installed", "uninstalled":
		pq.OnlyNotInst = true
		return true
	case "orphan", "orphans":
		pq.OnlyOrphan = true
		return true
	case "explicit":
		pq.OnlyExplicit = true
		return true
	case "foreign":
		pq.OnlyForeign = true
		return true
	case "dep", "deps", "dependency":
		pq.OnlyDeps = true
		return true
	default:
		return false
	}
}

func isStatusKeywordPrefix(s string) bool {
	if s == "" {
		return true
	}
	for _, kw := range statusKeywords {
		if strings.HasPrefix(kw, s) {
			return true
		}
	}
	return false
}

func readWordUntilDelim(s string, pos int) (string, int) {
	n := len(s)
	start := pos
	for pos < n && !isSpaceOrComma(s[pos]) && s[pos] != '[' && s[pos] != '/' {
		pos++
	}
	return s[start:pos], pos
}

func parseAtStatus(s string, pos int, pq *ParsedQuery) (next int, consumed bool) {
	word, end := readWordUntilDelim(s, pos+1)
	lower := strings.ToLower(word)
	if applyStatusKeyword(lower, pq) {
		return end, true
	}
	if isStatusKeywordPrefix(lower) {
		// Incomplete live-typing token such as "@" or "@inst" -> ignore cleanly.
		return end, true
	}
	return pos, false
}

func parseIsStatus(s string, pos int, pq *ParsedQuery) int {
	cur := skipHorizSpace(s, pos)
	hadSpace := cur > pos
	if cur >= len(s) || isSpaceOrComma(s[cur]) || s[cur] == '/' || s[cur] == '[' || s[cur] == '@' || startsWithFilterKey(s, cur) {
		return cur
	}
	word, end := readWordUntilDelim(s, cur)
	lower := strings.ToLower(word)
	if applyStatusKeyword(lower, pq) {
		return end
	}
	if !hadSpace || isStatusKeywordPrefix(lower) {
		return end
	}
	// Space followed by unrelated text (e.g. "is: firefox"): leave text intact.
	return cur
}

func parseKeyValueWord(s string, pos int) (val string, next int, ok bool) {
	cur := skipHorizSpace(s, pos)
	if cur >= len(s) || isSpaceOrComma(s[cur]) || s[cur] == '/' || s[cur] == '[' || s[cur] == '@' || startsWithFilterKey(s, cur) {
		return "", cur, false
	}
	if s[cur] == '"' {
		for j := cur + 1; j < len(s); j++ {
			if s[j] == '"' {
				v := strings.TrimSpace(s[cur+1 : j])
				if v == "" {
					return "", j + 1, false
				}
				return v, j + 1, true
			}
		}
	}
	word, end := readWordUntilDelim(s, cur)
	if word == "" {
		return "", end, false
	}
	return word, end, true
}

func parseSizeClause(s string, pos int) (sf SizeFilter, hasFilter bool, next int) {
	n := len(s)
	cur := skipHorizSpace(s, pos)
	hadSpace := cur > pos
	if cur >= n || isSpaceOrComma(s[cur]) || s[cur] == '/' || s[cur] == '[' || s[cur] == '@' || startsWithFilterKey(s, cur) {
		return SizeFilter{}, false, cur
	}

	// Prefix comparison operator: >=, <=, >, <, =
	var op string
	switch {
	case strings.HasPrefix(s[cur:], ">="):
		op = ">="
		cur += 2
	case strings.HasPrefix(s[cur:], "<="):
		op = "<="
		cur += 2
	case s[cur] == '>':
		op = ">"
		cur++
	case s[cur] == '<':
		op = "<"
		cur++
	case s[cur] == '=':
		op = "="
		cur++
	}
	if op != "" {
		afterOp := skipHorizSpace(s, cur)
		atom := parseSizeAtom(s, afterOp)
		if !atom.hasNum {
			if afterOp == cur && cur < n && !isSpaceOrComma(s[cur]) && s[cur] != '/' && s[cur] != '[' {
				_, end := readWordUntilDelim(s, cur)
				return SizeFilter{}, false, end
			}
			return SizeFilter{}, false, afterOp
		}
		if !atom.hasUnit {
			return SizeFilter{}, false, atom.end
		}
		switch op {
		case ">":
			return SizeFilter{HasMin: true, MinBytes: atom.bytes, MinExclusive: true}, true, atom.end
		case ">=":
			return SizeFilter{HasMin: true, MinBytes: atom.bytes}, true, atom.end
		case "<":
			return SizeFilter{HasMax: true, MaxBytes: atom.bytes, MaxExclusive: true}, true, atom.end
		case "<=":
			return SizeFilter{HasMax: true, MaxBytes: atom.bytes}, true, atom.end
		case "=":
			return SizeFilter{HasMin: true, MinBytes: atom.bytes, HasMax: true, MaxBytes: atom.bytes}, true, atom.end
		}
	}

	// Open-lower range: size:..500M
	if strings.HasPrefix(s[cur:], "..") {
		rhsStart := skipHorizSpace(s, cur+2)
		atom := parseSizeAtom(s, rhsStart)
		if !atom.hasNum {
			return SizeFilter{}, false, rhsStart
		}
		if !atom.hasUnit {
			return SizeFilter{}, false, atom.end
		}
		return SizeFilter{HasMax: true, MaxBytes: atom.bytes}, true, atom.end
	}

	atom1 := parseSizeAtom(s, cur)
	if !atom1.hasNum {
		if !hadSpace {
			_, end := readWordUntilDelim(s, cur)
			return SizeFilter{}, false, end
		}
		return SizeFilter{}, false, cur
	}

	cur = atom1.end
	// Suffix "+" (e.g. size:10MB+)
	if cur < n && s[cur] == '+' {
		cur++
		if !atom1.hasUnit {
			return SizeFilter{}, false, cur
		}
		return SizeFilter{HasMin: true, MinBytes: atom1.bytes}, true, cur
	}

	// Range separator: "-" or ".."
	afterSpace := skipHorizSpace(s, cur)
	sepLen := 0
	if strings.HasPrefix(s[afterSpace:], "..") {
		sepLen = 2
	} else if afterSpace < n && s[afterSpace] == '-' {
		// Treat '-' as a range separator unless directly attached to non-digit text like "350MB-foo".
		if afterSpace+1 == n || isSpaceOrComma(s[afterSpace+1]) || s[afterSpace+1] == '/' || isAsciiDigit(s[afterSpace+1]) || s[afterSpace+1] == '.' {
			sepLen = 1
		}
	} else if afterSpace < n && s[afterSpace] == '.' && (afterSpace+1 == n || isSpaceOrComma(s[afterSpace+1])) {
		// User is halfway through typing ".." (e.g. "size: 1.5G.").
		if atom1.hasUnit {
			return SizeFilter{HasMin: true, MinBytes: atom1.bytes}, true, afterSpace + 1
		}
		return SizeFilter{}, false, afterSpace + 1
	}

	if sepLen == 0 {
		if !atom1.hasUnit {
			return SizeFilter{}, false, cur
		}
		return SizeFilter{HasMin: true, MinBytes: atom1.bytes}, true, cur
	}

	sepEnd := afterSpace + sepLen
	rhsStart := skipHorizSpace(s, sepEnd)
	if rhsStart >= n || isSpaceOrComma(s[rhsStart]) || s[rhsStart] == '/' || s[rhsStart] == '[' || s[rhsStart] == '@' || startsWithFilterKey(s, rhsStart) {
		if atom1.hasUnit {
			return SizeFilter{HasMin: true, MinBytes: atom1.bytes}, true, sepEnd
		}
		return SizeFilter{}, false, sepEnd
	}

	atom2 := parseSizeAtom(s, rhsStart)
	if !atom2.hasNum {
		if atom1.hasUnit {
			return SizeFilter{HasMin: true, MinBytes: atom1.bytes}, true, sepEnd
		}
		return SizeFilter{}, false, sepEnd
	}
	if !atom2.hasUnit {
		if atom1.hasUnit {
			return SizeFilter{HasMin: true, MinBytes: atom1.bytes}, true, atom2.end
		}
		return SizeFilter{}, false, atom2.end
	}

	minBytes := atom1.bytes
	if !atom1.hasUnit {
		// Inherit upper bound's unit when user writes "size: 350 - 550MB".
		minBytes = scaleSizeBytes(atom1.val, atom2.unit)
	}
	return SizeFilter{
		HasMin:   true,
		MinBytes: minBytes,
		HasMax:   true,
		MaxBytes: atom2.bytes,
	}, true, atom2.end
}

type sizeAtom struct {
	hasNum  bool
	val     float64
	hasUnit bool
	unit    int64
	bytes   int64
	end     int
}

func parseSizeAtom(s string, pos int) sizeAtom {
	n := len(s)
	if pos >= n {
		return sizeAtom{end: pos}
	}

	start := pos
	hasDigits := false
	for pos < n && isAsciiDigit(s[pos]) {
		hasDigits = true
		pos++
	}
	if pos < n && s[pos] == '.' {
		// Do not consume ".." range operator as a decimal point.
		if pos+1 < n && isAsciiDigit(s[pos+1]) {
			pos++
			for pos < n && isAsciiDigit(s[pos]) {
				hasDigits = true
				pos++
			}
		} else if hasDigits && (pos+1 == n || (!isAsciiDigit(s[pos+1]) && s[pos+1] != '.')) {
			// Consume trailing decimal dot while typing e.g. "1." -> "1.5G".
			pos++
			return sizeAtom{hasNum: true, end: pos}
		}
	}
	if !hasDigits {
		return sizeAtom{end: start}
	}

	// Reject malformed multi-decimal tokens such as "1.2.3GB".
	if pos < n && s[pos] == '.' && pos+1 < n && isAsciiDigit(s[pos+1]) {
		for pos < n && !isSpaceOrComma(s[pos]) && s[pos] != '/' && s[pos] != '[' && s[pos] != '-' {
			pos++
		}
		return sizeAtom{end: pos}
	}

	numStr := strings.TrimSuffix(s[start:pos], ".")
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return sizeAtom{end: pos}
	}

	// Check attached unit immediately after digits (e.g. "350MB", "1.5G", or partial "350Mi").
	if pos < n && isAsciiAlpha(s[pos]) {
		if mult, unitEnd, ok := matchSizeUnit(s, pos); ok {
			return sizeAtom{
				hasNum:  true,
				val:     val,
				hasUnit: true,
				unit:    mult,
				bytes:   scaleSizeBytes(val, mult),
				end:     unitEnd,
			}
		}
		// Attached letters that are not yet a complete unit (e.g. "350Mi" on the way to "350MiB").
		wordEnd := pos
		for wordEnd < n && isAsciiAlphaNumeric(s[wordEnd]) {
			wordEnd++
		}
		return sizeAtom{hasNum: true, val: val, end: wordEnd}
	}

	// Check space-separated unit (e.g. "350 MB" or partial "350 Mi").
	afterSpace := skipHorizSpace(s, pos)
	if afterSpace > pos && afterSpace < n && isAsciiAlpha(s[afterSpace]) {
		if mult, unitEnd, ok := matchSizeUnit(s, afterSpace); ok {
			return sizeAtom{
				hasNum:  true,
				val:     val,
				hasUnit: true,
				unit:    mult,
				bytes:   scaleSizeBytes(val, mult),
				end:     unitEnd,
			}
		}
		wordEnd := afterSpace
		for wordEnd < n && isAsciiAlphaNumeric(s[wordEnd]) {
			wordEnd++
		}
		if isUnitPrefix(strings.ToLower(s[afterSpace:wordEnd])) {
			return sizeAtom{hasNum: true, val: val, end: wordEnd}
		}
	}

	return sizeAtom{hasNum: true, val: val, end: pos}
}

type unitDef struct {
	suffix string
	mult   int64
}

var sizeUnits = []unitDef{
	{"bytes", unitB},
	{"byte", unitB},
	{"tib", unitTiB},
	{"tb", unitTiB},
	{"gib", unitGiB},
	{"gb", unitGiB},
	{"mib", unitMiB},
	{"mb", unitMiB},
	{"kib", unitKiB},
	{"kb", unitKiB},
	{"t", unitTiB},
	{"g", unitGiB},
	{"m", unitMiB},
	{"k", unitKiB},
	{"b", unitB},
}

func matchSizeUnit(s string, pos int) (mult int64, end int, ok bool) {
	for _, u := range sizeUnits {
		if matchPrefixFold(s, pos, u.suffix) {
			e := pos + len(u.suffix)
			if e == len(s) || !isAsciiAlphaNumeric(s[e]) {
				return u.mult, e, true
			}
		}
	}
	return 0, pos, false
}

func isUnitPrefix(lower string) bool {
	if lower == "" {
		return false
	}
	for _, u := range sizeUnits {
		if strings.HasPrefix(u.suffix, lower) {
			return true
		}
	}
	return false
}

func scaleSizeBytes(val float64, mult int64) int64 {
	if math.IsNaN(val) || val <= 0 || mult <= 0 {
		return 0
	}
	scaled := val * float64(mult)
	if math.IsInf(scaled, 0) || scaled >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return int64(math.Round(scaled))
}

func isAsciiDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func isAsciiAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isAsciiAlphaNumeric(b byte) bool {
	return isAsciiDigit(b) || isAsciiAlpha(b) || b == '_'
}
