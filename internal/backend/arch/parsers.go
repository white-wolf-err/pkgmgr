// Package arch implements the Arch Linux / pacman PackageProvider and
// RepoManager backends, supporting Omarchy, CachyOS, EndeavourOS, Manjaro,
// and stock Arch systems without installing any external helper tools.
package arch

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

// parsePacmanSl parses `pacman -Sl` output without trusting `[installed: ...]`
// annotations across overlapping repositories.
func parsePacmanSl(raw string, repoPriority map[string]int) []backend.Package {
	lines := strings.Split(raw, "\n")
	pkgs := make([]backend.Package, 0, len(lines))
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		repo, name, ver := fields[0], fields[1], fields[2]
		prio, ok := repoPriority[repo]
		if !ok {
			prio = len(repoPriority) + 100
		}
		pkgs = append(pkgs, backend.Package{
			Key: backend.PkgKey{
				Backend: "pacman",
				Repo:    repo,
				Scope:   "system",
				Name:    name,
			},
			Version:      ver,
			RepoPriority: prio,
		})
	}
	return pkgs
}

// parseExpacS parses `expac -S '%r\t%n\t%v\t%d'` output.
func parseExpacS(raw string, repoPriority map[string]int) []backend.Package {
	lines := strings.Split(raw, "\n")
	pkgs := make([]backend.Package, 0, len(lines))
	for _, line := range lines {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 4)
		if len(parts) < 3 {
			continue
		}
		repo, name, ver := parts[0], parts[1], parts[2]
		var desc string
		if len(parts) == 4 {
			desc = parts[3]
		}
		prio, ok := repoPriority[repo]
		if !ok {
			prio = len(repoPriority) + 100
		}
		pkgs = append(pkgs, backend.Package{
			Key: backend.PkgKey{
				Backend: "pacman",
				Repo:    repo,
				Scope:   "system",
				Name:    name,
			},
			Version:      ver,
			Description:  desc,
			RepoPriority: prio,
		})
	}
	return pkgs
}

// parsePacmanQ parses `pacman -Q` (`<name> <version>`) output.
func parsePacmanQ(raw string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			out[fields[0]] = fields[1]
		}
	}
	return out
}

// parseNameSet parses `pacman -Qeq` / `-Qdq` / `-Qmq` / `-Qdtq` name lists.
func parseNameSet(raw string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 {
			out[fields[0]] = struct{}{}
		}
	}
	return out
}

// parseUpdatesOutput parses `checkupdates --nocolor` or `pacman -Qu` output:
// `<name> <oldver> -> <newver> [ignored]`
func parseUpdatesOutput(raw string, repoByPkg map[string]string) []backend.UpdateItem {
	var updates []backend.UpdateItem
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[2] != "->" {
			continue
		}
		name, curVer, newVer := fields[0], fields[1], fields[3]
		ignored := len(fields) > 4 && strings.Contains(fields[4], "ignored")
		repo := repoByPkg[name]
		updates = append(updates, backend.UpdateItem{
			Key: backend.PkgKey{
				Backend: "pacman",
				Repo:    repo,
				Scope:   "system",
				Name:    name,
			},
			CurrentVersion: curVer,
			NewVersion:     newVer,
			Ignored:        ignored,
		})
	}
	return updates
}

// parsePacmanInfo parses `LC_ALL=C pacman -Si` or `pacman -Qi` key-value blocks,
// including indented multi-line continuation lines (e.g., Optional Deps).
func parsePacmanInfo(raw string, base backend.Package) backend.Package {
	pkg := base
	var currentKey string
	fields := make(map[string][]string)

	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, " ") && currentKey != "" {
			fields[currentKey] = append(fields[currentKey], strings.TrimSpace(line))
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		currentKey = strings.TrimSpace(k)
		fields[currentKey] = []string{strings.TrimSpace(v)}
	}

	first := func(key string) string {
		if vals := fields[key]; len(vals) > 0 {
			return strings.TrimSpace(strings.Join(vals, " "))
		}
		return ""
	}
	list := func(key string) []string {
		rawVal := first(key)
		if rawVal == "" || rawVal == "None" {
			return nil
		}
		return strings.Fields(rawVal)
	}

	if r := first("Repository"); r != "" {
		pkg.Key.Repo = r
	}
	if n := first("Name"); n != "" {
		pkg.Key.Name = n
	}
	if v := first("Version"); v != "" && !pkg.Installed {
		pkg.Version = v
	} else if v != "" && pkg.Version == "" {
		pkg.Version = v
	}
	if d := first("Description"); d != "" {
		pkg.Description = d
	}
	if u := first("URL"); u != "" && u != "None" {
		pkg.URL = u
	}
	if g := list("Groups"); len(g) > 0 {
		pkg.Groups = g
	}
	if l := list("Licenses"); len(l) > 0 {
		pkg.Licenses = l
	}
	if deps := list("Depends On"); len(deps) > 0 {
		pkg.DependsOn = deps
	}
	if opt := fields["Optional Deps"]; len(opt) > 0 && !(len(opt) == 1 && opt[0] == "None") {
		pkg.OptionalDeps = opt
	}
	if conf := list("Conflicts With"); len(conf) > 0 {
		pkg.Conflicts = conf
	}
	if prov := list("Provides"); len(prov) > 0 {
		pkg.Provides = prov
	}
	if ds := first("Download Size"); ds != "" {
		pkg.DownloadSize = parseHumanBytes(ds)
	}
	if is := first("Installed Size"); is != "" {
		pkg.InstalledSize = parseHumanBytes(is)
	}
	if reason := first("Install Reason"); reason != "" {
		if strings.Contains(strings.ToLower(reason), "explicitly") {
			pkg.Reason = backend.ReasonExplicit
		} else if strings.Contains(strings.ToLower(reason), "dependency") {
			pkg.Reason = backend.ReasonDependency
		}
	}
	pkg.DetailLoaded = true
	return pkg
}

// parsePrintFormat parses `pacman -S --print-format '%r\t%n\t%v\t%s'` or
// `pacman -Rs --print-format '%n\t%v\t%s'` lines.
func parsePrintFormat(raw string, action string, withRepo bool) []backend.DryRunItem {
	var out []backend.DryRunItem
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if withRepo && len(parts) >= 4 {
			sz, _ := strconv.ParseInt(strings.TrimSpace(parts[3]), 10, 64)
			out = append(out, backend.DryRunItem{
				Key: backend.PkgKey{
					Backend: "pacman",
					Repo:    parts[0],
					Scope:   "system",
					Name:    parts[1],
				},
				Version:   parts[2],
				SizeBytes: sz,
				Action:    action,
			})
		} else if !withRepo && len(parts) >= 3 {
			sz, _ := strconv.ParseInt(strings.TrimSpace(parts[2]), 10, 64)
			out = append(out, backend.DryRunItem{
				Key: backend.PkgKey{
					Backend: "pacman",
					Scope:   "system",
					Name:    parts[0],
				},
				Version:   parts[1],
				SizeBytes: sz,
				Action:    action,
			})
		}
	}
	return out
}

// parseHumanBytes converts strings like "86.17 MiB" or "512.00 KiB" into bytes.
func parseHumanBytes(s string) int64 {
	fields := strings.Fields(s)
	if len(fields) < 2 {
		return 0
	}
	val, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	unit := strings.ToLower(fields[1])
	mult := 1.0
	switch unit {
	case "b":
		mult = 1
	case "kib", "kb", "k":
		mult = 1024
	case "mib", "mb", "m":
		mult = 1024 * 1024
	case "gib", "gb", "g":
		mult = 1024 * 1024 * 1024
	}
	return int64(val * mult)
}

// FormatBytes renders byte counts in compact human-readable form.
func FormatBytes(b int64) string {
	neg := b < 0
	if neg {
		b = -b
	}
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
	)
	var formatted string
	switch {
	case b >= gib:
		formatted = fmt.Sprintf("%.2f GiB", float64(b)/float64(gib))
	case b >= mib:
		formatted = fmt.Sprintf("%.2f MiB", float64(b)/float64(mib))
	case b >= kib:
		formatted = fmt.Sprintf("%.1f KiB", float64(b)/float64(kib))
	default:
		formatted = fmt.Sprintf("%d B", b)
	}
	if neg {
		return "-" + formatted
	}
	return formatted
}
