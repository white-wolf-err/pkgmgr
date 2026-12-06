// Package apt implements the Debian/Ubuntu/Mint APT PackageProvider and
// Pin-Priority RepoManager backends.
package apt

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/white-wolf-err/rig/internal/backend"
)

// parseDumpAvail parses `apt-cache dumpavail` RFC-822 stanzas into Package entries.
func parseDumpAvail(raw string, repoPrio map[string]int) []backend.Package {
	blocks := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n\n")
	pkgs := make([]backend.Package, 0, len(blocks))
	seen := make(map[string]int)

	for _, blk := range blocks {
		if strings.TrimSpace(blk) == "" {
			continue
		}
		fields := parseDeb822(blk)
		name := fields["package"]
		if name == "" {
			continue
		}
		ver := fields["version"]
		repo := sectionRepo(fields["section"], fields["origin"])
		if repo == "" {
			repo = "apt"
		}
		prio := 10
		if p, ok := repoPrio[repo]; ok {
			prio = p
		}

		dlSize, _ := strconv.ParseInt(strings.TrimSpace(fields["size"]), 10, 64)
		instKiB, _ := strconv.ParseInt(strings.TrimSpace(fields["installed-size"]), 10, 64)
		desc := firstLine(fields["description"])

		pkg := backend.Package{
			Key: backend.PkgKey{
				Backend: "apt",
				Repo:    repo,
				Scope:   "system",
				Name:    name,
			},
			Version:       ver,
			Description:   desc,
			URL:           fields["homepage"],
			Architecture:  fields["architecture"],
			Packager:      fields["maintainer"],
			DownloadSize:  dlSize,
			InstalledSize: instKiB * 1024,
			DependsOn:     splitCSV(fields["depends"]),
			Provides:      splitCSV(fields["provides"]),
			Conflicts:     splitCSV(fields["conflicts"]),
			Replaces:      splitCSV(fields["replaces"]),
			SHA256Sum:     fields["sha256"],
			RepoPriority:  prio,
		}
		if fields["essential"] == "yes" {
			pkg.Protected = true
			pkg.ProtectReason = "Essential Debian/Ubuntu package"
		}

		if idx, dup := seen[name]; dup {
			// Keep newest version for same repo; preserve distinct repos.
			if pkgs[idx].Key.Repo == repo {
				if compareDebVersions(pkg.Version, pkgs[idx].Version) > 0 {
					pkgs[idx] = pkg
				}
				continue
			}
		}
		seen[name] = len(pkgs)
		pkgs = append(pkgs, pkg)
	}
	return pkgs
}

// compareDebVersions compares two Debian package versions (<epoch>:<upstream>-<rev>)
// using dpkg version ordering rules (~ sorts before everything, numeric runs numerically).
func compareDebVersions(a, b string) int {
	if a == b {
		return 0
	}
	ea, ra := splitDebEpoch(a)
	eb, rb := splitDebEpoch(b)
	if ea != eb {
		if ea < eb {
			return -1
		}
		return 1
	}
	ua, da := splitDebRevision(ra)
	ub, db := splitDebRevision(rb)
	if c := compareDebPart(ua, ub); c != 0 {
		return c
	}
	return compareDebPart(da, db)
}

func splitDebEpoch(v string) (int, string) {
	if idx := strings.IndexByte(v, ':'); idx >= 0 {
		ep, err := strconv.Atoi(v[:idx])
		if err == nil {
			return ep, v[idx+1:]
		}
	}
	return 0, v
}

func splitDebRevision(v string) (string, string) {
	if idx := strings.LastIndexByte(v, '-'); idx >= 0 {
		return v[:idx], v[idx+1:]
	}
	return v, ""
}

func debCharOrder(c byte) int {
	if c == '~' {
		return -1
	}
	if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
		return int(c)
	}
	return int(c) + 256
}

func compareDebPart(a, b string) int {
	ia, ib := 0, 0
	for ia < len(a) || ib < len(b) {
		// Compare non-digit segments.
		for (ia < len(a) && (a[ia] < '0' || a[ia] > '9')) || (ib < len(b) && (b[ib] < '0' || b[ib] > '9')) {
			ca := 0
			if ia < len(a) {
				if a[ia] >= '0' && a[ia] <= '9' {
					ca = 0
				} else {
					ca = debCharOrder(a[ia])
				}
			}
			cb := 0
			if ib < len(b) {
				if b[ib] >= '0' && b[ib] <= '9' {
					cb = 0
				} else {
					cb = debCharOrder(b[ib])
				}
			}
			if ca != cb {
				if ca < cb {
					return -1
				}
				return 1
			}
			if ia < len(a) && (a[ia] < '0' || a[ia] > '9') {
				ia++
			}
			if ib < len(b) && (b[ib] < '0' || b[ib] > '9') {
				ib++
			}
		}
		// Skip leading zeros and compare digit segments numerically.
		for ia < len(a) && a[ia] == '0' {
			ia++
		}
		for ib < len(b) && b[ib] == '0' {
			ib++
		}
		startA, startB := ia, ib
		for ia < len(a) && a[ia] >= '0' && a[ia] <= '9' {
			ia++
		}
		for ib < len(b) && b[ib] >= '0' && b[ib] <= '9' {
			ib++
		}
		lenA, lenB := ia-startA, ib-startB
		if lenA != lenB {
			if lenA < lenB {
				return -1
			}
			return 1
		}
		if numA, numB := a[startA:ia], b[startB:ib]; numA != numB {
			if numA < numB {
				return -1
			}
			return 1
		}
	}
	return 0
}

func parseDeb822(blk string) map[string]string {
	out := make(map[string]string)
	var curKey string
	for _, line := range strings.Split(blk, "\n") {
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			if curKey != "" {
				out[curKey] += "\n" + strings.TrimSpace(line)
			}
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		curKey = strings.ToLower(strings.TrimSpace(k))
		out[curKey] = strings.TrimSpace(v)
	}
	return out
}

func firstLine(s string) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return strings.TrimSpace(s[:idx])
	}
	return strings.TrimSpace(s)
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func sectionRepo(section, origin string) string {
	if origin != "" {
		return strings.ToLower(origin)
	}
	if strings.Contains(section, "/") {
		comp, _, _ := strings.Cut(section, "/")
		if comp != "" {
			return strings.ToLower(comp)
		}
	}
	return "main"
}

// parseDpkgInstalled parses `dpkg-query -W -f='${Package}\t${Version}\t${Installed-Size}\t${Architecture}\t${Essential}\t${Status}\t${binary:Summary}\n'`.
func parseDpkgInstalled(raw string, manualSet, autoSet, holdSet map[string]struct{}) []backend.Package {
	var pkgs []backend.Package
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 6 {
			continue
		}
		status := strings.ToLower(parts[5])
		if !strings.Contains(status, "installed") {
			continue
		}
		name := strings.TrimSpace(parts[0])
		ver := strings.TrimSpace(parts[1])
		instKiB, _ := strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64)
		arch := strings.TrimSpace(parts[3])
		essential := strings.EqualFold(strings.TrimSpace(parts[4]), "yes")
		summary := ""
		if len(parts) >= 7 {
			summary = strings.TrimSpace(parts[6])
		}

		reason := backend.ReasonUnknown
		if _, ok := manualSet[name]; ok {
			reason = backend.ReasonExplicit
		} else if _, ok := autoSet[name]; ok {
			reason = backend.ReasonDependency
		}

		var prot bool
		var protReason string
		if essential {
			prot = true
			protReason = "Essential package"
		}
		if _, held := holdSet[name]; held {
			prot = true
			if protReason != "" {
				protReason += " · held via apt-mark"
			} else {
				protReason = "Held via apt-mark"
			}
		}

		pkgs = append(pkgs, backend.Package{
			Key: backend.PkgKey{
				Backend: "apt",
				Repo:    "apt",
				Scope:   "system",
				Name:    name,
			},
			Version:          ver,
			InstalledVersion: ver,
			Description:      summary,
			Architecture:     arch,
			InstalledSize:    instKiB * 1024,
			Installed:        true,
			Protected:        prot,
			ProtectReason:    protReason,
			Reason:           reason,
			RepoPriority:     1,
		})
	}
	return pkgs
}

// parseAptSimInst parses `apt-get -s -o Debug::NoLocking=true upgrade` or `install`/`remove` lines:
// `Inst bash [5.2.15-2] (5.2.15-2+deb12u1 Debian:12/bookworm [amd64])`
// `Remv obsolete-pkg [1.0-1]`
// `Purg obsolete-pkg [1.0-1]`
func parseAptSimulate(raw string) ([]backend.UpdateItem, []backend.DryRunItem) {
	var updates []backend.UpdateItem
	var items []backend.DryRunItem

	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "Inst "):
			rest := strings.TrimPrefix(line, "Inst ")
			fields := strings.Fields(rest)
			if len(fields) < 2 {
				continue
			}
			name := fields[0]
			parenIdx := strings.Index(rest, "(")
			oldVer := ""
			searchBeforeParen := rest
			if parenIdx >= 0 {
				searchBeforeParen = rest[:parenIdx]
			}
			if idx := strings.Index(searchBeforeParen, "["); idx >= 0 {
				if end := strings.Index(searchBeforeParen[idx:], "]"); end > 1 {
					oldVer = searchBeforeParen[idx+1 : idx+end]
				}
			}
			newVer := ""
			repo := "apt"
			if parenIdx >= 0 {
				if end := strings.Index(rest[parenIdx:], ")"); end > 1 {
					inner := strings.Fields(rest[parenIdx+1 : parenIdx+end])
					if len(inner) >= 1 {
						newVer = inner[0]
					}
					if len(inner) >= 2 {
						repo = inner[1]
					}
				}
			}
			action := "install"
			if oldVer != "" {
				action = "upgrade"
				updates = append(updates, backend.UpdateItem{
					Key: backend.PkgKey{
						Backend: "apt",
						Repo:    repo,
						Scope:   "system",
						Name:    name,
					},
					CurrentVersion: oldVer,
					NewVersion:     newVer,
				})
			}
			items = append(items, backend.DryRunItem{
				Key: backend.PkgKey{
					Backend: "apt",
					Repo:    repo,
					Scope:   "system",
					Name:    name,
				},
				Version: newVer,
				Action:  action,
			})
		case strings.HasPrefix(line, "Remv ") || strings.HasPrefix(line, "Purg "):
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				ver := ""
				if len(fields) >= 3 {
					ver = strings.Trim(fields[2], "[]")
				}
				items = append(items, backend.DryRunItem{
					Key: backend.PkgKey{
						Backend: "apt",
						Repo:    "apt",
						Scope:   "system",
						Name:    fields[1],
					},
					Version: ver,
					Action:  "remove",
				})
			}
		}
	}
	return updates, items
}

type aptPolicyEntry struct {
	Info    backend.RepoInfo
	PinExpr string
	suite   string
	archive string
	origin  string
}

// parseAptPolicy parses `apt-cache policy` into configured remote repository sources.
func parseAptPolicy(raw string) []backend.RepoInfo {
	entries := parseAptPolicyEntries(raw)
	out := make([]backend.RepoInfo, len(entries))
	for i, e := range entries {
		out[i] = e.Info
	}
	return out
}

func parseAptPolicyEntries(raw string) []aptPolicyEntry {
	var rawEntries []aptPolicyEntry
	suiteArchives := make(map[string]map[string]struct{})
	seenTuple := make(map[string]bool)

	lines := strings.Split(raw, "\n")
	for i := 0; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		fields := strings.Fields(trimmed)
		if len(fields) < 2 {
			continue
		}
		prio, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		src := fields[1]
		if src == "/var/lib/dpkg/status" {
			continue
		}
		suite := ""
		archive := ""
		origin := ""
		label := ""
		releaseMeta := ""
		if i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "release ") {
			releaseMeta = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(lines[i+1]), "release "))
			for _, tok := range strings.Split(releaseMeta, ",") {
				k, v, ok := strings.Cut(strings.TrimSpace(tok), "=")
				if !ok {
					continue
				}
				switch k {
				case "n":
					suite = v
				case "a":
					archive = v
				case "o":
					origin = v
				case "l":
					label = v
				}
			}
		}
		fallback := ""
		if len(fields) >= 3 {
			fallback = fields[2]
		}
		tupleKey := strings.Join([]string{origin, label, archive, suite}, "\x00")
		if origin == "" && archive == "" && suite == "" {
			tupleKey = src
		}
		if seenTuple[tupleKey] {
			continue
		}
		seenTuple[tupleKey] = true

		if suite != "" && archive != "" {
			if suiteArchives[suite] == nil {
				suiteArchives[suite] = make(map[string]struct{})
			}
			suiteArchives[suite][archive] = struct{}{}
		}
		rawEntries = append(rawEntries, aptPolicyEntry{
			Info: backend.RepoInfo{
				Backend:  "apt",
				Source:   src,
				Detail:   fmt.Sprintf("Pin-Priority=%d · %s", prio, releaseMeta),
				Priority: prio,
				Enabled:  true,
			},
			suite:   suite,
			archive: archive,
			origin:  origin,
		})
		_ = fallback
	}

	// Count base IDs across distinct origins so colliding third-party repos can be disambiguated.
	baseCounts := make(map[string]int, len(rawEntries))
	baseIDs := make([]string, len(rawEntries))
	for i, e := range rawEntries {
		base := e.suite
		if len(suiteArchives[e.suite]) > 1 && e.archive != "" {
			// Ubuntu / multi-archive distros share n=<codename> across noble, noble-updates, noble-security.
			base = e.archive
		}
		if base == "" {
			base = e.archive
		}
		if base == "" {
			base = e.Info.Source
		}
		baseIDs[i] = base
		baseCounts[base]++
	}

	entries := make([]aptPolicyEntry, 0, len(rawEntries))
	seenID := make(map[string]bool, len(rawEntries))
	for i, e := range rawEntries {
		id := baseIDs[i]
		needOrigin := baseCounts[id] > 1 && e.origin != ""
		if needOrigin {
			id = id + " (" + e.origin + ")"
		}
		if seenID[id] {
			continue
		}
		seenID[id] = true

		var pinParts []string
		if len(suiteArchives[e.suite]) > 1 && e.archive != "" {
			pinParts = append(pinParts, "a="+e.archive)
			if e.suite != "" {
				pinParts = append(pinParts, "n="+e.suite)
			}
		} else if e.suite != "" {
			pinParts = append(pinParts, "n="+e.suite)
		} else if e.archive != "" {
			pinParts = append(pinParts, "a="+e.archive)
		}
		if needOrigin || (len(pinParts) == 0 && e.origin != "") {
			pinParts = append(pinParts, "o="+e.origin)
		}

		e.Info.ID = id
		e.PinExpr = strings.Join(pinParts, ",")
		entries = append(entries, e)
	}

	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].Info.Priority > entries[j].Info.Priority
	})
	for i := range entries {
		entries[i].Info.Priority = i + 1
	}
	return entries
}

// buildAptPreferences generates deterministic /etc/apt/preferences.d/99-rig.pref pins.
func buildAptPreferences(orderedIDs []string) string {
	return buildAptPreferencesWithPins(orderedIDs, nil)
}

func buildAptPreferencesWithPins(orderedIDs []string, pinByID map[string]string) string {
	var b strings.Builder
	b.WriteString("# Managed by rig — safe APT repository pin priorities\n\n")
	for i, id := range orderedIDs {
		prio := max(100, 990-i*50)
		pin := strings.TrimSpace(pinByID[id])
		if pin == "" {
			pin = "n=" + id
		}
		b.WriteString("Package: *\n")
		b.WriteString("Pin: release " + pin + "\n")
		b.WriteString(fmt.Sprintf("Pin-Priority: %d\n\n", prio))
	}
	return b.String()
}
