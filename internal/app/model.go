package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/cache"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/history"
	"github.com/white-wolf-err/rig/internal/runner"
	"github.com/white-wolf-err/rig/internal/search"
	"github.com/white-wolf-err/rig/internal/ui/components"
	"github.com/white-wolf-err/rig/internal/ui/modals"
	"github.com/white-wolf-err/rig/internal/ui/theme"
	"github.com/white-wolf-err/rig/internal/ui/views"
)

// Options configures the root TUI Model at startup.
type Options struct {
	Provider        backend.PackageProvider
	RepoManager     backend.RepoManager
	Caps            backend.SystemCapabilities
	Config          config.Config
	ConfigPath      string
	CacheStore      *cache.Store
	History         *history.Store
	Tracker         *history.RunTracker
	InitialTab      components.TabID
	InitialSource   string
	InitialQuery    string
	InitialStatus   string
	Variant         config.UIVariant
	DryRun          bool
	ForceSync       bool
	Interactive     bool
	UpdateFocus     bool
	TermProfile     colorprofile.Profile
	LiveTerminal    bool
	NetProber       backend.NetProber
	DisableNetProbe bool
	ForceNetAnim    *bool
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
	tracker     *history.RunTracker

	width       int
	height      int
	isDark      bool
	theme       theme.Theme
	showPreview bool

	activeTab components.TabID
	modal     ModalKind
	pendingG  bool

	// Catalog & search state
	available       []backend.Package
	installed       []backend.Package
	updates         []backend.UpdateItem
	availIdx        *search.Index
	instIdx         *search.Index
	availMatches    []search.Match
	instMatches     []search.Match
	byPkgName       map[string][]backend.Package
	detailCache     map[string]backend.Package
	detailLoading   bool
	detailScroll    int
	searchNavigated bool
	syncing         bool
	syncGen         uint64
	syncSpinner     spinner.Model
	statusMsg       string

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
	removeInput  textinput.Model
	removeSearch bool
	removeFilter int
	removeCursor int
	removeOffset int
	removeGen    uint64
	removeCancel context.CancelFunc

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
	queue           map[string]backend.TxAction
	sysUpgrade      bool
	quickQueueKey   string
	quickSysUpgrade bool

	// Overlays & lifecycle tracking
	confirm           modals.ConfirmState
	progress          modals.ProgressState
	progressCh        chan tea.Msg
	txCancel          context.CancelFunc
	txForceStop       func()
	activeTxRunID     string
	txAborting        bool
	txForceStopping   bool
	settingsCur       int
	helpScroll        int
	cleanupCur        int
	cleanupScopes     []string
	cleanupScopeIdx   int
	historyEntries    []history.TxRecord
	historyCursor     int
	historyFilter     int // 0: All, 1: Transactions, 2: Issues
	sudoInput         textinput.Model
	sudoErr           string
	sudoPass          string
	sudoChecking      bool
	sudoRetryCount    int
	initSourceApplied bool
	pendingSpecs      []backend.CommandSpec
	pendingTarget     []string
	pendingRetry      txRetryOrigin
	ptyQueue          []backend.CommandSpec
	ptyTargets        []string
	interactiveSess   *runner.InteractiveSession
	ptyScroll         int
	ptySummary        string
	ptyResult         *runner.TxResult
	net               *netRuntime
	uiGen             uint64
}

type txSourceKind uint8

const (
	txSourceUnknown txSourceKind = iota
	txSourceConfirm
	txSourceSystemUpgrade
	txSourceCleanupOrphans
	txSourceCleanupCache
	txSourceReinstallAll
)

type txRetryOrigin struct {
	kind               txSourceKind
	actions            []backend.TxAction
	sysUpgrade         bool
	explicitPrefix     bool
	bypassOmarchyGuard bool
	cleanupPkgs        []string
	cleanupScope       string
	cleanupMode        backend.CacheCleanMode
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

	instIn := newBeamInput("type / to search packages...", 28, false, th)
	remIn := newBeamInput("type / to filter installed...", 26, false, th)
	protIn := textinput.New()
	protIn.Placeholder = "CONFIRM"
	protIn.SetWidth(14)
	protIn.SetStyles(themeInputStyles(th, false))

	sudoIn := textinput.New()
	sudoIn.Placeholder = "sudo password"
	sudoIn.EchoMode = textinput.EchoPassword
	sudoIn.EchoCharacter = '•'
	sudoIn.SetWidth(28)
	sudoIn.SetStyles(themeInputStyles(th, false))

	chips := []views.InstallFilterChip{
		{Label: "All"},
		{Label: "Installed", OnlyIn: true},
		{Label: "Updates", OnlyUpd: true},
		{Label: "Not Installed", NotIn: true},
	}

	tracker := opts.Tracker
	if tracker == nil {
		tracker = history.NewTracker(opts.History)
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
		tracker:      tracker,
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
		m.progress.HistoryPath = opts.History.HumanLogPath()
	}
	if opts.UpdateFocus {
		m.activeTab = components.TabUpdates
	}
	if opts.InitialStatus != "" {
		m.statusMsg = opts.InitialStatus
	}
	if opts.InitialQuery != "" {
		m.installInput.SetValue(opts.InitialQuery)
		m.removeInput.SetValue(opts.InitialQuery)
	}
	m.applyInitialSourceChip()
	m.syncInputWidths()
	m.initNetwork()
	return m
}

// Init kicks off terminal background probing, spinner ticking, and catalog load.
func (m Model) Init() tea.Cmd {
	return tea.Batch(
		tea.RequestBackgroundColor,
		tea.RequestForegroundColor,
		m.syncSpinner.Tick,
		m.startNetworkCmds(),
		m.loadInitialCmd(),
	)
}

func (m Model) isInteractiveDefault() bool {
	return m.cfg.General.ExecutionMode == config.ExecInteractive
}

func newBeamInput(placeholder string, width int, password bool, th theme.Theme) textinput.Model {
	in := textinput.New()
	in.Prompt = ""
	in.Placeholder = placeholder
	in.SetWidth(width)
	in.SetVirtualCursor(false)
	if password {
		in.EchoMode = textinput.EchoPassword
		in.EchoCharacter = '•'
	}
	in.SetStyles(themeInputStyles(th, true))
	return in
}

func themeInputStyles(th theme.Theme, beam bool) textinput.Styles {
	cursorShape := tea.CursorBlock
	if beam {
		cursorShape = tea.CursorBar
	}
	if th.Mono {
		plain := lipgloss.NewStyle()
		return textinput.Styles{
			Focused: textinput.StyleState{
				Placeholder: plain.Faint(true),
				Suggestion:  plain.Faint(true),
				Prompt:      plain.Bold(true),
				Text:        plain,
			},
			Blurred: textinput.StyleState{
				Placeholder: plain.Faint(true),
				Suggestion:  plain.Faint(true),
				Prompt:      plain.Faint(true),
				Text:        plain.Faint(true),
			},
			Cursor: textinput.CursorStyle{
				Color: lipgloss.NoColor{},
				Shape: cursorShape,
				Blink: true,
			},
		}
	}
	return textinput.Styles{
		Focused: textinput.StyleState{
			Placeholder: th.Muted,
			Suggestion:  th.Muted,
			Prompt:      th.Keycap,
			Text:        th.RowNormal,
		},
		Blurred: textinput.StyleState{
			Placeholder: th.Muted,
			Suggestion:  th.Muted,
			Prompt:      th.Muted,
			Text:        th.Subtitle,
		},
		Cursor: textinput.CursorStyle{
			Color: th.AccentColor,
			Shape: cursorShape,
			Blink: true,
		},
	}
}

func (m *Model) rebuildTheme() {
	m.theme = theme.New(m.cfg.General.ThemeMode, m.cfg.General.IconMode, m.isDark)
	beamSt := themeInputStyles(m.theme, true)
	m.installInput.SetStyles(beamSt)
	m.removeInput.SetStyles(beamSt)
	modalSt := themeInputStyles(m.theme, false)
	m.confirm.ProtectedInput.SetStyles(modalSt)
	m.sudoInput.SetStyles(modalSt)
	if m.net != nil && m.net.machine != nil {
		m.net.termColors.TrueColor = m.net.trueColor && !m.theme.Mono
		m.net.machine.Configure(
			time.Now(),
			m.cfg.Network.Enabled,
			m.isNetAnimated(),
			m.cfg.Network.Style,
			m.cfg.Network.Host,
			time.Duration(m.cfg.Network.IntervalMs)*time.Millisecond,
		)
	}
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

func (m *Model) sortedQueueActions() []backend.TxAction {
	if len(m.queue) == 0 {
		return nil
	}
	actions := make([]backend.TxAction, 0, len(m.queue))
	for _, a := range m.queue {
		actions = append(actions, a)
	}
	rank := func(op backend.TxOp) int {
		switch op {
		case backend.OpSystemUpgrade:
			return 0
		case backend.OpInstall:
			return 1
		case backend.OpUpgrade:
			return 2
		case backend.OpRemove:
			return 3
		default:
			return 4
		}
	}
	sort.Slice(actions, func(i, j int) bool {
		ri, rj := rank(actions[i].Op), rank(actions[j].Op)
		if ri != rj {
			return ri < rj
		}
		ni, nj := strings.ToLower(actions[i].Pkg.Key.Name), strings.ToLower(actions[j].Pkg.Key.Name)
		if ni != nj {
			return ni < nj
		}
		return actions[i].Pkg.Key.Repo < actions[j].Pkg.Key.Repo
	})
	return actions
}

func (m *Model) isQueued(key backend.PkgKey) bool {
	_, ok := m.queue[key.String()]
	return ok
}

func (m *Model) resetTabCursor(tab components.TabID) {
	switch tab {
	case components.TabInstall:
		m.installCursor, m.installOffset = 0, 0
	case components.TabRemove:
		m.removeCursor, m.removeOffset = 0, 0
	case components.TabUpdates:
		m.updatesCursor, m.updatesOffset = 0, 0
	case components.TabRepos:
		m.reposCursor, m.reposOffset = 0, 0
	}
}

func (m *Model) activeTabCursorReset() {
	m.resetTabCursor(m.activeTab)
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
	pkg.AlsoInRepos = m.otherReposFor(pkg.Key)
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
	pkg.AlsoInRepos = m.otherReposFor(pkg.Key)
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
		Description:      u.Description,
		DownloadSize:     u.DownloadSize,
		Installed:        true,
		Upgradable:       true,
	}
	if cached, ok := m.detailCache[u.Key.String()]; ok {
		pkg = mergePkgDetail(pkg, cached)
		if u.NewVersion != "" && (pkg.Version == "" || (pkg.Version == pkg.InstalledVersion && u.NewVersion != u.CurrentVersion)) {
			pkg.Version = u.NewVersion
		}
	}
	pkg.AlsoInRepos = m.otherReposFor(pkg.Key)
	return &pkg
}

func (m *Model) otherReposFor(key backend.PkgKey) []string {
	alts := m.byPkgName[key.Name]
	if len(alts) == 0 {
		return nil
	}
	var out []string
	for _, p := range alts {
		if p.Key.Repo == "" || p.Key.Repo == key.Repo {
			continue
		}
		if p.Version != "" {
			out = append(out, fmt.Sprintf("%s (%s)", p.Key.Repo, p.Version))
		} else {
			out = append(out, p.Key.Repo)
		}
	}
	return out
}

func mergePkgDetail(base, detail backend.Package) backend.Package {
	detail.Installed = base.Installed
	if base.InstalledVersion != "" {
		detail.InstalledVersion = base.InstalledVersion
	}
	if detail.Description == "" {
		detail.Description = base.Description
	}
	if detail.DownloadSize == 0 {
		detail.DownloadSize = base.DownloadSize
	}
	if detail.InstalledSize == 0 {
		detail.InstalledSize = base.InstalledSize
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

func chipRepoID(r backend.RepoInfo) string {
	id := r.ID
	if r.Backend == "flatpak" {
		id = strings.TrimSuffix(strings.TrimSuffix(id, " (user)"), " (system)")
	}
	return id
}

func (m *Model) rebuildInstallChips(repos []backend.RepoInfo) {
	var prevChip views.InstallFilterChip
	hasPrev := m.installChipIdx >= 0 && m.installChipIdx < len(m.installChips)
	if hasPrev {
		prevChip = m.installChips[m.installChipIdx]
	}

	chips := []views.InstallFilterChip{
		{Label: "All"},
		{Label: "Installed", OnlyIn: true},
		{Label: "Updates", OnlyUpd: true},
		{Label: "Not Installed", NotIn: true},
	}
	var repoChips []views.InstallFilterChip
	seenRepo := make(map[string]bool)
	for _, r := range repos {
		repoID := chipRepoID(r)
		if repoID == "" || seenRepo[repoID] {
			continue
		}
		seenRepo[repoID] = true
		repoChips = append(repoChips, views.InstallFilterChip{
			Label: repoID,
			Repo:  repoID,
		})
	}
	if m.hasAURChip() && !seenRepo["aur"] {
		seenRepo["aur"] = true
		repoChips = append(repoChips, views.InstallFilterChip{
			Label: "aur",
			Repo:  "aur",
		})
	}
	for _, extraRepo := range m.extraSourceChips(seenRepo) {
		repoChips = append(repoChips, views.InstallFilterChip{
			Label: extraRepo,
			Repo:  extraRepo,
		})
	}
	if pref := strings.TrimSpace(m.cfg.Priorities.PreferredRepo); pref != "" && pref != "auto" {
		for i, c := range repoChips {
			if c.Repo == pref || c.Label == pref {
				if i > 0 {
					reordered := make([]views.InstallFilterChip, 0, len(repoChips))
					reordered = append(reordered, c)
					reordered = append(reordered, repoChips[:i]...)
					reordered = append(reordered, repoChips[i+1:]...)
					repoChips = reordered
				}
				break
			}
		}
	}
	chips = append(chips, repoChips...)
	// If launched with a backend filter spanning multiple repos (e.g. --pacman/--apt/--flatpak),
	// ensure a dedicated chip exists for that backend when needed.
	if src := strings.ToLower(strings.TrimSpace(m.opts.InitialSource)); src != "" {
		matched := false
		for _, c := range chips {
			if strings.EqualFold(c.Repo, src) || strings.EqualFold(c.Label, src) {
				matched = true
				break
			}
		}
		if !matched && isBackendSourceName(src) {
			chips = append(chips, views.InstallFilterChip{
				Label:   src,
				Backend: src,
			})
		}
	}
	m.installChips = chips
	m.installChipIdx = 0
	if hasPrev {
		for i, c := range chips {
			if c.Label == prevChip.Label && c.Repo == prevChip.Repo && c.Backend == prevChip.Backend &&
				c.OnlyIn == prevChip.OnlyIn && c.NotIn == prevChip.NotIn && c.OnlyUpd == prevChip.OnlyUpd {
				m.installChipIdx = i
				break
			}
		}
	}
	m.applyInitialSourceChip()
}

func isBackendSourceName(src string) bool {
	switch src {
	case "pacman", "aur", "flatpak", "snap", "apt", "dnf", "zypper", "apk":
		return true
	default:
		return false
	}
}

func (m *Model) applyInitialSourceChip() {
	if m.initSourceApplied || strings.TrimSpace(m.opts.InitialSource) == "" {
		return
	}
	src := strings.ToLower(strings.TrimSpace(m.opts.InitialSource))
	for i, c := range m.installChips {
		if strings.EqualFold(c.Label, src) || strings.EqualFold(c.Repo, src) || strings.EqualFold(c.Backend, src) {
			m.installChipIdx = i
			m.initSourceApplied = true
			return
		}
	}
	if isBackendSourceName(src) {
		m.installChips = append(m.installChips, views.InstallFilterChip{
			Label:   src,
			Backend: src,
		})
		m.installChipIdx = len(m.installChips) - 1
	}
}

func (m *Model) extraSourceChips(seen map[string]bool) []string {
	var out []string
	extraSeen := make(map[string]bool)
	for _, p := range m.available {
		if p.Key.Backend == "flatpak" || p.Key.Backend == "snap" {
			r := p.Key.Repo
			if r == "" {
				r = p.Key.Backend
			}
			if !seen[r] && !extraSeen[r] {
				extraSeen[r] = true
				out = append(out, r)
			}
		}
	}
	sort.Strings(out)
	return out
}

func (m *Model) hasAURChip() bool {
	if !m.caps.IsArchBased() {
		return false
	}
	if m.cfg.General.AURHelper != config.AUROff && (m.caps.HasParu || m.caps.HasYay || m.caps.HasPacman) {
		return true
	}
	for _, p := range m.available {
		if p.Key.Repo == "aur" || p.Key.Backend == "aur" {
			return true
		}
	}
	return false
}

func (m *Model) preferZeroPrio() bool {
	pref := strings.TrimSpace(m.cfg.Priorities.PreferredRepo)
	return pref != "" && pref != "auto"
}

func (m *Model) syncInstallOpts() search.FilterOptions {
	if m.installChipIdx < 0 || m.installChipIdx >= len(m.installChips) {
		return search.FilterOptions{PrioritizeZeroPrio: m.preferZeroPrio()}
	}
	c := m.installChips[m.installChipIdx]
	return search.FilterOptions{
		Repo:               c.Repo,
		Backend:            c.Backend,
		OnlyInstalled:      c.OnlyIn,
		OnlyNotInst:        c.NotIn,
		OnlyUpgradable:     c.OnlyUpd,
		PrioritizeZeroPrio: m.preferZeroPrio(),
	}
}

func (m *Model) syncRemoveOpts() search.FilterOptions {
	pref := m.preferZeroPrio()
	switch views.RemoveFilterKind(m.removeFilter) {
	case views.RemoveFilterAll:
		return search.FilterOptions{PrioritizeZeroPrio: pref}
	case views.RemoveFilterExplicit:
		return search.FilterOptions{OnlyExplicit: true, PrioritizeZeroPrio: pref}
	case views.RemoveFilterDeps:
		return search.FilterOptions{OnlyDeps: true, PrioritizeZeroPrio: pref}
	case views.RemoveFilterForeign:
		return search.FilterOptions{OnlyForeign: true, PrioritizeZeroPrio: pref}
	case views.RemoveFilterOrphans:
		// Orphan matching handled via synthetic filter in runRemoveSearch.
		return search.FilterOptions{PrioritizeZeroPrio: pref}
	default:
		return search.FilterOptions{PrioritizeZeroPrio: pref}
	}
}

func stripRepoScope(repo string) string {
	r := strings.TrimSpace(repo)
	for _, suf := range []string{" (user)", " (system)"} {
		r = strings.TrimSuffix(r, suf)
	}
	return r
}

func (m *Model) applyPreferredRepoPriority() {
	base := make(map[string]int, len(m.repos))
	for i, r := range m.repos {
		id := stripRepoScope(r.ID)
		base[r.ID] = i + 1
		if id != "" {
			if _, exists := base[id]; !exists {
				base[id] = i + 1
			}
		}
	}
	pref := stripRepoScope(m.cfg.Priorities.PreferredRepo)
	apply := func(list []backend.Package) []backend.Package {
		out := make([]backend.Package, len(list))
		copy(out, list)
		for i := range out {
			repo := stripRepoScope(out[i].Key.Repo)
			if pref != "" && !strings.EqualFold(pref, "auto") &&
				(strings.EqualFold(repo, pref) || strings.EqualFold(out[i].Key.Backend, pref)) {
				out[i].RepoPriority = 0
			} else if out[i].Key.Backend == "aur" || out[i].Key.Backend == "flatpak" || out[i].Key.Backend == "snap" {
				if out[i].RepoPriority < 900 {
					out[i].RepoPriority = 950
				}
			} else if len(base) > 0 {
				if p, ok := base[repo]; ok {
					out[i].RepoPriority = p
				} else {
					out[i].RepoPriority = 999
				}
			} else if pref != "" && !strings.EqualFold(pref, "auto") && out[i].RepoPriority == 0 {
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

func (m Model) searchInputWidth(w int) int {
	h := max(14, m.height)
	showTopChips := !(m.cfg.General.UIVariant == config.VariantWorkbench && w >= 115)
	compactChrome := m.cfg.General.UIVariant == config.VariantMinimal || m.cfg.General.UIVariant == config.VariantCompact
	if !compactChrome && h >= 22 {
		if showTopChips && w >= 112 {
			searchW := min(48, max(34, (w*36)/100))
			return max(16, searchW-8)
		}
		return max(16, w-10)
	}
	if showTopChips && w >= 100 {
		return max(16, min(38, w-62))
	}
	if !showTopChips {
		return max(16, min(48, w-14))
	}
	return max(16, w-14)
}

func (m *Model) syncInputWidths() {
	w := max(40, m.width)
	inW := m.searchInputWidth(w)
	m.installInput.SetWidth(inW)
	m.removeInput.SetWidth(inW)
	m.sudoInput.SetWidth(min(28, max(12, w-14)))
	m.confirm.ProtectedInput.SetWidth(min(14, max(8, w-24)))
}

func (m Model) chromeSpacingLines(h int) int {
	if h >= 28 && m.cfg.General.UIVariant != config.VariantCompact {
		return 1
	}
	return 0
}

func (m Model) bodyHeight(w, h int) int {
	_, _, headerLines, spacerLines, filterLines, _, _ := m.renderChromeTop(w, h)
	footerLines := 2
	return max(6, h-headerLines-spacerLines-filterLines-footerLines)
}

func (m Model) listHeight() int {
	w := max(40, m.width)
	h := max(14, m.height)
	bodyH := m.bodyHeight(w, h)
	var boxH int
	switch m.cfg.General.UIVariant {
	case config.VariantCompact:
		if m.showPreview && bodyH >= 12 {
			boxH = max(5, (bodyH*60)/100)
		} else {
			boxH = bodyH
		}
	case config.VariantMinimal:
		if w < 110 && w >= 80 && m.showPreview && bodyH >= 9 {
			topH := max(5, (bodyH*55)/100)
			if bodyH-topH < 4 {
				topH = bodyH - 4
			}
			boxH = topH
		} else {
			boxH = bodyH
		}
	case config.VariantWorkbench:
		if w >= 115 {
			boxH = bodyH
		} else {
			_, boxH = resolveModernSplit(w, bodyH, m.showPreview)
		}
	default: // Modern
		_, boxH = resolveModernSplit(w, bodyH, m.showPreview)
	}
	innerH := max(3, boxH-2)
	return max(3, innerH-views.ListHeaderRows(innerH))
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

func (m Model) cleanupScopeList() []string {
	if mp, ok := m.provider.(*backend.MultiProvider); ok {
		scopes := mp.CleanupSources(context.Background())
		if len(scopes) > 0 {
			return scopes
		}
	}
	if m.provider != nil && m.provider.ID() != "" && m.provider.ID() != "multi" {
		return []string{"all", m.provider.ID()}
	}
	return []string{"all"}
}

func (m Model) activeCleanupScope() string {
	if len(m.cleanupScopes) == 0 {
		return "all"
	}
	idx := m.cleanupScopeIdx
	if idx < 0 || idx >= len(m.cleanupScopes) {
		return "all"
	}
	return m.cleanupScopes[idx]
}

func (m Model) hasCleanupScope(id string) bool {
	for _, s := range m.cleanupScopes {
		if strings.EqualFold(s, id) {
			return true
		}
	}
	return false
}

func orphansForScope(pkgs []backend.Package, scope string) []string {
	sc := strings.ToLower(strings.TrimSpace(scope))
	var out []string
	for _, p := range pkgs {
		if !p.Orphan || p.Protected {
			continue
		}
		if sc != "" && sc != "all" && !strings.EqualFold(p.Key.Backend, sc) {
			continue
		}
		out = append(out, p.Key.Name)
	}
	return out
}

func countOrphansForScope(pkgs []backend.Package, scope string) int {
	return len(orphansForScope(pkgs, scope))
}

func primaryProviderID(provider backend.PackageProvider) string {
	if p, ok := provider.(interface{ PrimaryID() string }); ok {
		return p.PrimaryID()
	}
	if provider != nil && provider.ID() != "multi" {
		return provider.ID()
	}
	return ""
}

func nativeInstalledPackages(pkgs []backend.Package, provider backend.PackageProvider) []string {
	return backend.NativeInstalledNames(primaryProviderID(provider), pkgs)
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
