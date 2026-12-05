// Package runner executes package transactions either non-interactively with
// live unbuffered PTY stdout streaming or interactively via Bubble Tea PTY handoff.
package runner

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// EventKind identifies structured updates parsed from package manager output.
type EventKind uint8

const (
	EventLog EventKind = iota
	EventPhase
	EventStepStart
	EventPackageTotal
	EventDownload
	EventPkgProgress
	EventHookProgress
	EventWarning
	EventError
)

// ProgressEvent represents a normalized UI update emitted during non-interactive runs.
type ProgressEvent struct {
	Kind      EventKind
	Phase     string
	PkgAction string
	PkgName   string
	Current   int
	Total     int
	Line      string
}

var (
	rePkgTotal       = regexp.MustCompile(`^Packages?\s*\((\d+)\)`)
	rePkgStepCounted = regexp.MustCompile(`(?i)^\((\d+)/(\d+)\)\s+(installing|upgrading|reinstalling|removing|purging|deleting|downgrading)\s+([^\s.(]+)\.{0,3}`)
	rePkgStepPlain   = regexp.MustCompile(`(?i)^(installing|upgrading|reinstalling|removing|purging|setting up|unpacking|erasing)\s*:?\s+([^\s.(]+)\.{0,3}`)
	reHookStep       = regexp.MustCompile(`^\((\d+)/(\d+)\)\s+(.+)$`)
	reDownloading    = regexp.MustCompile(`^([^\s]+)\s+downloading\.\.\.$`)
)

// ParsePacmanLine strips ANSI escapes and extracts real milestones, package counts,
// downloads, and phases from LC_ALL=C pacman stdout/stderr lines.
func ParsePacmanLine(line string) ProgressEvent {
	clean := strings.TrimSpace(ansi.Strip(line))
	if clean == "" {
		return ProgressEvent{}
	}

	if m := rePkgTotal.FindStringSubmatch(clean); len(m) == 2 {
		tot, _ := strconv.Atoi(m[1])
		return ProgressEvent{
			Kind:  EventPackageTotal,
			Total: tot,
			Line:  clean,
		}
	}

	if m := reDownloading.FindStringSubmatch(clean); len(m) == 2 {
		return ProgressEvent{
			Kind:    EventDownload,
			PkgName: m[1],
			Line:    clean,
		}
	}

	if m := rePkgStepCounted.FindStringSubmatch(clean); len(m) == 5 {
		cur, _ := strconv.Atoi(m[1])
		tot, _ := strconv.Atoi(m[2])
		return ProgressEvent{
			Kind:      EventPkgProgress,
			PkgAction: strings.ToLower(m[3]),
			PkgName:   m[4],
			Current:   cur,
			Total:     tot,
			Line:      clean,
		}
	}

	if m := rePkgStepPlain.FindStringSubmatch(clean); len(m) == 3 {
		act := strings.ToLower(m[1])
		switch act {
		case "setting up", "unpacking":
			act = "installing"
		case "purging", "erasing":
			act = "removing"
		}
		return ProgressEvent{
			Kind:      EventPkgProgress,
			PkgAction: act,
			PkgName:   m[2],
			Line:      clean,
		}
	}

	if m := reHookStep.FindStringSubmatch(clean); len(m) == 4 {
		cur, _ := strconv.Atoi(m[1])
		tot, _ := strconv.Atoi(m[2])
		return ProgressEvent{
			Kind:    EventHookProgress,
			Phase:   strings.TrimSuffix(m[3], "..."),
			Current: cur,
			Total:   tot,
			Line:    clean,
		}
	}

	lower := strings.ToLower(clean)
	switch {
	case strings.HasPrefix(lower, "error:"):
		return ProgressEvent{Kind: EventError, Line: clean}
	case strings.HasPrefix(lower, "warning:"):
		return ProgressEvent{Kind: EventWarning, Line: clean}
	case strings.HasPrefix(clean, ":: "):
		phase := strings.TrimPrefix(clean, ":: ")
		phase = strings.TrimSuffix(phase, "...")
		return ProgressEvent{Kind: EventPhase, Phase: phase, Line: clean}
	case strings.HasPrefix(lower, "resolving dependencies"),
		strings.HasPrefix(lower, "looking for conflicting packages"),
		strings.HasPrefix(lower, "checking keyring"),
		strings.HasPrefix(lower, "checking package integrity"),
		strings.HasPrefix(lower, "loading package files"),
		strings.HasPrefix(lower, "checking for file conflicts"):
		return ProgressEvent{Kind: EventPhase, Phase: strings.TrimSuffix(clean, "..."), Line: clean}
	default:
		return ProgressEvent{Kind: EventLog, Line: clean}
	}
}

// SuggestInteractiveRetry reports whether an error log indicates a conflict or
// manual choice that can be resolved cleanly by retrying in Interactive PTY mode.
func SuggestInteractiveRetry(lines []string) bool {
	joined := strings.ToLower(strings.Join(lines, "\n"))
	patterns := []string{
		"are in conflict",
		"unresolvable package conflicts",
		"failed to prepare transaction",
		"replace ",
		"exists in filesystem",
	}
	for _, p := range patterns {
		if strings.Contains(joined, p) {
			return true
		}
	}
	return false
}

// SummarizeOutcome returns a concise one-line status summary after execution.
func SummarizeOutcome(succeeded int, failed bool, elapsedSec float64) string {
	if failed {
		return fmt.Sprintf("Transaction stopped after %.1fs", elapsedSec)
	}
	if succeeded == 0 {
		return fmt.Sprintf("Completed in %.1fs", elapsedSec)
	}
	return fmt.Sprintf("Processed %d step(s) in %.1fs", succeeded, elapsedSec)
}
