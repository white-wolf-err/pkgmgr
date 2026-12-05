// Package runner executes package transactions either non-interactively with
// clean structured progress streaming or interactively via Bubble Tea PTY handoff.
package runner

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// EventKind identifies structured updates parsed from package manager output.
type EventKind uint8

const (
	EventLog EventKind = iota
	EventPhase
	EventStepStart
	EventPkgProgress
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

var rePkgStep = regexp.MustCompile(`^\((\d+)/(\d+)\)\s+(installing|upgrading|reinstalling|removing|downgrading)\s+([^\s.]+)\.{0,3}$`)
var reHookStep = regexp.MustCompile(`^\((\d+)/(\d+)\)\s+(.+)$`)

// ParsePacmanLine extracts structured progress phases and per-package milestones
// from LC_ALL=C pacman stdout/stderr lines.
func ParsePacmanLine(line string) ProgressEvent {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return ProgressEvent{}
	}

	if m := rePkgStep.FindStringSubmatch(trimmed); len(m) == 5 {
		cur, _ := strconv.Atoi(m[1])
		tot, _ := strconv.Atoi(m[2])
		return ProgressEvent{
			Kind:      EventPkgProgress,
			PkgAction: m[3],
			PkgName:   m[4],
			Current:   cur,
			Total:     tot,
			Line:      trimmed,
		}
	}

	if m := reHookStep.FindStringSubmatch(trimmed); len(m) == 4 {
		cur, _ := strconv.Atoi(m[1])
		tot, _ := strconv.Atoi(m[2])
		return ProgressEvent{
			Kind:    EventPkgProgress,
			Phase:   strings.TrimSuffix(m[3], "..."),
			Current: cur,
			Total:   tot,
			Line:    trimmed,
		}
	}

	lower := strings.ToLower(trimmed)
	switch {
	case strings.HasPrefix(lower, "error:"):
		return ProgressEvent{Kind: EventError, Line: trimmed}
	case strings.HasPrefix(lower, "warning:"):
		return ProgressEvent{Kind: EventWarning, Line: trimmed}
	case strings.HasPrefix(trimmed, ":: "):
		phase := strings.TrimPrefix(trimmed, ":: ")
		phase = strings.TrimSuffix(phase, "...")
		return ProgressEvent{Kind: EventPhase, Phase: phase, Line: trimmed}
	case strings.HasPrefix(lower, "resolving dependencies"),
		strings.HasPrefix(lower, "looking for conflicting packages"):
		return ProgressEvent{Kind: EventPhase, Phase: strings.TrimSuffix(trimmed, "..."), Line: trimmed}
	default:
		return ProgressEvent{Kind: EventLog, Line: trimmed}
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
