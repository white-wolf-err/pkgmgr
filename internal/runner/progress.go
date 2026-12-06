// Package runner executes package transactions either non-interactively with
// live unbuffered PTY stdout streaming or interactively via Bubble Tea PTY handoff.
package runner

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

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
	rePkgStepCounted = regexp.MustCompile(`(?i)^\((\d+)/(\d+)\)\s+(installing|upgrading|reinstalling|removing|purging|deleting|downgrading)\s+([^\s(]+?)(?:\.{3})?(?:\s|\(|$)`)
	rePkgStepPlain   = regexp.MustCompile(`(?i)^(installing|upgrading|reinstalling|removing|purging|setting up|unpacking|erasing)\s*:?\s+([^\s(]+?)(?:\.{3})?(?:\s|\(|$)`)
	rePurgeConfig    = regexp.MustCompile(`(?i)^purging configuration files for\s+([^\s(]+?)(?:\.{3})?(?:\s|\(|$)`)
	reHookStep       = regexp.MustCompile(`^\((\d+)/(\d+)\)\s+(.+)$`)
	reDownloading    = regexp.MustCompile(`^([^\s]+)\s+downloading\.\.\.$`)
	rePacmanDLTotal  = regexp.MustCompile(`^Total\s*\(\s*(\d+)/(\d+)\)`)

	rePacmanDL     = regexp.MustCompile(`(?i)^Total Download Size:\s*([0-9.,]+\s*[KMGTPE]?i?B)`)
	rePacmanNet    = regexp.MustCompile(`(?i)^Net Upgrade Size:\s*([+-]?[0-9.,]+\s*[KMGTPE]?i?B)`)
	rePacmanInstSz = regexp.MustCompile(`(?i)^Total Installed Size:\s*([0-9.,]+\s*[KMGTPE]?i?B)`)
	rePacmanRemSz  = regexp.MustCompile(`(?i)^Total Removed Size:\s*([0-9.,]+\s*[KMGTPE]?i?B)`)
	reAptDL        = regexp.MustCompile(`(?i)^(?:Need to get\s+(?:[0-9.,]+\s*[KMGTPE]?i?B/)?|Fetched\s+)([0-9.,]+\s*[KMGTPE]?i?B)`)
	reAptUsed      = regexp.MustCompile(`(?i)^After this operation,\s*([0-9.,]+\s*[KMGTPE]?i?B)\s+of additional disk space will be used`)
	reAptFreed     = regexp.MustCompile(`(?i)^After this operation,\s*([0-9.,]+\s*[KMGTPE]?i?B)\s+disk space will be freed`)
	reDnfDL        = regexp.MustCompile(`(?i)^Total download size:\s*([0-9.,]+\s*[KMGTPE]?i?B?)`)
	reDnfInst      = regexp.MustCompile(`(?i)^Installed size:\s*([0-9.,]+\s*[KMGTPE]?i?B?)`)
	reDnfFreed     = regexp.MustCompile(`(?i)^Freed space:\s*([0-9.,]+\s*[KMGTPE]?i?B?)`)
	reZypperDL     = regexp.MustCompile(`(?i)^Overall download size:\s*([0-9.,]+\s*[KMGTPE]?i?B)`)
	reZypperUsed   = regexp.MustCompile(`(?i)^After the operation,\s+additional\s+([0-9.,]+\s*[KMGTPE]?i?B)\s+will be used`)
	reZypperFreed  = regexp.MustCompile(`(?i)^After the operation,\s+([0-9.,]+\s*[KMGTPE]?i?B)\s+will be freed`)
)

// ParsePacmanLine strips ANSI escapes and extracts real milestones, package counts,
// downloads, and phases from LC_ALL=C pacman/apt/dnf/zypper stdout/stderr lines.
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

	if m := rePacmanDLTotal.FindStringSubmatch(clean); len(m) == 3 {
		cur, _ := strconv.Atoi(m[1])
		tot, _ := strconv.Atoi(m[2])
		return ProgressEvent{
			Kind:    EventDownload,
			Current: cur,
			Total:   tot,
			Line:    clean,
		}
	}

	if m := rePkgStepCounted.FindStringSubmatch(clean); len(m) == 5 {
		cur, _ := strconv.Atoi(m[1])
		tot, _ := strconv.Atoi(m[2])
		pkg := strings.TrimRight(m[4], ".")
		if pkg != "" {
			return ProgressEvent{
				Kind:      EventPkgProgress,
				PkgAction: strings.ToLower(m[3]),
				PkgName:   pkg,
				Current:   cur,
				Total:     tot,
				Line:      clean,
			}
		}
	}

	if m := rePurgeConfig.FindStringSubmatch(clean); len(m) == 2 {
		pkg := strings.TrimRight(m[1], ".")
		if pkg != "" {
			return ProgressEvent{
				Kind:      EventPkgProgress,
				PkgAction: "removing",
				PkgName:   pkg,
				Line:      clean,
			}
		}
	}

	lower := strings.ToLower(clean)
	if isProseProgressPhase(lower) {
		return ProgressEvent{Kind: EventPhase, Phase: strings.TrimSuffix(strings.TrimSuffix(clean, ":"), "..."), Line: clean}
	}

	if m := rePkgStepPlain.FindStringSubmatch(clean); len(m) == 3 {
		act := strings.ToLower(m[1])
		switch act {
		case "setting up", "unpacking":
			act = "installing"
		case "purging", "erasing":
			act = "removing"
		}
		pkg := strings.TrimRight(m[2], ".")
		if pkg != "" {
			return ProgressEvent{
				Kind:      EventPkgProgress,
				PkgAction: act,
				PkgName:   pkg,
				Line:      clean,
			}
		}
	}

	if m := reHookStep.FindStringSubmatch(clean); len(m) == 4 {
		cur, _ := strconv.Atoi(m[1])
		tot, _ := strconv.Atoi(m[2])
		step := strings.TrimSuffix(m[3], "...")
		loStep := strings.ToLower(step)
		if strings.HasPrefix(loStep, "checking keys in keyring") ||
			strings.HasPrefix(loStep, "checking package integrity") ||
			strings.HasPrefix(loStep, "loading package files") ||
			strings.HasPrefix(loStep, "checking for file conflicts") ||
			strings.HasPrefix(loStep, "checking available disk space") {
			label := strings.SplitN(step, "[", 2)[0]
			label = strings.TrimSpace(label)
			if tot > 0 {
				label = fmt.Sprintf("%s (%d/%d)", label, cur, tot)
			}
			return ProgressEvent{Kind: EventPhase, Phase: label, Line: clean}
		}
		return ProgressEvent{
			Kind:    EventHookProgress,
			Phase:   step,
			Current: cur,
			Total:   tot,
			Line:    clean,
		}
	}

	switch {
	case isDiagnosticErrorLine(lower):
		return ProgressEvent{Kind: EventError, Line: clean}
	case strings.HasPrefix(lower, "warning:") || strings.HasPrefix(lower, "w: "):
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

func isProseProgressPhase(lower string) bool {
	if strings.HasPrefix(lower, "removing all files from cache") ||
		strings.HasPrefix(lower, "removing unused sync repositories") ||
		strings.HasPrefix(lower, "removing uninstalled packages from cache") ||
		strings.HasPrefix(lower, "removing old packages from cache") ||
		strings.HasPrefix(lower, "removing aur packages from cache") ||
		strings.HasPrefix(lower, "removing untracked aur files from cache") ||
		strings.HasPrefix(lower, "removing unused dependencies") ||
		strings.HasPrefix(lower, "removing dependent packages") ||
		strings.HasPrefix(lower, "installing dependencies") ||
		strings.HasPrefix(lower, "installing weak dependencies") ||
		strings.HasPrefix(lower, "installing group") {
		return true
	}
	// DNF transaction table section headers (e.g. "Installing dependencies:", "Upgrading:")
	if strings.HasSuffix(lower, ":") {
		for _, pfx := range []string{"installing ", "upgrading ", "reinstalling ", "removing ", "downgrading "} {
			if strings.HasPrefix(lower, pfx) {
				return true
			}
		}
	}
	return false
}

func isDiagnosticErrorLine(lower string) bool {
	return strings.HasPrefix(lower, "error:") ||
		strings.HasPrefix(lower, "e: ") ||
		strings.HasPrefix(lower, "sudo:") ||
		strings.HasPrefix(lower, "doas:") ||
		strings.HasPrefix(lower, "fatal:") ||
		strings.HasPrefix(lower, "problem:")
}

// SuggestInteractiveRetry reports whether an error log indicates a conflict or
// manual choice that can be resolved cleanly by retrying in Interactive PTY mode.
func SuggestInteractiveRetry(lines []string) bool {
	joined := strings.ToLower(strings.Join(lines, "\n"))
	if strings.Contains(joined, "omarchy_allow_direct_pacman=1") ||
		strings.Contains(joined, "omarchy updates should normally") {
		return false
	}
	patterns := []string{
		"are in conflict",
		"unresolvable package conflicts",
		"failed to prepare transaction",
		"replace ",
		"exists in filesystem",
		"import pgp key",
		"providers available",
		"is in ignorepkg",
		"is in ignoregroup",
		"[y/n]",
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

// FormatDuration formats an elapsed transaction duration crisply with sub-second precision.
func FormatDuration(d time.Duration) string {
	if d <= 0 {
		return "0ms"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < time.Minute {
		return fmt.Sprintf("%.2fs", d.Seconds())
	}
	m := int(d / time.Minute)
	rem := d - time.Duration(m)*time.Minute
	return fmt.Sprintf("%dm%.1fs", m, rem.Seconds())
}

func parseFlexibleBytes(raw string) (int64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, false
	}
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = strings.TrimSpace(strings.TrimPrefix(s, "-"))
	} else if strings.HasPrefix(s, "+") {
		s = strings.TrimSpace(strings.TrimPrefix(s, "+"))
	}
	fields := strings.Fields(s)
	var numStr, unitStr string
	if len(fields) >= 2 {
		numStr = fields[0]
		unitStr = fields[1]
	} else {
		// Split contiguous number+unit like "12.3M" or "512kB".
		idx := 0
		for idx < len(s) && ((s[idx] >= '0' && s[idx] <= '9') || s[idx] == '.' || s[idx] == ',') {
			idx++
		}
		if idx == 0 {
			return 0, false
		}
		numStr = s[:idx]
		unitStr = strings.TrimSpace(s[idx:])
	}
	numStr = strings.ReplaceAll(numStr, ",", "")
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return 0, false
	}
	unit := strings.ToLower(strings.TrimRight(unitStr, "."))
	mult := 1.0
	switch unit {
	case "", "b", "bytes":
		mult = 1
	case "k", "kb", "kib":
		mult = 1024
	case "m", "mb", "mib":
		mult = 1024 * 1024
	case "g", "gb", "gib":
		mult = 1024 * 1024 * 1024
	case "t", "tb", "tib":
		mult = 1024 * 1024 * 1024 * 1024
	}
	bytes := int64(val * mult)
	if neg {
		bytes = -bytes
	}
	return bytes, true
}

// ParseTransactionStats extracts download/disk-size deltas and diagnostic error lines
// from captured pacman/apt/dnf/zypper output, summing across multi-step runs cleanly.
func ParseTransactionStats(lines []string) (stats TxStats, errLines []string) {
	seenErr := make(map[string]struct{})

	type stepSizes struct {
		dl          int64
		hasDL       bool
		pacNet      int64
		hasPacNet   bool
		pacInst     int64
		hasPacInst  bool
		pacRem      int64
		hasPacRem   bool
		otherDelta  int64
		hasOtherDel bool
	}
	var cur stepSizes
	flushStep := func() {
		if cur.hasDL {
			stats.DownloadBytes += cur.dl
			stats.HasDownloadBytes = true
		}
		switch {
		case cur.hasPacNet:
			stats.InstalledDeltaBytes += cur.pacNet
			stats.HasSizeDelta = true
		case cur.hasPacRem:
			stats.InstalledDeltaBytes -= cur.pacRem
			stats.HasSizeDelta = true
		case cur.hasPacInst:
			stats.InstalledDeltaBytes += cur.pacInst
			stats.HasSizeDelta = true
		}
		if cur.hasOtherDel {
			stats.InstalledDeltaBytes += cur.otherDelta
			stats.HasSizeDelta = true
		}
		cur = stepSizes{}
	}

	for _, raw := range lines {
		clean := strings.TrimSpace(ansi.Strip(raw))
		if clean == "" {
			continue
		}
		lower := strings.ToLower(clean)
		if isDiagnosticErrorLine(lower) ||
			strings.Contains(lower, "permission denied") ||
			strings.Contains(lower, "failed to ") ||
			strings.Contains(lower, "could not ") ||
			strings.Contains(lower, "timed out reading password") {
			if _, dup := seenErr[clean]; !dup {
				seenErr[clean] = struct{}{}
				errLines = append(errLines, clean)
				if len(errLines) > 25 {
					errLines = errLines[len(errLines)-25:]
				}
			}
		}

		switch {
		case rePacmanDL.MatchString(clean):
			if b, ok := parseFlexibleBytes(rePacmanDL.FindStringSubmatch(clean)[1]); ok {
				if cur.hasDL || cur.hasPacRem || cur.hasOtherDel {
					flushStep()
				}
				cur.dl = b
				cur.hasDL = true
			}
		case rePacmanNet.MatchString(clean):
			if b, ok := parseFlexibleBytes(rePacmanNet.FindStringSubmatch(clean)[1]); ok {
				if cur.hasPacNet || cur.hasPacRem || cur.hasOtherDel {
					flushStep()
				}
				cur.pacNet = b
				cur.hasPacNet = true
			}
		case rePacmanInstSz.MatchString(clean):
			if b, ok := parseFlexibleBytes(rePacmanInstSz.FindStringSubmatch(clean)[1]); ok {
				if cur.hasPacInst || cur.hasPacRem || cur.hasOtherDel {
					flushStep()
				}
				cur.pacInst = b
				cur.hasPacInst = true
			}
		case rePacmanRemSz.MatchString(clean):
			if b, ok := parseFlexibleBytes(rePacmanRemSz.FindStringSubmatch(clean)[1]); ok {
				if cur.hasPacRem || cur.hasPacInst || cur.hasPacNet || cur.hasDL || cur.hasOtherDel {
					flushStep()
				}
				cur.pacRem = b
				cur.hasPacRem = true
			}
		case reAptDL.MatchString(clean):
			if b, ok := parseFlexibleBytes(reAptDL.FindStringSubmatch(clean)[1]); ok {
				if strings.HasPrefix(lower, "fetched") {
					// Fetched refines Need to get for the same apt step.
					if cur.hasPacInst || cur.hasPacNet || cur.hasPacRem || cur.hasOtherDel {
						flushStep()
					}
				} else if cur.hasDL || cur.hasPacInst || cur.hasPacNet || cur.hasPacRem || cur.hasOtherDel {
					flushStep()
				}
				cur.dl = b
				cur.hasDL = true
			}
		case reAptUsed.MatchString(clean):
			if b, ok := parseFlexibleBytes(reAptUsed.FindStringSubmatch(clean)[1]); ok {
				if cur.hasOtherDel || cur.hasPacInst || cur.hasPacNet || cur.hasPacRem {
					flushStep()
				}
				cur.otherDelta = b
				cur.hasOtherDel = true
			}
		case reAptFreed.MatchString(clean):
			if b, ok := parseFlexibleBytes(reAptFreed.FindStringSubmatch(clean)[1]); ok {
				if cur.hasOtherDel || cur.hasPacInst || cur.hasPacNet || cur.hasPacRem {
					flushStep()
				}
				cur.otherDelta = -b
				cur.hasOtherDel = true
			}
		case reDnfDL.MatchString(clean):
			if b, ok := parseFlexibleBytes(reDnfDL.FindStringSubmatch(clean)[1]); ok {
				if cur.hasDL || cur.hasOtherDel || cur.hasPacInst || cur.hasPacNet || cur.hasPacRem {
					flushStep()
				}
				cur.dl = b
				cur.hasDL = true
			}
		case reDnfInst.MatchString(clean):
			if b, ok := parseFlexibleBytes(reDnfInst.FindStringSubmatch(clean)[1]); ok && !cur.hasOtherDel {
				if cur.hasPacInst || cur.hasPacNet || cur.hasPacRem {
					flushStep()
				}
				cur.otherDelta = b
				cur.hasOtherDel = true
			}
		case reDnfFreed.MatchString(clean):
			if b, ok := parseFlexibleBytes(reDnfFreed.FindStringSubmatch(clean)[1]); ok {
				if cur.hasOtherDel || cur.hasPacInst || cur.hasPacNet || cur.hasPacRem {
					flushStep()
				}
				cur.otherDelta = -b
				cur.hasOtherDel = true
			}
		case reZypperDL.MatchString(clean):
			if b, ok := parseFlexibleBytes(reZypperDL.FindStringSubmatch(clean)[1]); ok {
				if cur.hasDL || cur.hasOtherDel || cur.hasPacInst || cur.hasPacNet || cur.hasPacRem {
					flushStep()
				}
				cur.dl = b
				cur.hasDL = true
			}
		case reZypperUsed.MatchString(clean):
			if b, ok := parseFlexibleBytes(reZypperUsed.FindStringSubmatch(clean)[1]); ok {
				if cur.hasOtherDel || cur.hasPacInst || cur.hasPacNet || cur.hasPacRem {
					flushStep()
				}
				cur.otherDelta = b
				cur.hasOtherDel = true
			}
		case reZypperFreed.MatchString(clean):
			if b, ok := parseFlexibleBytes(reZypperFreed.FindStringSubmatch(clean)[1]); ok {
				if cur.hasOtherDel || cur.hasPacInst || cur.hasPacNet || cur.hasPacRem {
					flushStep()
				}
				cur.otherDelta = -b
				cur.hasOtherDel = true
			}
		}
	}

	flushStep()
	return stats, errLines
}

// FinalizeTxStats populates structured package counts, size deltas, and error lines on res.
func FinalizeTxStats(res *TxResult, targets []string) {
	if res == nil {
		return
	}
	stats, errLines := ParseTransactionStats(res.Lines)
	for _, entry := range res.AppliedPackages {
		act, _, _ := strings.Cut(entry, ":")
		switch strings.ToLower(act) {
		case "installing":
			stats.InstalledCount++
		case "upgrading", "downgrading", "reinstalling":
			stats.UpgradedCount++
		case "removing", "purging", "deleting", "erasing":
			stats.RemovedCount++
		}
	}
	if !res.Success {
		applied := stats.InstalledCount + stats.UpgradedCount + stats.RemovedCount
		pkgTargets := 0
		for _, t := range targets {
			if t != "" && t != "system-upgrade" && t != "clean-cache" && t != "clean-orphans" && t != "reinstall-all" {
				pkgTargets++
			}
		}
		if pkgTargets > applied {
			stats.FailedCount = pkgTargets - applied
		} else {
			stats.FailedCount = 1
		}
	}
	res.Stats = stats
	res.ErrorLines = errLines
}
