// Package appmeta holds the centralized application identity and build metadata.
//
// All XDG paths, lockfiles, repo override/pin filenames, and UI titles derive
// dynamically from Name.
package appmeta

import "fmt"

// Identity constants used across CLI output, XDG paths, and UI titles.
const (
	Name        = "rig"
	Tagline     = "Unified Cross-Distro Package Manager TUI"
	RepoOwner   = "white-wolf-err"
	RepoName    = "rig"
	DefaultMode = "non_interactive"
)

// Build-time variables injected via -ldflags="-X ...".
var (
	Version   = "0.1.0-dev"
	Commit    = "none"
	BuildDate = "unknown"
)

// FullVersion returns a single-line version string for --version output.
func FullVersion() string {
	return fmt.Sprintf("%s %s (commit %s, built %s)", Name, Version, Commit, BuildDate)
}
