// Package aur implements the Arch User Repository (AUR) PackageProvider
// supporting paru/yay helpers and packages-meta-ext-v1.json.gz metadata.
package aur

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/white-wolf-err/rig/internal/backend"
)

// MetaEntry mirrors one object in AUR's packages-meta-ext-v1.json.gz / RPC v5 info.
type MetaEntry struct {
	ID             int64    `json:"ID"`
	Name           string   `json:"Name"`
	PackageBaseID  int64    `json:"PackageBaseID"`
	PackageBase    string   `json:"PackageBase"`
	Version        string   `json:"Version"`
	Description    string   `json:"Description"`
	URL            string   `json:"URL"`
	NumVotes       int      `json:"NumVotes"`
	Popularity     float64  `json:"Popularity"`
	OutOfDate      *int64   `json:"OutOfDate"`
	Maintainer     string   `json:"Maintainer"`
	FirstSubmitted int64    `json:"FirstSubmitted"`
	LastModified   int64    `json:"LastModified"`
	Depends        []string `json:"Depends"`
	MakeDepends    []string `json:"MakeDepends"`
	OptDepends     []string `json:"OptDepends"`
	CheckDepends   []string `json:"CheckDepends"`
	Conflicts      []string `json:"Conflicts"`
	Provides       []string `json:"Provides"`
	Replaces       []string `json:"Replaces"`
	Groups         []string `json:"Groups"`
	License        []string `json:"License"`
	Keywords       []string `json:"Keywords"`
}

// parseMetaGzip streams and decodes packages-meta-ext-v1.json.gz with low peak memory.
func parseMetaGzip(r io.Reader) ([]MetaEntry, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("open aur gzip stream: %w", err)
	}
	defer gz.Close()

	dec := json.NewDecoder(gz)
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("read aur json array header: %w", err)
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '[' {
		return nil, fmt.Errorf("expected json array in aur metadata, got %v", tok)
	}

	entries := make([]MetaEntry, 0, 16384)
	for dec.More() {
		var e MetaEntry
		if err := dec.Decode(&e); err != nil {
			return nil, fmt.Errorf("decode aur meta entry: %w", err)
		}
		if e.Name != "" {
			entries = append(entries, e)
		}
	}
	tok, err = dec.Token()
	if err != nil {
		return nil, fmt.Errorf("read aur json array end: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != ']' {
		return nil, fmt.Errorf("expected closing ] in aur metadata, got %v", tok)
	}
	// Drain any remaining bytes through gzip.Reader so CRC32/ISIZE trailer errors surface.
	if _, err := io.Copy(io.Discard, gz); err != nil {
		return nil, fmt.Errorf("verify aur gzip stream: %w", err)
	}
	if err := gz.Close(); err != nil {
		return nil, fmt.Errorf("close aur gzip stream: %w", err)
	}
	return entries, nil
}

// parseAURRPCInfo decodes a `/rpc/v5/info` JSON response for a single package.
func parseAURRPCInfo(r io.Reader) (MetaEntry, bool, error) {
	var payload struct {
		Type    string      `json:"type"`
		Error   string      `json:"error"`
		Results []MetaEntry `json:"results"`
	}
	if err := json.NewDecoder(r).Decode(&payload); err != nil {
		return MetaEntry{}, false, err
	}
	if payload.Error != "" {
		return MetaEntry{}, false, fmt.Errorf("aur rpc error: %s", payload.Error)
	}
	if len(payload.Results) == 0 {
		return MetaEntry{}, false, nil
	}
	return payload.Results[0], true, nil
}

func formatAURUnix(ts int64) string {
	if ts <= 0 {
		return ""
	}
	return time.Unix(ts, 0).UTC().Format("2006-01-02 15:04 UTC")
}

func aurPageURL(pkgBase, name string) string {
	target := pkgBase
	if target == "" {
		target = name
	}
	if target == "" {
		return ""
	}
	return "https://aur.archlinux.org/packages/" + target
}

func metaEntryToCatalogPackage(e MetaEntry) backend.Package {
	pkg := backend.Package{
		Key: backend.PkgKey{
			Backend: "aur",
			Repo:    "aur",
			Scope:   "system",
			Name:    e.Name,
		},
		Version:      e.Version,
		Description:  e.Description,
		URL:          e.URL,
		Maintainer:   e.Maintainer,
		PackageBase:  e.PackageBase,
		AURURL:       aurPageURL(e.PackageBase, e.Name),
		Votes:        e.NumVotes,
		Popularity:   e.Popularity,
		RepoPriority: 1000,
	}
	if e.OutOfDate != nil && *e.OutOfDate > 0 {
		pkg.OutOfDate = time.Unix(*e.OutOfDate, 0).UTC().Format("2006-01-02")
	}
	return pkg
}

func metaEntryToFullPackage(e MetaEntry) backend.Package {
	pkg := metaEntryToCatalogPackage(e)
	pkg.Licenses = append([]string(nil), e.License...)
	pkg.Groups = append([]string(nil), e.Groups...)
	pkg.Provides = append([]string(nil), e.Provides...)
	pkg.DependsOn = append([]string(nil), e.Depends...)
	pkg.MakeDepends = append([]string(nil), e.MakeDepends...)
	pkg.CheckDepends = append([]string(nil), e.CheckDepends...)
	pkg.OptionalDeps = append([]string(nil), e.OptDepends...)
	pkg.Conflicts = append([]string(nil), e.Conflicts...)
	pkg.Replaces = append([]string(nil), e.Replaces...)
	pkg.Keywords = append([]string(nil), e.Keywords...)
	pkg.FirstSubmitted = formatAURUnix(e.FirstSubmitted)
	pkg.LastModified = formatAURUnix(e.LastModified)
	pkg.DetailLoaded = true
	return pkg
}

// parseHelperSl parses `<helper> -Sl aur` output (`aur <pkg> unknown-version`).
func parseHelperSl(raw string) []backend.Package {
	lines := strings.Split(raw, "\n")
	pkgs := make([]backend.Package, 0, len(lines))
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "aur" {
			continue
		}
		ver := ""
		if len(fields) >= 3 && fields[2] != "unknown-version" {
			ver = fields[2]
		}
		pkgs = append(pkgs, backend.Package{
			Key: backend.PkgKey{
				Backend: "aur",
				Repo:    "aur",
				Scope:   "system",
				Name:    fields[1],
			},
			Version:      ver,
			AURURL:       aurPageURL("", fields[1]),
			RepoPriority: 1000,
		})
	}
	return pkgs
}

// parseHelperUpdates parses `LC_ALL=C yay -Qua` and `paru -Qua` output:
// `<name> <oldver> -> <newver> [optional [age] or [ignored]]`
func parseHelperUpdates(raw string) []backend.UpdateItem {
	var updates []backend.UpdateItem
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[2] != "->" {
			continue
		}
		ignored := false
		for _, extra := range fields[4:] {
			if strings.Contains(strings.ToLower(extra), "ignored") {
				ignored = true
				break
			}
		}
		updates = append(updates, backend.UpdateItem{
			Key: backend.PkgKey{
				Backend: "aur",
				Repo:    "aur",
				Scope:   "system",
				Name:    fields[0],
			},
			CurrentVersion: fields[1],
			NewVersion:     fields[3],
			Ignored:        ignored,
		})
	}
	return updates
}

// parseHelperInfo parses `LC_ALL=C yay -Si --aur` and `paru -Si --aur` output.
func parseHelperInfo(raw string, base backend.Package) backend.Package {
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
		currentKey = strings.ToLower(strings.TrimSpace(k))
		fields[currentKey] = []string{strings.TrimSpace(v)}
	}

	first := func(keys ...string) string {
		for _, k := range keys {
			if vals := fields[k]; len(vals) > 0 {
				return strings.TrimSpace(strings.Join(vals, " "))
			}
		}
		return ""
	}
	list := func(keys ...string) []string {
		rawVal := first(keys...)
		if rawVal == "" || rawVal == "None" {
			return nil
		}
		return strings.Fields(rawVal)
	}

	if r := first("repository"); r != "" {
		pkg.Key.Repo = r
	}
	if n := first("name"); n != "" {
		pkg.Key.Name = n
	}
	if v := first("version"); v != "" {
		pkg.Version = v
	}
	if d := first("description"); d != "" {
		pkg.Description = d
	}
	if u := first("url"); u != "" && u != "None" {
		pkg.URL = u
	}
	if au := first("aur url"); au != "" && au != "None" {
		pkg.AURURL = au
	}
	if g := list("groups"); len(g) > 0 {
		pkg.Groups = g
	}
	if l := list("licenses"); len(l) > 0 {
		pkg.Licenses = l
	}
	if p := list("provides"); len(p) > 0 {
		pkg.Provides = p
	}
	if d := list("depends on"); len(d) > 0 {
		pkg.DependsOn = d
	}
	if md := list("make deps"); len(md) > 0 {
		pkg.MakeDepends = md
	}
	if cd := list("check deps"); len(cd) > 0 {
		pkg.CheckDepends = cd
	}
	if od := fields["optional deps"]; len(od) > 0 && !(len(od) == 1 && od[0] == "None") {
		pkg.OptionalDeps = od
	}
	if cf := list("conflicts with"); len(cf) > 0 {
		pkg.Conflicts = cf
	}
	if rp := list("replaces"); len(rp) > 0 {
		pkg.Replaces = rp
	}
	if kw := list("keywords"); len(kw) > 0 {
		pkg.Keywords = kw
	}
	if m := first("maintainer"); m != "" && m != "None" {
		pkg.Maintainer = m
	}
	if vs := first("votes"); vs != "" {
		pkg.Votes, _ = strconv.Atoi(strings.TrimSpace(vs))
	}
	if pop := first("popularity"); pop != "" {
		pkg.Popularity, _ = strconv.ParseFloat(strings.TrimSpace(pop), 64)
	}
	if fs := first("first submitted"); fs != "" && fs != "None" {
		pkg.FirstSubmitted = fs
	}
	if lm := first("last modified"); lm != "" && lm != "None" {
		pkg.LastModified = lm
	}
	if ood := first("out-of-date", "out of date"); ood != "" && !strings.EqualFold(ood, "No") && !strings.EqualFold(ood, "None") {
		pkg.OutOfDate = ood
	}
	if pkg.AURURL == "" && pkg.Key.Name != "" {
		pkg.AURURL = aurPageURL(pkg.PackageBase, pkg.Key.Name)
	}
	pkg.DetailLoaded = true
	return pkg
}

func parseForeignQ(raw string) map[string]string {
	out := make(map[string]string)
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			out[fields[0]] = fields[1]
		}
	}
	return out
}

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
