// Package apt implements the Debian/Ubuntu/Mint APT PackageProvider and
// Pin-Priority RepoManager backends.
package apt

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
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
			// Keep newer/higher entry or different repo; avoid flooding duplicates from same stanza.
			if pkgs[idx].Key.Repo == repo {
				pkgs[idx] = pkg
				continue
			}
		}
		seen[name] = len(pkgs)
		pkgs = append(pkgs, pkg)
	}
	return pkgs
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

// parseAptPolicy parses `apt-cache policy` into configured remote repository sources.
func parseAptPolicy(raw string) []backend.RepoInfo {
	var repos []backend.RepoInfo
	seen := make(map[string]bool)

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
				}
			}
			if suite == "" {
				suite = archive
			}
		}
		if suite == "" && len(fields) >= 3 {
			suite = fields[2]
		}
		id := suite
		if id == "" {
			id = src
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		repos = append(repos, backend.RepoInfo{
			ID:       id,
			Backend:  "apt",
			Source:   src,
			Detail:   fmt.Sprintf("Pin-Priority=%d · %s", prio, releaseMeta),
			Priority: prio,
			Enabled:  true,
		})
	}
	sort.SliceStable(repos, func(i, j int) bool {
		return repos[i].Priority > repos[j].Priority
	})
	for i := range repos {
		repos[i].Priority = i + 1
	}
	return repos
}

// buildAptPreferences generates deterministic /etc/apt/preferences.d/99-pkgmgr.pref pins.
func buildAptPreferences(orderedIDs []string) string {
	var b strings.Builder
	b.WriteString("# Managed by pkgmgr — safe APT repository pin priorities\n\n")
	for i, id := range orderedIDs {
		prio := max(100, 990-i*50)
		b.WriteString("Package: *\n")
		b.WriteString("Pin: release n=" + id + "\n")
		b.WriteString(fmt.Sprintf("Pin-Priority: %d\n\n", prio))
	}
	return b.String()
}
