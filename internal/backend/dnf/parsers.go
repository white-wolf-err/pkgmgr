// Package dnf implements the Fedora/RHEL DNF PackageProvider and RepoManager backends.
package dnf

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/white-wolf-err/rig/internal/backend"
)

// parseRepoquery parses `dnf -q repoquery --available --qf '%{repoid}\t%{name}\t%{evr}\t%{downloadsize}\t%{installsize}\t%{arch}\t%{summary}\n'`.
func parseRepoquery(raw string, prioMap map[string]int) []backend.Package {
	var pkgs []backend.Package
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 7)
		if len(parts) < 3 {
			continue
		}
		repo := strings.TrimSpace(parts[0])
		name := strings.TrimSpace(parts[1])
		ver := strings.TrimSpace(parts[2])
		if name == "" {
			continue
		}
		var dlSize, instSize int64
		var arch, summary string
		if len(parts) > 3 {
			dlSize, _ = strconv.ParseInt(strings.TrimSpace(parts[3]), 10, 64)
		}
		if len(parts) > 4 {
			instSize, _ = strconv.ParseInt(strings.TrimSpace(parts[4]), 10, 64)
		}
		if len(parts) > 5 {
			arch = strings.TrimSpace(parts[5])
		}
		if len(parts) > 6 {
			summary = strings.TrimSpace(parts[6])
		}
		prio := 50
		if p, ok := prioMap[repo]; ok {
			prio = p
		}
		pkgs = append(pkgs, backend.Package{
			Key: backend.PkgKey{
				Backend: "dnf",
				Repo:    repo,
				Scope:   "system",
				Name:    name,
			},
			Version:       ver,
			Description:   summary,
			Architecture:  arch,
			DownloadSize:  dlSize,
			InstalledSize: instSize,
			RepoPriority:  prio,
		})
	}
	return pkgs
}

// parseRpmInstalled parses `rpm -qa --qf '%{NAME}\t%{EVR}\t%{SIZE}\t%{ARCH}\t%{SUMMARY}\n'`.
func parseRpmInstalled(raw string, userSet, orphanSet map[string]struct{}, prot map[string]string) []backend.Package {
	var pkgs []backend.Package
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 5)
		if len(parts) < 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		if name == "" || name == "gpg-pubkey" {
			continue
		}
		ver := strings.TrimSpace(parts[1])
		var sz int64
		var arch, summary string
		if len(parts) > 2 {
			sz, _ = strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64)
		}
		if len(parts) > 3 {
			arch = strings.TrimSpace(parts[3])
		}
		if len(parts) > 4 {
			summary = strings.TrimSpace(parts[4])
		}
		reason := backend.ReasonDependency
		if _, ok := userSet[name]; ok {
			reason = backend.ReasonExplicit
		}
		_, isOrphan := orphanSet[name]
		protReason, isProt := prot[name]

		pkgs = append(pkgs, backend.Package{
			Key: backend.PkgKey{
				Backend: "dnf",
				Repo:    "dnf",
				Scope:   "system",
				Name:    name,
			},
			Version:          ver,
			InstalledVersion: ver,
			Description:      summary,
			Architecture:     arch,
			InstalledSize:    sz,
			Installed:        true,
			Orphan:           isOrphan,
			Protected:        isProt,
			ProtectReason:    protReason,
			Reason:           reason,
			RepoPriority:     1,
		})
	}
	return pkgs
}

// parseCheckUpdate parses `dnf -q check-update` lines (`<name>.<arch> <newver> <repo>`).
func parseCheckUpdate(raw string, curVerByName map[string]string) []backend.UpdateItem {
	var updates []backend.UpdateItem
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		if strings.HasPrefix(fields[0], "Last metadata") || strings.HasPrefix(fields[0], "Obsoleting") || strings.HasPrefix(fields[0], "Security:") {
			continue
		}
		name := fields[0]
		if dot := strings.LastIndex(name, "."); dot > 0 {
			name = name[:dot]
		}
		newVer := fields[1]
		repo := fields[2]
		cur := curVerByName[name]
		if cur == "" {
			cur = "installed"
		}
		updates = append(updates, backend.UpdateItem{
			Key: backend.PkgKey{
				Backend: "dnf",
				Repo:    repo,
				Scope:   "system",
				Name:    name,
			},
			CurrentVersion: cur,
			NewVersion:     newVer,
		})
	}
	return updates
}

func dnfHostArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "i686"
	default:
		return runtime.GOARCH
	}
}

type dnfInfoStanza struct {
	installed bool
	fields    map[string][]string
}

func (s dnfInfoStanza) first(keys ...string) string {
	for _, k := range keys {
		if vals := s.fields[k]; len(vals) > 0 {
			return strings.TrimSpace(strings.Join(vals, " "))
		}
	}
	return ""
}

// parseDnfInfo parses `dnf -q info <pkg>` output while keeping Installed vs
// Available and multi-arch stanzas isolated and preserving SPDX licenses.
func parseDnfInfo(raw string, base backend.Package) backend.Package {
	pkg := base
	var stanzas []dnfInfoStanza
	var cur *dnfInfoStanza
	var curKey string
	sectionInstalled := false

	flush := func() {
		if cur != nil && len(cur.fields) > 0 {
			stanzas = append(stanzas, *cur)
		}
		cur = nil
		curKey = ""
	}

	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			flush()
			continue
		}
		if strings.EqualFold(trimmed, "Installed packages") {
			flush()
			sectionInstalled = true
			continue
		}
		if strings.EqualFold(trimmed, "Available packages") {
			flush()
			sectionInstalled = false
			continue
		}
		if strings.HasPrefix(line, " ") && strings.Contains(line, ":") {
			// Continuation lines like "                : text"
			if _, val, ok := strings.Cut(line, ":"); ok && cur != nil && curKey != "" {
				cur.fields[curKey] = append(cur.fields[curKey], strings.TrimSpace(val))
				continue
			}
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "name" && cur != nil && len(cur.fields["name"]) > 0 {
			flush()
		}
		if cur == nil {
			cur = &dnfInfoStanza{
				installed: sectionInstalled,
				fields:    make(map[string][]string),
			}
		}
		curKey = key
		cur.fields[curKey] = []string{strings.TrimSpace(v)}
	}
	flush()

	if len(stanzas) == 0 {
		return pkg
	}

	hostArch := dnfHostArch()
	score := func(st dnfInfoStanza) int {
		s := 0
		if !st.installed {
			s += 4
		}
		arch := st.first("architecture")
		if arch == hostArch {
			s += 2
		} else if arch == "noarch" {
			s += 1
		}
		return s
	}

	best := stanzas[0]
	bestScore := score(best)
	var instStanza *dnfInfoStanza
	for i := range stanzas {
		if stanzas[i].installed && instStanza == nil {
			instStanza = &stanzas[i]
		}
		if sc := score(stanzas[i]); sc > bestScore {
			best = stanzas[i]
			bestScore = sc
		}
	}

	if n := best.first("name"); n != "" {
		pkg.Key.Name = n
	}
	ev := best.first("version")
	rel := best.first("release")
	if ev != "" {
		if rel != "" {
			pkg.Version = ev + "-" + rel
		} else {
			pkg.Version = ev
		}
	}
	if r := best.first("repository", "from repository"); r != "" && !strings.HasPrefix(r, "1") && pkg.Key.Repo == "" {
		pkg.Key.Repo = r
	}
	if a := best.first("architecture"); a != "" {
		pkg.Architecture = a
	}
	if u := best.first("url"); u != "" {
		pkg.URL = u
	}
	if l := best.first("license"); l != "" {
		pkg.Licenses = []string{l}
	}
	if s := best.first("summary", "description"); s != "" {
		pkg.Description = s
	}
	if is := best.first("installed size"); is != "" {
		pkg.InstalledSize = backend.ParseHumanBytes(is)
	}
	if ds := best.first("download size"); ds != "" {
		pkg.DownloadSize = backend.ParseHumanBytes(ds)
	}
	if instStanza != nil {
		pkg.Installed = true
		iev := instStanza.first("version")
		irel := instStanza.first("release")
		if iev != "" {
			if irel != "" {
				pkg.InstalledVersion = iev + "-" + irel
			} else {
				pkg.InstalledVersion = iev
			}
		}
		if pkg.InstalledSize == 0 {
			if is := instStanza.first("installed size"); is != "" {
				pkg.InstalledSize = backend.ParseHumanBytes(is)
			}
		}
	}
	if pkg.Key.Name != "" {
		pkg.DetailLoaded = true
	}
	return pkg
}

type dnfRepoFileEntry struct {
	ID         string
	Name       string
	Path       string
	Enabled    bool
	HasEnabled bool
	Priority   int
	HasPrio    bool
	Detail     string
}

func scanSingleRepoFile(path string) []dnfRepoFileEntry {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []dnfRepoFileEntry
	var cur *dnfRepoFileEntry
	flush := func() {
		if cur != nil && cur.ID != "" {
			out = append(out, *cur)
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") && len(t) > 2 {
			flush()
			cur = &dnfRepoFileEntry{
				ID:       t[1 : len(t)-1],
				Path:     path,
				Enabled:  true,
				Priority: 99,
			}
			continue
		}
		if cur == nil || t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		k, v, ok := strings.Cut(t, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		switch key {
		case "name":
			cur.Name = val
		case "enabled":
			cur.Enabled = val == "1" || strings.EqualFold(val, "true")
			cur.HasEnabled = true
		case "priority":
			if p, err := strconv.Atoi(val); err == nil {
				cur.Priority = p
				cur.HasPrio = true
			}
		case "baseurl", "metalink":
			if cur.Detail == "" {
				cur.Detail = val
			}
		}
	}
	flush()
	return out
}

func scanDnfRepoDirs(dirs []string, overrideDir string) []dnfRepoFileEntry {
	byID := make(map[string]*dnfRepoFileEntry)
	var order []string
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		files, err := filepath.Glob(filepath.Join(dir, "*.repo"))
		if err != nil {
			continue
		}
		sort.Strings(files)
		for _, f := range files {
			for _, entry := range scanSingleRepoFile(f) {
				if _, exists := byID[entry.ID]; exists {
					continue
				}
				cp := entry
				byID[entry.ID] = &cp
				order = append(order, entry.ID)
			}
		}
	}
	if overrideDir != "" {
		if files, err := filepath.Glob(filepath.Join(overrideDir, "*.repo")); err == nil {
			sort.Strings(files)
			for _, f := range files {
				for _, ov := range scanSingleRepoFile(f) {
					cur, ok := byID[ov.ID]
					if !ok {
						continue
					}
					if ov.HasEnabled {
						cur.Enabled = ov.Enabled
					}
					if ov.HasPrio {
						cur.Priority = ov.Priority
					}
					if ov.Name != "" {
						cur.Name = ov.Name
					}
					if ov.Detail != "" {
						cur.Detail = ov.Detail
					}
				}
			}
		}
	}
	out := make([]dnfRepoFileEntry, 0, len(order))
	for _, id := range order {
		out = append(out, *byID[id])
	}
	return out
}

// setRepoPrioritiesInFile updates or inserts `priority=<N>` inside matching `[<repoID>]` sections.
// When createMissingFor is non-empty, sections missing from existing content are appended.
func setRepoPrioritiesInFile(raw string, prioByID map[string]int, createMissingFor ...string) (string, bool) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	if len(lines) == 1 && lines[0] == "" {
		lines = nil
	}
	var out []string
	var curID string
	var sawPrio bool
	seenIDs := make(map[string]bool)
	changed := false

	flushPrio := func() {
		if curID != "" {
			if targetPrio, ok := prioByID[curID]; ok && !sawPrio {
				out = append(out, fmt.Sprintf("priority=%d", targetPrio))
				changed = true
			}
		}
	}

	for _, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") && len(t) > 2 {
			flushPrio()
			curID = t[1 : len(t)-1]
			seenIDs[curID] = true
			sawPrio = false
			out = append(out, line)
			continue
		}
		if curID != "" {
			if targetPrio, ok := prioByID[curID]; ok {
				if k, v, isKV := strings.Cut(t, "="); isKV && strings.EqualFold(strings.TrimSpace(k), "priority") {
					sawPrio = true
					newLine := fmt.Sprintf("priority=%d", targetPrio)
					if strings.TrimSpace(v) != strconv.Itoa(targetPrio) {
						changed = true
					}
					out = append(out, newLine)
					continue
				}
			}
		}
		out = append(out, line)
	}
	flushPrio()

	for _, id := range createMissingFor {
		if seenIDs[id] {
			continue
		}
		targetPrio, ok := prioByID[id]
		if !ok {
			continue
		}
		if len(out) > 0 && strings.TrimSpace(out[len(out)-1]) != "" {
			out = append(out, "")
		}
		out = append(out, fmt.Sprintf("[%s]", id), fmt.Sprintf("priority=%d", targetPrio))
		seenIDs[id] = true
		changed = true
	}

	return strings.Join(out, "\n"), changed
}
