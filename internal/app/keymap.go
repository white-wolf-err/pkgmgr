// Package app implements the root Bubble Tea v2 model, Vim-first modal key
// router, asynchronous catalog/search lifecycle, and responsive TUI layout.
package app

import "github.com/white-wolf-err/pkgmgr/internal/ui/components"

// ModalKind identifies the currently active overlay, if any.
type ModalKind uint8

const (
	ModalNone ModalKind = iota
	ModalConfirm
	ModalProgress
	ModalInteractivePTY
	ModalRepoDiff
	ModalBackups
	ModalSettings
	ModalCleanup
	ModalSudoPrompt
	ModalHelp
	ModalHistory
)

// TabFromString converts CLI --tab values into a TabID.
func TabFromString(s string) components.TabID {
	switch s {
	case "remove":
		return components.TabRemove
	case "updates":
		return components.TabUpdates
	case "repos":
		return components.TabRepos
	default:
		return components.TabInstall
	}
}
