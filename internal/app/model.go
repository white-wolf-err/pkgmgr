package app

import (
	"context"
	"strings"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
	"github.com/white-wolf-err/pkgmgr/internal/cache"
	"github.com/white-wolf-err/pkgmgr/internal/config"
	"github.com/white-wolf-err/pkgmgr/internal/history"
	"github.com/white-wolf-err/pkgmgr/internal/search"
	"github.com/white-wolf-err/pkgmgr/internal/ui/components"
	"github.com/white-wolf-err/pkgmgr/internal/ui/modals"
	"github.com/white-wolf-err/pkgmgr/internal/ui/theme"
	"github.com/white-wolf-err/pkgmgr/internal/ui/views"
)

// Options configures the root TUI Model at startup.
type Options struct {
	Provider    backend.PackageProvider
	RepoManager backend.RepoManager
	Caps        backend.SystemCapabilities
	Config      config.Config
	ConfigPath  string
	CacheStore  *cache.Store
	History     *history.Store
	InitialTab  components.TabID
	Variant     config.UIVariant
	DryRun      bool
	ForceSync   bool
	Interactive bool
	UpdateFocus bool
}

// Model is the root Bubble Tea v2 application model.
type Model struct {
	opts Options

	provider    backend.PackageProvider
	repoManager backend.RepoManager
	caps        backend.SystemCapabilities
	cfg         config.Config
	configPath  string
	cacheStore  *cache.Store
	history     *history.Store

	width       int
	height      int
	isDark      bool
	theme       theme.Theme
	showPreview bool

	activeTab components.TabID
	modal     ModalKind
	pendingG  bool

	// Catalog & search state
	available      []backend.Package
	installed      []backend.Package
	updates        []backend.UpdateItem
	availIdx       *search.Index
	instIdx        *search.Index
	availMatches   []search.Match
	instMatches    []search.Match
	detailCache    map[string]backend.Package
	detailLoading  bool
	syncing        bool
	syncSpinner    spinner.Model
	statusMsg      string

	// Install tab
	installInput   textinput.Model
	installSearch  bool
	installChips   []views.InstallFilterChip
	installChipIdx int
	installCursor  int
	installOffset  int
	installGen     uint64
	installCancel  context.CancelFunc

	// Remove tab
	removeInput   textinput.Model
	removeSearch  bool
	removeFilter  int
	removeCursor  int
	removeOffset  int
	removeGen     uint64
	removeCancel  context.CancelFunc

	// Updates tab
	updatesCursor int
	updatesOffset int

	// Repos tab
	repos         []backend.RepoInfo
	origRepoOrder []string
	reposCursor   int
	reposOffset   int
	reposDirty    bool
	backups       []backend.BackupEntry
	backupCursor  int
	pendingDiff   backend.RepoChangeDiff
	pendingAction string // "tx" | "repo_apply" | "repo_rollback"

	// Queue
	queue      map[string]backend.TxAction
	sysUpgrade bool

	// Overlays
	confirm       modals.ConfirmState
	progress      modals.ProgressState
	progressCh    chan tea.Msg
	settingsCur   int
	cleanupCur    int
	sudoInput     textinput.Model
	sudoErr       string
	pendingSpecs  []backend.CommandSpec
	pendingTarget []string
	ptyQueue      []backend.CommandSpec
	ptyTargets    []string
}

// NewModel initializes the Bubble Tea v2 root Model.
func NewModel(opts Options) Model {
	cfg := opts.Config
	cfg.Normalize()
	if opts.Interactive {
		cfg.General.ExecutionMode = config.ExecInteractive
	}
	if opts.Variant != "" {
		cfg.General.UIVariant = opts.Variant
		cfg.Normalize()
	}

	th := theme.New(cfg.General.ThemeMode, cfg.General.IconMode, true)

	sp := spinner.New(spinner.WithSpinner(spinner.Dot))

	instIn := newBeamInput("press / to search...", 28, false, true)
	remIn := newBeamInput("press / to filter...", 26, false, true)
	protIn := textinput.New()
	protIn.Placeholder = "CONFIRM"
	protIn.SetWidth(14)
	protIn.SetStyles(textinput.DefaultStyles(true))

	sudoIn := textinput.New()
	sudoIn.Placeholder = "sudo password"
	sudoIn.EchoMode = textinput.EchoPassword
	sudoIn.EchoCharacter = '•'
	sudoIn.SetWidth(28)
	sudoIn.SetStyles(textinput.DefaultStyles(true))

	chips := []views.InstallFilterChip{
		{Label: "All"},
		{Label: "Installed", OnlyIn: true},
		{Label: "Not Installed", NotIn: true},
	}

	m := Model{
		opts:         opts,
		provider:     opts.Provider,
		repoManager:  opts.RepoManager,
		caps:         opts.Caps,
		cfg:          cfg,
		configPath:   opts.ConfigPath,
		cacheStore:   opts.CacheStore,
		history:      opts.History,
		width:        120,
		height:       34,
		isDark:       true,
		theme:        th,
		showPreview:  true,
		activeTab:    opts.InitialTab,
		detailCache:  make(map[string]backend.Package),
		syncSpinner:  sp,
		installInput: instIn,
		installChips: chips,
		removeInput:  remIn,
		queue:        make(map[string]backend.TxAction),
		sysUpgrade:   opts.UpdateFocus,
		confirm: modals.ConfirmState{
			ProtectedInput: protIn,
		},
		progress: modals.ProgressState{
			Spinner: sp,
		},
		sudoInput: sudoIn,
	}
	if opts.History != nil {
		m.progress.HistoryPath = opts.History.LogPath()
	}
	if opts.UpdateFocus {
		m.activeTab = components.TabUpdates
	}
	return m
}

// Init kicks off terminal background probing, spinner ticking, and catalog load.
func (m Model) Init() tea.Cmd {
	return tea.Batch(
		tea.RequestBackgroundColor,
		m.syncSpinner.Tick,
		m.loadInitialCmd(),
	)
}

func (m Model) isInteractiveDefault() bool {
	return m.cfg.General.ExecutionMode == config.ExecInteractive
}

func newBeamInput(placeholder string, width int, password bool, isDark bool) textinput.Model {
	in := textinput.New()
	in.Prompt = ""
	in.Placeholder = placeholder
	in.SetWidth(width)
	in.SetVirtualCursor(false)
	if password {
		in.EchoMode = textinput.EchoPassword
		in.EchoCharacter = '•'
	}
	st := beamStyles(isDark)
	in.SetStyles(st)
	return in
}

func beamStyles(isDark bool) textinput.Styles {
	st := textinput.DefaultStyles(isDark)
	st.Cursor.Shape = tea.CursorBar
	st.Cursor.Blink = true
	return st
}

func (m *Model) rebuildTheme() {
	m.theme = theme.New(m.cfg.General.ThemeMode, m.cfg.General.IconMode, m.isDark)
	st := beamStyles(m.isDark)
	m.installInput.SetStyles(st)
	m.removeInput.SetStyles(st)
	modalSt := textinput.DefaultStyles(m.isDark)
	m.confirm.ProtectedInput.SetStyles(modalSt)
	m.sudoInput.SetStyles(modalSt)
}

func (m *Model) queueCounts() (ins, rem, upg int) {
	for _, a := range m.queue {
		switch a.Op {
		case backend.OpInstall:
			ins++
		case backend.OpRemove:
			rem++
		case backend.OpUpgrade:
			upg++
		}
	}
	return ins, rem, upg
}

func (m *Model) queuedOp(key backend.PkgKey) (backend.TxOp, bool) {
	act, ok := m.queue[key.String()]
	return act.Op, ok
}

func (m *Model) isQueued(key backend.PkgKey) bool {
	_, ok := m.queue[key.String()]
	return ok
}

func (m *Model) activeTabCursorReset() {
	switch m.activeTab {
	case components.TabInstall:
		m.installCursor, m.installOffset = 0, 0
	case components.TabRemove:
		m.removeCursor, m.removeOffset = 0, 0
	}
}

func (m *Model) selectedInstallPkg() *backend.Package {
	if m.installCursor < 0 || m.installCursor >= len(m.availMatches) {
		return nil
	}
	idx := m.availMatches[m.installCursor].Index
	pkg := m.available[idx]
	if cached, ok := m.detailCache[pkg.Key.String()]; ok {
		pkg = mergePkgDetail(pkg, cached)
	}
	return &pkg
}

func (m *Model) selectedRemovePkg() *backend.Package {
	if m.removeCursor < 0 || m.removeCursor >= len(m.instMatches) {
		return nil
	}
	idx := m.instMatches[m.removeCursor].Index
	pkg := m.installed[idx]
	if cached, ok := m.detailCache[pkg.Key.String()]; ok {
		pkg = mergePkgDetail(pkg, cached)
	}
	return &pkg
}

func (m *Model) selectedUpdatePkg() *backend.Package {
	if m.updatesCursor < 0 || m.updatesCursor >= len(m.updates) {
		return nil
	}
	u := m.updates[m.updatesCursor]
	pkg := backend.Package{
		Key:              u.Key,
		Version:          u.NewVersion,
		InstalledVersion: u.CurrentVersion,
		Installed:        true,
		Upgradable:       true,
	}
	if cached, ok := m.detailCache[u.Key.String()]; ok {
		pkg = mergePkgDetail(pkg, cached)
	}
	return &pkg
}

func mergePkgDetail(base, detail backend.Package) backend.Package {
	detail.Installed = base.Installed
	if base.InstalledVersion != "" {
		detail.InstalledVersion = base.InstalledVersion
	}
	detail.Upgradable = base.Upgradable
	detail.Orphan = base.Orphan
	detail.Protected = base.Protected
	detail.ProtectReason = base.ProtectReason
	if base.Reason != backend.ReasonUnknown {
		detail.Reason = base.Reason
	}
	return detail
}

func (m *Model) rebuildInstallChips(repos []backend.RepoInfo) {
	chips := []views.InstallFilterChip{
		{Label: "All"},
		{Label: "Installed", OnlyIn: true},
		{Label: "Not Installed", NotIn: true},
	}
	for _, r := range repos {
		chips = append(chips, views.InstallFilterChip{
			Label: r.ID,
			Repo:  r.ID,
		})
	}
	m.installChips = chips
	if m.installChipIdx >= len(chips) {
		m.installChipIdx = 0
	}
}

func (m *Model) syncInstallOpts() search.FilterOptions {
	if m.installChipIdx < 0 || m.installChipIdx >= len(m.installChips) {
		return search.FilterOptions{}
	}
	c := m.installChips[m.installChipIdx]
	return search.FilterOptions{
		Repo:          c.Repo,
		OnlyInstalled: c.OnlyIn,
		OnlyNotInst:   c.NotIn,
	}
}

func (m *Model) syncRemoveOpts() search.FilterOptions {
	switch views.RemoveFilterKind(m.removeFilter) {
	case views.RemoveFilterAll:
		return search.FilterOptions{}
	case views.RemoveFilterExplicit:
		return search.FilterOptions{OnlyExplicit: true}
	case views.RemoveFilterDeps:
		return search.FilterOptions{OnlyDeps: true}
	case views.RemoveFilterForeign:
		return search.FilterOptions{OnlyForeign: true}
	case views.RemoveFilterOrphans:
		// Orphan matching handled via synthetic filter in runRemoveSearch.
		return search.FilterOptions{}
	default:
		return search.FilterOptions{}
	}
}

func (m *Model) applyPreferredRepoPriority() {
	base := make(map[string]int, len(m.repos))
	for i, r := range m.repos {
		base[r.ID] = i + 1
	}
	pref := m.cfg.Priorities.PreferredRepo
	apply := func(list []backend.Package) []backend.Package {
		out := make([]backend.Package, len(list))
		copy(out, list)
		for i := range out {
			repo := out[i].Key.Repo
			if pref != "" && pref != "auto" && repo == pref {
				out[i].RepoPriority = 0
			} else if len(base) > 0 {
				if p, ok := base[repo]; ok {
					out[i].RepoPriority = p
				} else {
					out[i].RepoPriority = 999
				}
			} else if pref != "" && pref != "auto" && out[i].RepoPriority == 0 {
				out[i].RepoPriority = 1
			}
		}
		return out
	}
	m.available = apply(m.available)
	m.installed = apply(m.installed)
}

func (m *Model) updateListLengthsAndClamp() {
	listH := m.listHeight()
	m.installOffset, _, m.installCursor = components.ClampWindow(len(m.availMatches), m.installCursor, m.installOffset, listH)
	m.removeOffset, _, m.removeCursor = components.ClampWindow(len(m.instMatches), m.removeCursor, m.removeOffset, listH)
	m.updatesOffset, _, m.updatesCursor = components.ClampWindow(len(m.updates), m.updatesCursor, m.updatesOffset, listH)
	m.reposOffset, _, m.reposCursor = components.ClampWindow(len(m.repos), m.reposCursor, m.reposOffset, listH)
}

func (m Model) bodyHeight(w, h int) int {
	headerLines := 2
	if m.cfg.General.UIVariant == config.VariantCompact && w >= 100 {
		headerLines = 1
	}
	filterLines := 1
	showTopChips := !(m.cfg.General.UIVariant == config.VariantWorkbench && w >= 115)
	if showTopChips && (m.activeTab == components.TabInstall || m.activeTab == components.TabRemove) {
		if w < 105 {
			filterLines = 2
		}
	}
	footerLines := 2
	return max(6, h-headerLines-filterLines-footerLines)
}

func (m Model) listHeight() int {
	w := max(40, m.width)
	h := max(14, m.height)
	bodyH := m.bodyHeight(w, h)
	if m.cfg.General.UIVariant == config.VariantCompact && m.showPreview && bodyH >= 12 {
		return max(5, (bodyH*60)/100-2)
	}
	if w < 110 && w >= 80 && m.showPreview {
		return max(5, (bodyH*56)/100-2)
	}
	return max(5, bodyH-2)
}

func sameOrder(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func hasPendingOrphans(pkgs []backend.Package) []string {
	var out []string
	for _, p := range pkgs {
		if p.Orphan && !p.Protected {
			out = append(out, p.Key.Name)
		}
	}
	return out
}

func countOrphans(pkgs []backend.Package) int {
	n := 0
	for _, p := range pkgs {
		if p.Orphan {
			n++
		}
	}
	return n
}

func stringsJoinTargets(actions []backend.TxAction, sysUpgrade bool) []string {
	var out []string
	if sysUpgrade {
		out = append(out, "system-upgrade")
	}
	for _, a := range actions {
		out = append(out, a.Op.String()+":"+a.Pkg.Key.Target(true))
	}
	return out
}

func formatStatusCount(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strings.TrimSpace(word)
}
