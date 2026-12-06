package app

import (
	"context"
	"image/color"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/netstatus"
	"github.com/white-wolf-err/rig/internal/ui/components"
)

type netProbeDoneMsg struct {
	seq uint64
	res backend.ProbeResult
}

type netProbeScheduleMsg struct {
	seq uint64
}

type netAnimTickMsg struct {
	seq uint64
}

type bodyRenderKey struct {
	uiGen     uint64
	w, h      int
	tab       components.TabID
	cur0      int
	off0      int
	cur1      int
	off1      int
	cur2      int
	off2      int
	cur3      int
	off3      int
	qLen      int
	sysUp     bool
	q0        string
	q1        string
	c0        int
	c1        int
	s0        bool
	s1        bool
	variant   config.UIVariant
	themeMode config.ThemeMode
	iconMode  config.IconMode
	isDark    bool
	preview   bool
	detScroll int
	statusMsg string
	syncing   bool
}

type netRuntime struct {
	mu       sync.Mutex
	ctx      context.Context
	cancel   context.CancelFunc
	machine  *netstatus.Machine
	prober   backend.NetProber
	probeSeq uint64
	animSeq  uint64

	trueColor  bool
	termColors components.HeaderTerminalColors

	cachedKey  bodyRenderKey
	cachedOk   bool
	cachedFilt string
	cachedBody string
	cachedFoot string
	cachedPack int
}

func detectInitialTrueColor(opts Options) bool {
	if opts.TermProfile != 0 {
		return opts.TermProfile == colorprofile.TrueColor
	}
	return colorprofile.Env(os.Environ()) == colorprofile.TrueColor
}

func (m *Model) initNetwork() {
	ctx, cancel := context.WithCancel(context.Background())
	prober := m.opts.NetProber
	hostDisplay := "ARCHLINUX.ORG"
	if prober == nil && !m.opts.DisableNetProbe {
		target := backend.ResolveProbeTarget(m.caps, m.cfg.Network.Host)
		timeout := time.Duration(m.cfg.Network.TimeoutMs) * time.Millisecond
		prober = backend.NewTCPProber(target, timeout)
		hostDisplay = target.DisplayHost
	} else if prober != nil {
		hostDisplay = prober.Target().DisplayHost
	} else if h := strings.TrimSpace(m.cfg.Network.Host); h != "" {
		if t, ok := backend.NormalizeProbeTarget(h, "config"); ok {
			hostDisplay = t.DisplayHost
		}
	}

	tc := detectInitialTrueColor(m.opts)
	rt := &netRuntime{
		ctx:       ctx,
		cancel:    cancel,
		prober:    prober,
		trueColor: tc,
		termColors: components.HeaderTerminalColors{
			TrueColor: tc,
		},
	}
	m.net = rt
	interval := time.Duration(m.cfg.Network.IntervalMs) * time.Millisecond
	rt.machine = netstatus.NewMachine(time.Now(), netstatus.Options{
		Enabled:       m.cfg.Network.Enabled,
		Animated:      m.isNetAnimated(),
		Style:         m.cfg.Network.Style,
		Host:          hostDisplay,
		ProbeInterval: interval,
		Rand:          rand.New(rand.NewSource(time.Now().UnixNano())),
	})
}

func (m Model) isNetAnimated() bool {
	if !m.cfg.Network.Enabled || !m.cfg.Network.Animation || m.cfg.Network.Style == config.NetworkStyleStatic {
		return false
	}
	if os.Getenv("NO_COLOR") != "" || m.cfg.General.ThemeMode == config.ThemeMono || m.theme.Mono {
		return false
	}
	if strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return false
	}
	if m.cfg.Network.RespectExecMode && !m.isInteractiveDefault() {
		return false
	}
	if m.opts.ForceNetAnim != nil {
		return *m.opts.ForceNetAnim
	}
	if m.net == nil {
		return false
	}
	return m.net.trueColor
}

func (m *Model) reconfigureNetwork() tea.Cmd {
	if m.net == nil {
		m.initNetwork()
	}
	now := time.Now()
	host := m.cfg.Network.Host
	if m.opts.NetProber == nil && !m.opts.DisableNetProbe {
		target := backend.ResolveProbeTarget(m.caps, host)
		timeout := time.Duration(m.cfg.Network.TimeoutMs) * time.Millisecond
		m.net.prober = backend.NewTCPProber(target, timeout)
		host = target.DisplayHost
	} else if m.net.prober != nil {
		host = m.net.prober.Target().DisplayHost
	}
	interval := time.Duration(m.cfg.Network.IntervalMs) * time.Millisecond
	m.net.termColors.TrueColor = m.net.trueColor && os.Getenv("NO_COLOR") == "" && !m.theme.Mono
	m.net.machine.Configure(now, m.cfg.Network.Enabled, m.isNetAnimated(), m.cfg.Network.Style, host, interval)
	m.net.animSeq++
	if !m.cfg.Network.Enabled {
		return nil
	}
	var cmds []tea.Cmd
	if cmd := m.scheduleNextNetTickCmd(now); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if m.net.prober != nil {
		m.net.probeSeq++
		cmds = append(cmds, m.runNetProbeCmd(m.net.probeSeq))
	}
	return tea.Batch(cmds...)
}

func (m Model) startNetworkCmds() tea.Cmd {
	if m.net == nil || !m.cfg.Network.Enabled {
		return nil
	}
	var cmds []tea.Cmd
	if m.opts.LiveTerminal && m.net.trueColor && os.Getenv("NO_COLOR") == "" && !m.theme.Mono {
		// Query ANSI palette colors 1 (red), 2 (green), 3 (yellow), 4 (blue), 6 (cyan)
		// so truecolor dot pulsing matches the user's exact terminal theme with zero hardcoded hex.
		cmds = append(cmds, tea.Raw("\x1b]4;1;?\x07\x1b]4;2;?\x07\x1b]4;3;?\x07\x1b]4;4;?\x07\x1b]4;6;?\x07"))
	}
	if m.net.prober != nil {
		cmds = append(cmds, m.runNetProbeCmd(m.net.probeSeq))
	}
	if cmd := m.scheduleNextNetTickCmd(time.Now()); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

func (m Model) runNetProbeCmd(seq uint64) tea.Cmd {
	if m.net == nil || m.net.prober == nil || !m.cfg.Network.Enabled {
		return nil
	}
	ctx := m.net.ctx
	prober := m.net.prober
	return func() tea.Msg {
		res := prober.Probe(ctx)
		if ctx.Err() != nil {
			return nil
		}
		return netProbeDoneMsg{seq: seq, res: res}
	}
}

func (m Model) scheduleNextProbeCmd(seq uint64) tea.Cmd {
	if m.net == nil || m.net.prober == nil || !m.cfg.Network.Enabled {
		return nil
	}
	ctx := m.net.ctx
	iv := time.Duration(m.cfg.Network.IntervalMs) * time.Millisecond
	if iv <= 0 {
		iv = 5 * time.Second
	}
	return tea.Tick(iv, func(time.Time) tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		return netProbeScheduleMsg{seq: seq}
	})
}

func (m Model) scheduleNextNetTickCmd(now time.Time) tea.Cmd {
	if m.net == nil || m.net.machine == nil || !m.cfg.Network.Enabled {
		return nil
	}
	if m.modal == ModalInteractivePTY {
		return nil
	}
	delay, ok := m.net.machine.NextTickDelay(now)
	if !ok {
		return nil
	}
	ctx := m.net.ctx
	seq := m.net.animSeq
	return tea.Tick(delay, func(time.Time) tea.Msg {
		if ctx.Err() != nil {
			return nil
		}
		return netAnimTickMsg{seq: seq}
	})
}

func (m *Model) stopNetwork() {
	if m.net == nil {
		return
	}
	m.net.probeSeq++
	m.net.animSeq++
	if m.net.cancel != nil {
		m.net.cancel()
	}
}

func (m Model) currentNetSnapshot() (netstatus.Snapshot, components.HeaderTerminalColors) {
	if m.net == nil || m.net.machine == nil || !m.cfg.Network.Enabled {
		return netstatus.Snapshot{Enabled: false}, components.HeaderTerminalColors{}
	}
	return m.net.machine.Snapshot(time.Now()), m.net.termColors
}

func (m Model) bodyCacheKey(w, h int) bodyRenderKey {
	return bodyRenderKey{
		uiGen:     m.uiGen,
		w:         w,
		h:         h,
		tab:       m.activeTab,
		cur0:      m.installCursor,
		off0:      m.installOffset,
		cur1:      m.removeCursor,
		off1:      m.removeOffset,
		cur2:      m.updatesCursor,
		off2:      m.updatesOffset,
		cur3:      m.reposCursor,
		off3:      m.reposOffset,
		qLen:      len(m.queue),
		sysUp:     m.sysUpgrade,
		q0:        m.installInput.Value(),
		q1:        m.removeInput.Value(),
		c0:        m.installChipIdx,
		c1:        m.removeFilter,
		s0:        m.installSearch,
		s1:        m.removeSearch,
		variant:   m.cfg.General.UIVariant,
		themeMode: m.cfg.General.ThemeMode,
		iconMode:  m.cfg.General.IconMode,
		isDark:    m.isDark,
		preview:   m.showPreview,
		detScroll: m.detailScroll,
		statusMsg: m.statusMsg,
		syncing:   m.syncing,
	}
}

func (m *Model) applyOSC4PaletteReply(seq string) {
	idx, col, ok := parseOSC4Reply(seq)
	if !ok || m.net == nil {
		return
	}
	switch idx {
	case 1:
		m.net.termColors.Red = col
	case 2:
		m.net.termColors.Green = col
	case 3:
		m.net.termColors.Yellow = col
	case 4:
		if m.net.termColors.Accent == nil {
			m.net.termColors.Accent = col
		}
	case 6:
		m.net.termColors.Accent = col
	}
}

// parseOSC4Reply extracts (paletteIndex, color) from terminal OSC 4 replies such as "\x1b]4;2;rgb:a6a6/e3e3/a1a1\x07".
func parseOSC4Reply(raw string) (int, color.Color, bool) {
	s := strings.TrimPrefix(raw, "\x1b]")
	s = strings.TrimPrefix(s, "\x9d")
	s = strings.TrimSuffix(s, "\x07")
	s = strings.TrimSuffix(s, "\x1b\\")
	if !strings.HasPrefix(s, "4;") {
		return 0, nil, false
	}
	rest := s[2:]
	semi := strings.IndexByte(rest, ';')
	if semi <= 0 {
		return 0, nil, false
	}
	idx, err := strconv.Atoi(rest[:semi])
	if err != nil {
		return 0, nil, false
	}
	col := ansi.XParseColor(strings.TrimSpace(rest[semi+1:]))
	if col == nil {
		return 0, nil, false
	}
	return idx, col, true
}
