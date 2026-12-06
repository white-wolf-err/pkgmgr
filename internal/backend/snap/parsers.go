// Package snap implements the Ubuntu Snap PackageProvider backend.
package snap

import (
	"encoding/json"
	"io"
	"strconv"
	"strings"

	"github.com/white-wolf-err/rig/internal/backend"
)

type snapStoreResult struct {
	Name string `json:"name"`
	Snap struct {
		Title       string `json:"title"`
		Summary     string `json:"summary"`
		Description string `json:"description"`
		License     string `json:"license"`
		Website     string `json:"website"`
		Publisher   struct {
			DisplayName string `json:"display-name"`
			Username    string `json:"username"`
		} `json:"publisher"`
		Download struct {
			Size int64 `json:"size"`
		} `json:"download"`
		Version     string `json:"version"`
		Confinement string `json:"confinement"`
	} `json:"snap"`
	Revision struct {
		Version     string `json:"version"`
		Confinement string `json:"confinement"`
		Download    struct {
			Size int64 `json:"size"`
		} `json:"download"`
	} `json:"revision"`
}

func parseStoreFind(r io.Reader) ([]backend.Package, error) {
	var payload struct {
		Results []snapStoreResult `json:"results"`
	}
	if err := json.NewDecoder(r).Decode(&payload); err != nil {
		return nil, err
	}
	pkgs := make([]backend.Package, 0, len(payload.Results))
	for _, res := range payload.Results {
		if res.Name == "" {
			continue
		}
		ver := res.Revision.Version
		if ver == "" {
			ver = res.Snap.Version
		}
		dlSize := res.Revision.Download.Size
		if dlSize <= 0 {
			dlSize = res.Snap.Download.Size
		}
		desc := res.Snap.Summary
		if res.Snap.Title != "" && desc != "" && !strings.HasPrefix(strings.ToLower(desc), strings.ToLower(res.Snap.Title)) {
			desc = res.Snap.Title + " — " + desc
		}
		var licenses []string
		if res.Snap.License != "" {
			licenses = []string{res.Snap.License}
		}
		pkgs = append(pkgs, backend.Package{
			Key: backend.PkgKey{
				Backend: "snap",
				Repo:    "snap",
				Scope:   "system",
				Name:    res.Name,
			},
			Version:      ver,
			PackageBase:  res.Snap.Title,
			Description:  desc,
			URL:          res.Snap.Website,
			Maintainer:   res.Snap.Publisher.Username,
			Licenses:     licenses,
			DownloadSize: dlSize,
			ExtendedData: res.Revision.Confinement,
			RepoPriority: 960,
		})
	}
	return pkgs, nil
}

// parseSnapList parses `snap list --unicode=never`.
func parseSnapList(raw string) []backend.Package {
	var pkgs []backend.Package
	for i, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		if i == 0 && strings.EqualFold(fields[0], "Name") {
			continue
		}
		name := fields[0]
		ver := fields[1]
		notes := strings.Join(fields[5:], " ")
		prot := strings.Contains(notes, "base") || strings.Contains(notes, "snapd")
		protReason := ""
		if prot {
			protReason = "Snap base/runtime (" + notes + ")"
		}
		pkgs = append(pkgs, backend.Package{
			Key: backend.PkgKey{
				Backend: "snap",
				Repo:    "snap",
				Scope:   "system",
				Name:    name,
			},
			Version:          ver,
			InstalledVersion: ver,
			Packager:         fields[4],
			ExtendedData:     "tracking=" + fields[3],
			Installed:        true,
			Protected:        prot,
			ProtectReason:    protReason,
			Reason:           backend.ReasonExplicit,
			RepoPriority:     960,
		})
	}
	return pkgs
}

type snapRevision struct {
	Name string
	Rev  string
}

// parseSnapDisabledRevisions extracts disabled old revisions from `snap list --all --unicode=never`.
func parseSnapDisabledRevisions(raw string) []snapRevision {
	var revs []snapRevision
	for i, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		if i == 0 && strings.EqualFold(fields[0], "Name") {
			continue
		}
		for _, tok := range strings.Split(strings.ToLower(strings.Join(fields[5:], ",")), ",") {
			if strings.TrimSpace(tok) == "disabled" {
				revs = append(revs, snapRevision{
					Name: fields[0],
					Rev:  fields[2],
				})
				break
			}
		}
	}
	return revs
}

// parseSnapRefreshList parses `snap refresh --list`.
func parseSnapRefreshList(raw string, curVerByName map[string]string) []backend.UpdateItem {
	var ups []backend.UpdateItem
	for i, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		lo := strings.ToLower(trimmed)
		if strings.HasPrefix(lo, "all snaps") || strings.HasPrefix(lo, "no snaps") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) < 4 {
			continue
		}
		if i == 0 && strings.EqualFold(fields[0], "Name") {
			continue
		}
		// Column 3 (Rev) is always an integer revision in `snap refresh --list`.
		if _, err := strconv.Atoi(fields[2]); err != nil {
			continue
		}
		name := fields[0]
		newVer := fields[1]
		dlSize := backend.ParseHumanBytes(fields[3])
		cur := curVerByName[name]
		if cur == "" {
			cur = "installed"
		}
		ups = append(ups, backend.UpdateItem{
			Key: backend.PkgKey{
				Backend: "snap",
				Repo:    "snap",
				Scope:   "system",
				Name:    name,
			},
			CurrentVersion: cur,
			NewVersion:     newVer,
			DownloadSize:   dlSize,
		})
	}
	return ups
}

// parseSnapInfo parses `snap info <name>` output.
func parseSnapInfo(raw string, base backend.Package) backend.Package {
	pkg := base
	inBlock := ""
	channelVersionSet := false
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		indented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
		trimmed := strings.TrimSpace(line)
		if indented {
			if inBlock == "description" {
				continue
			}
			if inBlock == "channels" {
				chName, chVal, ok := strings.Cut(trimmed, ":")
				if !ok {
					continue
				}
				chFields := strings.Fields(strings.TrimSpace(chVal))
				if len(chFields) == 0 || chFields[0] == "↑" || chFields[0] == "--" || chFields[0] == "–" {
					continue
				}
				isStable := strings.EqualFold(strings.TrimSpace(chName), "latest/stable")
				if !channelVersionSet || isStable {
					if !pkg.Installed || pkg.Version == "" || isStable {
						pkg.Version = chFields[0]
					}
					for _, tok := range chFields[1:] {
						switch strings.ToLower(tok) {
						case "classic":
							pkg.ExtendedData = "classic"
						default:
							if pkg.DownloadSize == 0 && strings.HasSuffix(strings.ToLower(tok), "b") {
								if sz := backend.ParseHumanBytes(tok); sz > 0 {
									pkg.DownloadSize = sz
								}
							}
						}
					}
					channelVersionSet = true
				}
			}
			continue
		}

		inBlock = ""
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.TrimSpace(v)
		switch key {
		case "name":
			if val != "" {
				pkg.Key.Name = val
			}
		case "summary":
			if pkg.Description == "" {
				pkg.Description = val
			}
		case "description":
			inBlock = "description"
		case "channels":
			inBlock = "channels"
		case "publisher":
			pkg.Maintainer = val
		case "store-url":
			pkg.URL = val
		case "license":
			if val != "" && val != "unset" {
				pkg.Licenses = strings.Fields(val)
			}
		case "installed":
			pkg.Installed = true
			fields := strings.Fields(val)
			if len(fields) > 0 {
				pkg.InstalledVersion = fields[0]
				if pkg.Version == "" {
					pkg.Version = fields[0]
				}
			}
			for _, f := range fields {
				if strings.EqualFold(f, "classic") {
					pkg.ExtendedData = "classic"
				}
			}
		case "snap-id":
			pkg.SHA256Sum = val
		}
	}
	if pkg.Key.Name != "" {
		pkg.DetailLoaded = true
	}
	return pkg
}
