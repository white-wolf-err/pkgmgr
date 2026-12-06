// Package apk implements the Alpine Linux apk PackageProvider and RepoManager backends.
package apk

import (
	"fmt"
	"strings"

	"github.com/white-wolf-err/rig/internal/backend"
)

// splitNameVersion splits an Alpine "<pkg>-<pkgver>-r<pkgrel>" token.
// By Alpine APKBUILD policy, pkgver never contains '-' while pkgrel is "-rN".
func splitNameVersion(nv string) (name, ver string) {
	rIdx := strings.LastIndex(nv, "-")
	if rIdx <= 0 {
		return nv, ""
	}
	vIdx := strings.LastIndex(nv[:rIdx], "-")
	if vIdx <= 0 {
		return nv, ""
	}
	return nv[:vIdx], nv[vIdx+1:]
}

// parseApkList parses `apk list --available` or `apk list --installed` lines:
// `<pkg>-<ver>-r<rel> <arch> {<origin>} (<license>) [installed]`
func parseApkList(raw string) []backend.Package {
	var pkgs []backend.Package
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		fields := strings.Fields(trimmed)
		if len(fields) < 2 {
			continue
		}
		name, ver := splitNameVersion(fields[0])
		if name == "" {
			continue
		}
		arch := fields[1]
		var origin, license string
		installed := false
		if fields[len(fields)-1] == "[installed]" {
			installed = true
			trimmed = strings.TrimSpace(strings.TrimSuffix(trimmed, "[installed]"))
		}
		// Extract {...} origin and (...) license preserving multi-word SPDX expressions like (MPL-2.0 AND MIT).
		rest := trimmed
		if idx := strings.Index(rest, fields[1]); idx >= 0 {
			rest = strings.TrimSpace(rest[idx+len(fields[1]):])
		}
		if oStart := strings.IndexByte(rest, '{'); oStart >= 0 {
			if oEnd := strings.IndexByte(rest[oStart:], '}'); oEnd > 0 {
				origin = strings.TrimSpace(rest[oStart+1 : oStart+oEnd])
				rest = strings.TrimSpace(rest[:oStart] + " " + rest[oStart+oEnd+1:])
			}
		}
		if lStart := strings.IndexByte(rest, '('); lStart >= 0 {
			if lEnd := strings.LastIndexByte(rest, ')'); lEnd > lStart {
				license = strings.TrimSpace(rest[lStart+1 : lEnd])
			}
		}
		var licenses []string
		if license != "" {
			licenses = []string{license}
		}
		pk := backend.Package{
			Key: backend.PkgKey{
				Backend: "apk",
				Repo:    "alpine",
				Scope:   "system",
				Name:    name,
			},
			Version:      ver,
			Architecture: arch,
			PackageBase:  origin,
			Licenses:     licenses,
			Installed:    installed,
			RepoPriority: 1,
		}
		if installed {
			pk.InstalledVersion = ver
		}
		pkgs = append(pkgs, pk)
	}
	return pkgs
}

// parseApkVersionUpdates parses `apk version -l '<'` output:
// `<pkg>-<oldver> < <newver>`
func parseApkVersionUpdates(raw string) []backend.UpdateItem {
	var updates []backend.UpdateItem
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[1] != "<" {
			continue
		}
		name, oldVer := splitNameVersion(fields[0])
		newVer := fields[2]
		if name == "" {
			continue
		}
		updates = append(updates, backend.UpdateItem{
			Key: backend.PkgKey{
				Backend: "apk",
				Repo:    "alpine",
				Scope:   "system",
				Name:    name,
			},
			CurrentVersion: oldVer,
			NewVersion:     newVer,
		})
	}
	return updates
}

// parseApkInfo parses `apk info -a <pkg>` multi-section blocks.
func parseApkInfo(raw string, base backend.Package) backend.Package {
	pkg := base
	var section string
	sections := make(map[string][]string)

	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			section = ""
			continue
		}
		if strings.HasSuffix(trimmed, ":") && strings.Contains(trimmed, " ") {
			// Header lines look like "<pkg>-<ver> description:" or "<pkg>-<ver> installed size:"
			prefix, rest, ok := strings.Cut(trimmed, " ")
			if ok {
				if name, ver := splitNameVersion(prefix); name != "" && ver != "" {
					if pkg.Key.Name == "" {
						pkg.Key.Name = name
					}
					if pkg.Version == "" {
						pkg.Version = ver
					}
				}
				section = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(rest), ":"))
				continue
			}
		}
		if section != "" {
			sections[section] = append(sections[section], trimmed)
		}
	}

	if d := sections["description"]; len(d) > 0 {
		pkg.Description = strings.Join(d, " ")
	}
	if w := sections["webpage"]; len(w) > 0 {
		pkg.URL = w[0]
	}
	if l := sections["license"]; len(l) > 0 && len(pkg.Licenses) == 0 {
		pkg.Licenses = []string{strings.Join(l, " ")}
	}
	if sz := sections["installed size"]; len(sz) > 0 {
		pkg.InstalledSize = backend.ParseHumanBytes(sz[0])
	}
	if deps := sections["depends on"]; len(deps) > 0 {
		pkg.DependsOn = deps
	}
	if prov := sections["provides"]; len(prov) > 0 {
		pkg.Provides = prov
	}
	if req := sections["is required by"]; len(req) > 0 {
		pkg.RequiredBy = req
	}
	if files := sections["contains"]; len(files) > 0 {
		pkg.FileCount = len(files)
		var bins []string
		for _, f := range files {
			for _, p := range []string{"usr/bin/", "bin/", "usr/sbin/", "sbin/"} {
				if strings.HasPrefix(f, p) {
					b := strings.TrimPrefix(f, p)
					if b != "" && !strings.Contains(b, "/") {
						bins = append(bins, b)
					}
				}
			}
		}
		pkg.Binaries = bins
	}
	if pkg.Description != "" || pkg.InstalledSize > 0 || len(pkg.DependsOn) > 0 || pkg.FileCount > 0 {
		pkg.DetailLoaded = true
	}
	return pkg
}

// parseApkSimulate parses `apk add --simulate` / `apk del --simulate` / `apk upgrade --simulate` lines:
// `(1/2) Installing jq (1.7.1-r0)` or `(1/1) Purging jq (1.7.1-r0)` or `(1/1) Upgrading busybox (1.38.0-r8 -> 1.38.0-r9)`
func parseApkSimulate(raw string) []backend.DryRunItem {
	var items []backend.DryRunItem
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "(") {
			continue
		}
		_, rest, ok := strings.Cut(trimmed, ") ")
		if !ok {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 3 {
			continue
		}
		verb := strings.ToLower(fields[0])
		name := fields[1]
		ver := strings.Trim(strings.Join(fields[2:], " "), "()")
		var action string
		switch verb {
		case "installing":
			action = "install"
		case "purging", "deleting", "removing":
			action = "remove"
		case "upgrading":
			action = "upgrade"
		default:
			continue
		}
		items = append(items, backend.DryRunItem{
			Key:     backend.PkgKey{Backend: "apk", Repo: "alpine", Scope: "system", Name: name},
			Version: ver,
			Action:  action,
		})
	}
	return items
}

// parseRepositories parses active lines in `/etc/apk/repositories`.
func parseRepositories(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		out = append(out, t)
	}
	return out
}

// reorderRepositories preserves comments/blanks and replaces active URL lines in newOrder.
func reorderRepositories(raw string, newOrder []string) (string, error) {
	existing := parseRepositories(raw)
	if len(existing) != len(newOrder) {
		return "", fmt.Errorf("repo count mismatch: have %d active repos, got %d", len(existing), len(newOrder))
	}
	have := make(map[string]bool, len(existing))
	for _, r := range existing {
		have[r] = true
	}
	seen := make(map[string]bool, len(newOrder))
	for _, r := range newOrder {
		if !have[r] {
			return "", fmt.Errorf("unknown repository %q", r)
		}
		if seen[r] {
			return "", fmt.Errorf("duplicate repository %q", r)
		}
		seen[r] = true
	}

	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	idx := 0
	for _, line := range lines {
		t := strings.TrimSpace(line)
		if t != "" && !strings.HasPrefix(t, "#") {
			out = append(out, newOrder[idx])
			idx++
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n"), nil
}
