// Package zypper implements the openSUSE Zypper PackageProvider and RepoManager backends.
package zypper

import (
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/white-wolf-err/rig/internal/backend"
)

type zypperRepoStream struct {
	Repos []struct {
		Alias    string `xml:"alias,attr"`
		Name     string `xml:"name,attr"`
		Priority int    `xml:"priority,attr"`
		Enabled  int    `xml:"enabled,attr"`
		URL      string `xml:"url"`
	} `xml:"repo-list>repo"`
}

type zypperSearchStream struct {
	Solvables []struct {
		Status     string `xml:"status,attr"`
		Name       string `xml:"name,attr"`
		Kind       string `xml:"kind,attr"`
		Edition    string `xml:"edition,attr"`
		Arch       string `xml:"arch,attr"`
		Repository string `xml:"repository,attr"`
		Summary    string `xml:"summary,attr"`
	} `xml:"search-result>solvable-list>solvable"`
}

type zypperUpdatesStream struct {
	Updates []struct {
		Kind        string `xml:"kind,attr"`
		Name        string `xml:"name,attr"`
		Edition     string `xml:"edition,attr"`
		Arch        string `xml:"arch,attr"`
		EditionOld  string `xml:"edition-old,attr"`
		Summary     string `xml:"summary"`
		Description string `xml:"description"`
		Source      struct {
			Alias string `xml:"alias,attr"`
			URL   string `xml:"url,attr"`
		} `xml:"source"`
	} `xml:"update-status>update-list>update"`
}

func extractXMLStream(raw string) string {
	idx := strings.Index(raw, "<stream")
	if idx < 0 {
		idx = strings.Index(raw, "<?xml")
	}
	if idx < 0 {
		return raw
	}
	return raw[idx:]
}

type zypperXMLMessage struct {
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}

// parseZypperXMLErrors extracts <message type="error"> (or warning) payloads
// from zypper --xmlout stdout so errors are surfaced even when stderr is empty.
func parseZypperXMLErrors(raw string) string {
	dec := xml.NewDecoder(strings.NewReader(extractXMLStream(raw)))
	var errs, warns []string
	for {
		tok, err := dec.Token()
		if err == io.EOF || err != nil {
			break
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "message" {
			continue
		}
		var msg zypperXMLMessage
		if dErr := dec.DecodeElement(&msg, &se); dErr != nil {
			break
		}
		txt := strings.TrimSpace(msg.Text)
		if txt == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(msg.Type)) {
		case "error":
			errs = append(errs, txt)
		case "warning":
			warns = append(warns, txt)
		}
	}
	if len(errs) > 0 {
		return strings.Join(errs, "; ")
	}
	return strings.Join(warns, "; ")
}

func parseZypperRepos(raw string) ([]backend.RepoInfo, error) {
	var doc zypperRepoStream
	if err := xml.Unmarshal([]byte(extractXMLStream(raw)), &doc); err != nil {
		return nil, err
	}
	sort.SliceStable(doc.Repos, func(i, j int) bool {
		if doc.Repos[i].Priority != doc.Repos[j].Priority {
			return doc.Repos[i].Priority < doc.Repos[j].Priority
		}
		return doc.Repos[i].Alias < doc.Repos[j].Alias
	})
	var out []backend.RepoInfo
	for i, r := range doc.Repos {
		if r.Enabled == 0 {
			continue
		}
		out = append(out, backend.RepoInfo{
			ID:       r.Alias,
			Backend:  "zypper",
			Source:   r.URL,
			Detail:   fmt.Sprintf("priority=%d · %s", r.Priority, r.Name),
			Priority: i + 1,
			Enabled:  true,
		})
	}
	return out, nil
}

func parseZypperSearch(raw string, prioMap map[string]int) ([]backend.Package, error) {
	var doc zypperSearchStream
	if err := xml.Unmarshal([]byte(extractXMLStream(raw)), &doc); err != nil {
		return nil, err
	}
	pkgs := make([]backend.Package, 0, len(doc.Solvables))
	for _, s := range doc.Solvables {
		if s.Name == "" || (s.Kind != "" && s.Kind != "package") {
			continue
		}
		repo := s.Repository
		if repo == "(System Packages)" || repo == "@System" || repo == "" {
			repo = "zypper"
		}
		prio := 50
		if p, ok := prioMap[repo]; ok {
			prio = p
		}
		inst := s.Status == "installed"
		pk := backend.Package{
			Key: backend.PkgKey{
				Backend: "zypper",
				Repo:    repo,
				Scope:   "system",
				Name:    s.Name,
			},
			Version:      s.Edition,
			Description:  s.Summary,
			Architecture: s.Arch,
			Installed:    inst,
			RepoPriority: prio,
		}
		if inst {
			pk.InstalledVersion = s.Edition
		}
		pkgs = append(pkgs, pk)
	}
	return pkgs, nil
}

func parseZypperUpdates(raw string) ([]backend.UpdateItem, error) {
	var doc zypperUpdatesStream
	if err := xml.Unmarshal([]byte(extractXMLStream(raw)), &doc); err != nil {
		return nil, err
	}
	out := make([]backend.UpdateItem, 0, len(doc.Updates))
	for _, u := range doc.Updates {
		if u.Name == "" {
			continue
		}
		repo := u.Source.Alias
		if repo == "" {
			repo = "zypper"
		}
		out = append(out, backend.UpdateItem{
			Key: backend.PkgKey{
				Backend: "zypper",
				Repo:    repo,
				Scope:   "system",
				Name:    u.Name,
			},
			CurrentVersion: u.EditionOld,
			NewVersion:     u.Edition,
			Description:    strings.TrimSpace(u.Summary),
		})
	}
	return out, nil
}

func parseZypperInfo(raw string, base backend.Package) backend.Package {
	pkg := base
	var curKey string
	fields := make(map[string][]string)
	for _, line := range strings.Split(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.HasPrefix(line, "    ") && curKey != "" {
			fields[curKey] = append(fields[curKey], strings.TrimSpace(line))
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		curKey = strings.ToLower(strings.TrimSpace(k))
		fields[curKey] = []string{strings.TrimSpace(v)}
	}
	first := func(key string) string {
		if vals := fields[key]; len(vals) > 0 {
			return strings.TrimSpace(strings.Join(vals, " "))
		}
		return ""
	}
	if n := first("name"); n != "" {
		pkg.Key.Name = n
	}
	if r := first("repository"); r != "" && r != "@System" && pkg.Key.Repo == "" {
		pkg.Key.Repo = r
	}
	if v := first("version"); v != "" {
		pkg.Version = v
	}
	if a := first("arch"); a != "" {
		pkg.Architecture = a
	}
	if u := first("upstream url"); u != "" {
		pkg.URL = u
	}
	if is := first("installed size"); is != "" {
		pkg.InstalledSize = backend.ParseHumanBytes(is)
	}
	if sum := first("summary"); sum != "" {
		pkg.Description = sum
	} else if d := first("description"); d != "" {
		pkg.Description = d
	}
	if inst := first("installed"); strings.EqualFold(inst, "yes") {
		pkg.Installed = true
	}
	if pkg.Key.Name != "" {
		pkg.DetailLoaded = true
	}
	return pkg
}
