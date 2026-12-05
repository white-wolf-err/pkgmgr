// Package appmeta holds the centralized application identity and build metadata.
//
// When renaming this project from the working placeholder "pkgmgr" to a final
// name, update Name here alongside go.mod, Makefile, scripts/build.sh, and
// cmd/<name>. All XDG paths, lockfiles, and UI titles derive from Name.
package appmeta

import "fmt"

// Identity constants used across CLI output, XDG paths, and UI titles.
const (
	Name        = "pkgmgr"
	Tagline     = "Unified Cross-Distro Package Manager TUI"
	RepoOwner   = "white-wolf-err"
	RepoName    = "pkgmgr"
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
