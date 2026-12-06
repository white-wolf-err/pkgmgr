// Package flatpak implements the Flatpak PackageProvider and RepoManager
// backends supporting both user and system installations and remote priorities.
package flatpak

import (
	"strconv"
	"strings"

	"github.com/white-wolf-err/rig/internal/backend"
)

// parseRemoteLs parses tab-delimited `flatpak remote-ls --app --columns=origin:full,application:full,name:full,version:full,branch:full,description:full,download-size:full,installed-size:full`.
func parseRemoteLs(raw string, scope string, prioMap map[string]int) []backend.Package {
	var pkgs []backend.Package
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		origin := strings.TrimSpace(parts[0])
		appID := strings.TrimSpace(parts[1])
		if appID == "" {
			continue
		}
		dispName := ""
		if len(parts) > 2 {
			dispName = strings.TrimSpace(parts[2])
		}
		ver := ""
		if len(parts) > 3 {
			ver = strings.TrimSpace(parts[3])
		}
		branch := ""
		if len(parts) > 4 {
			branch = strings.TrimSpace(parts[4])
		}
		desc := ""
		if len(parts) > 5 {
			desc = strings.TrimSpace(parts[5])
		}
		var dlSize, instSize int64
		if len(parts) > 6 {
			dlSize = backend.ParseHumanBytes(parts[6])
		}
		if len(parts) > 7 {
			instSize = backend.ParseHumanBytes(parts[7])
		}

		if dispName != "" && desc != "" && !strings.HasPrefix(strings.ToLower(desc), strings.ToLower(dispName)) {
			desc = dispName + " — " + desc
		} else if desc == "" && dispName != "" {
			desc = dispName
		}
		if ver == "" && branch != "" {
			ver = branch
		}

		prio := 950
		if p, ok := prioMap[origin+":"+scope]; ok {
			prio = 900 + p
		} else if p, ok := prioMap[origin]; ok {
			prio = 900 + p
		}

		pkgs = append(pkgs, backend.Package{
			Key: backend.PkgKey{
				Backend: "flatpak",
				Repo:    origin,
				Scope:   scope,
				Name:    appID,
			},
			PackageBase:   dispName,
			Version:       ver,
			Description:   desc,
			DownloadSize:  dlSize,
			InstalledSize: instSize,
			RepoPriority:  prio,
		})
	}
	return pkgs
}

// parseInstalledList parses `flatpak list --app --columns=origin:full,application:full,name:full,version:full,branch:full,installation:full,size:full,description:full`.
func parseInstalledList(raw string) []backend.Package {
	var pkgs []backend.Package
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		origin := strings.TrimSpace(parts[0])
		appID := strings.TrimSpace(parts[1])
		if appID == "" {
			continue
		}
		dispName := ""
		if len(parts) > 2 {
			dispName = strings.TrimSpace(parts[2])
		}
		ver := ""
		if len(parts) > 3 {
			ver = strings.TrimSpace(parts[3])
		}
		branch := ""
		if len(parts) > 4 {
			branch = strings.TrimSpace(parts[4])
		}
		scope := "user"
		if len(parts) > 5 && strings.TrimSpace(parts[5]) != "" {
			scope = strings.TrimSpace(parts[5])
		}
		var instSize int64
		if len(parts) > 6 {
			instSize = backend.ParseHumanBytes(parts[6])
		}
		desc := ""
		if len(parts) > 7 {
			desc = strings.TrimSpace(parts[7])
		}
		if dispName != "" && desc != "" && !strings.HasPrefix(strings.ToLower(desc), strings.ToLower(dispName)) {
			desc = dispName + " — " + desc
		} else if desc == "" && dispName != "" {
			desc = dispName
		}
		if ver == "" && branch != "" {
			ver = branch
		}

		pkgs = append(pkgs, backend.Package{
			Key: backend.PkgKey{
				Backend: "flatpak",
				Repo:    origin,
				Scope:   scope,
				Name:    appID,
			},
			PackageBase:      dispName,
			Version:          ver,
			InstalledVersion: ver,
			Description:      desc,
			InstalledSize:    instSize,
			Installed:        true,
			Reason:           backend.ReasonExplicit,
			RepoPriority:     950,
		})
	}
	return pkgs
}

// parseUpdateList parses `flatpak remote-ls --updates --app --columns=origin:full,application:full,name:full,version:full,branch:full`.
func parseUpdateList(raw string, scope string, instVerByKey map[string]string) []backend.UpdateItem {
	var updates []backend.UpdateItem
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		origin := strings.TrimSpace(parts[0])
		appID := strings.TrimSpace(parts[1])
		if appID == "" {
			continue
		}
		dispName := ""
		if len(parts) > 2 {
			dispName = strings.TrimSpace(parts[2])
		}
		newVer := ""
		if len(parts) > 3 {
			newVer = strings.TrimSpace(parts[3])
		}
		branch := ""
		if len(parts) > 4 {
			branch = strings.TrimSpace(parts[4])
		}
		if newVer == "" {
			if branch != "" {
				newVer = "latest (" + branch + ")"
			} else {
				newVer = "latest"
			}
		}
		key := backend.PkgKey{
			Backend: "flatpak",
			Repo:    origin,
			Scope:   scope,
			Name:    appID,
		}
		curVer := instVerByKey[key.String()]
		if curVer == "" {
			curVer = instVerByKey[scope+":"+appID]
		}
		if curVer == "" {
			curVer = instVerByKey[appID]
		}
		if curVer == "" {
			curVer = "installed"
		}
		updates = append(updates, backend.UpdateItem{
			Key:            key,
			CurrentVersion: curVer,
			NewVersion:     newVer,
			Description:    dispName,
		})
	}
	return updates
}

// parseInfo parses `flatpak info` and `flatpak remote-info` key-value blocks.
func parseInfo(raw string, base backend.Package) backend.Package {
	pkg := base
	var titleLine string
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok {
			if titleLine == "" && !strings.HasPrefix(trimmed, "Commit:") {
				titleLine = trimmed
			}
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		switch key {
		case "id":
			if val != "" {
				pkg.Key.Name = val
			}
		case "origin":
			if val != "" {
				pkg.Key.Repo = val
			}
		case "installation":
			if val != "" {
				pkg.Key.Scope = val
			}
		case "arch":
			pkg.Architecture = val
		case "version":
			if val != "" {
				if pkg.Installed {
					pkg.InstalledVersion = val
					if pkg.Version == "" {
						pkg.Version = val
					}
				} else {
					pkg.Version = val
				}
			}
		case "branch":
			if pkg.Version == "" && val != "" {
				pkg.Version = val
			}
		case "license":
			if val != "" {
				pkg.Licenses = strings.Fields(val)
			}
		case "download size":
			pkg.DownloadSize = backend.ParseHumanBytes(val)
		case "installed size":
			pkg.InstalledSize = backend.ParseHumanBytes(val)
		case "runtime":
			if val != "" {
				pkg.DependsOn = appendUnique(pkg.DependsOn, val)
			}
		case "sdk":
			if val != "" {
				pkg.MakeDepends = appendUnique(pkg.MakeDepends, val)
			}
		case "subject":
			if pkg.ExtendedData == "" {
				pkg.ExtendedData = val
			}
		case "date":
			pkg.LastModified = val
		case "commit":
			if len(val) > 16 {
				pkg.SHA256Sum = val[:16] + "…"
			} else if val != "" {
				pkg.SHA256Sum = val
			}
		}
	}
	if pkg.Description == "" && titleLine != "" {
		pkg.Description = titleLine
	}
	if pkg.Key.Name != "" {
		pkg.DetailLoaded = true
	}
	return pkg
}

func appendUnique(items []string, val string) []string {
	for _, existing := range items {
		if existing == val {
			return items
		}
	}
	return append(items, val)
}

type remoteEntry struct {
	Name     string
	Title    string
	URL      string
	Scope    string
	Disabled bool
	Priority int
}

// parseRemotes parses `flatpak remotes --show-disabled --columns=name:full,title:full,url:full,options:full,priority:full`.
func parseRemotes(raw string) []remoteEntry {
	var out []remoteEntry
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 1 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		if name == "" {
			continue
		}
		title := ""
		if len(parts) > 1 {
			title = strings.TrimSpace(parts[1])
		}
		url := ""
		if len(parts) > 2 {
			url = strings.TrimSpace(parts[2])
		}
		opts := ""
		if len(parts) > 3 {
			opts = strings.TrimSpace(parts[3])
		}
		prio := 1
		if len(parts) > 4 {
			if n, err := strconv.Atoi(strings.TrimSpace(parts[4])); err == nil {
				prio = n
			}
		}
		scope := "system"
		disabled := false
		for _, tok := range strings.Split(opts, ",") {
			switch strings.ToLower(strings.TrimSpace(tok)) {
			case "user":
				scope = "user"
			case "disabled":
				disabled = true
			}
		}
		out = append(out, remoteEntry{
			Name:     name,
			Title:    title,
			URL:      url,
			Scope:    scope,
			Disabled: disabled,
			Priority: prio,
		})
	}
	return out
}
