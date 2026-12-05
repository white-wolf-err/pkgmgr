package arch

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aymanbagabas/go-udiff"
)

type confSection struct {
	name  string
	lines []string
}

type parsedPacmanConf struct {
	preamble []string
	sections []confSection
	footer   []string
	repoIdx  map[string]int
}

// parsePacmanConf splits a pacman.conf file into preamble lines, [section]
// blocks, and trailing EOF comment/footer blocks while keeping every comment,
// directive, and blank line intact.
func parsePacmanConf(raw string) parsedPacmanConf {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")

	parsed := parsedPacmanConf{
		repoIdx: make(map[string]int),
	}

	var cur *confSection
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") && len(trimmed) > 2 {
			name := trimmed[1 : len(trimmed)-1]
			if cur != nil {
				parsed.sections = append(parsed.sections, *cur)
			}
			cur = &confSection{
				name:  name,
				lines: []string{line},
			}
			continue
		}
		if cur == nil {
			parsed.preamble = append(parsed.preamble, line)
		} else {
			cur.lines = append(cur.lines, line)
		}
	}
	if cur != nil {
		// Split trailing comment-only / blank footer lines (e.g. commented-out
		// #[testing] or custom repo examples at EOF) out of the last active section
		// so reordering the last repo does not drag the EOF footer upward.
		if cur.name != "options" {
			lastActive := 0
			for i := 1; i < len(cur.lines); i++ {
				t := strings.TrimSpace(cur.lines[i])
				if t != "" && !strings.HasPrefix(t, "#") {
					lastActive = i
				}
			}
			if lastActive+1 < len(cur.lines) {
				// Look for a blank line separating active directives from trailing EOF comments.
				splitAt := -1
				for i := lastActive + 1; i < len(cur.lines); i++ {
					if strings.TrimSpace(cur.lines[i]) == "" {
						// Check if remaining lines are all blanks or comments.
						onlyCommentsOrBlank := true
						for j := i; j < len(cur.lines); j++ {
							jt := strings.TrimSpace(cur.lines[j])
							if jt != "" && !strings.HasPrefix(jt, "#") {
								onlyCommentsOrBlank = false
								break
							}
						}
						if onlyCommentsOrBlank {
							splitAt = i
							break
						}
					}
				}
				if splitAt >= 0 {
					parsed.footer = append(parsed.footer, cur.lines[splitAt+1:]...)
					cur.lines = cur.lines[:splitAt+1]
				}
			}
		}
		parsed.sections = append(parsed.sections, *cur)
	}

	for i, sec := range parsed.sections {
		if sec.name != "options" {
			parsed.repoIdx[sec.name] = i
		}
	}
	return parsed
}

// RepoSections returns repository names and summaries in file order (excluding [options]).
func RepoSections(raw string) ([]string, map[string]string) {
	parsed := parsePacmanConf(raw)
	order := make([]string, 0, len(parsed.sections))
	details := make(map[string]string, len(parsed.sections))

	for _, sec := range parsed.sections {
		if sec.name == "options" {
			continue
		}
		order = append(order, sec.name)
		var detailParts []string
		for _, line := range sec.lines[1:] {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			detailParts = append(detailParts, trimmed)
		}
		details[sec.name] = strings.Join(detailParts, " · ")
	}
	return order, details
}

// ReorderPacmanConf reorders only repository sections in raw according to newOrder,
// preserving [options], non-repo sections, comments, and directives verbatim.
func ReorderPacmanConf(raw string, newOrder []string) (string, error) {
	parsed := parsePacmanConf(raw)

	existingRepos := make([]string, 0, len(parsed.sections))
	sectionByName := make(map[string]confSection)
	for _, sec := range parsed.sections {
		if sec.name == "options" {
			continue
		}
		existingRepos = append(existingRepos, sec.name)
		sectionByName[sec.name] = sec
	}

	if len(existingRepos) != len(newOrder) {
		return "", fmt.Errorf("repo count mismatch: have %d configured repos, got %d", len(existingRepos), len(newOrder))
	}

	seen := make(map[string]bool, len(newOrder))
	for _, id := range newOrder {
		if _, ok := sectionByName[id]; !ok {
			return "", fmt.Errorf("unknown repository %q in reorder request", id)
		}
		if seen[id] {
			return "", fmt.Errorf("duplicate repository %q in reorder request", id)
		}
		seen[id] = true
	}

	// Preserve leading/trailing blank separator normalization on each reordered block
	// while keeping internal directives and comments untouched.
	var rebuilt []string
	rebuilt = append(rebuilt, parsed.preamble...)

	nextRepoIdx := 0
	for _, sec := range parsed.sections {
		if sec.name == "options" {
			rebuilt = append(rebuilt, sec.lines...)
			continue
		}
		reordered := sectionByName[newOrder[nextRepoIdx]]
		nextRepoIdx++
		rebuilt = append(rebuilt, normalizeSectionSpacing(reordered.lines)...)
	}
	rebuilt = append(rebuilt, parsed.footer...)

	result := strings.Join(rebuilt, "\n")
	// Ensure clean single trailing newline if original had one.
	if strings.HasSuffix(raw, "\n") {
		result = strings.TrimRight(result, "\n") + "\n"
	}
	return result, nil
}

func normalizeSectionSpacing(lines []string) []string {
	end := len(lines)
	for end > 1 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	out := make([]string, 0, end+1)
	out = append(out, lines[:end]...)
	out = append(out, "")
	return out
}

// BuildUnifiedDiff produces a unified diff for previewing pacman.conf changes.
func BuildUnifiedDiff(path, before, after string) string {
	return udiff.Unified(path+" (current)", path+" (proposed)", before, after)
}

// WriteTempConfig writes content to a secure temporary file for validation/install.
func WriteTempConfig(content []byte) (string, error) {
	tmp, err := os.CreateTemp("", "pacman-conf-*.tmp")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(name)
		return "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

// atomicWriteLocal writes content to targetPath directly when the process already
// has write permissions (e.g. root in Podman containers or unit tests).
func atomicWriteLocal(targetPath string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(targetPath)
	tmp, err := os.CreateTemp(dir, ".pacman.conf-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, targetPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}
