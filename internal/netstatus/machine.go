// Package netstatus implements the network connectivity state machine and animation timeline.
package netstatus

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"time"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/config"
)

const (
	// WidgetWidth is the fixed cell width of the network widget: "<dot> <28-cell text>".
	WidgetWidth = 30
	// TextWidth is the padded message width inside the widget.
	TextWidth = WidgetWidth - 2

	DegradedLatencyThreshold = 400 * time.Millisecond
	OfflineFailureThreshold  = 2

	FrameInterval = 66 * time.Millisecond // ~15 fps

	PulsePeriodHealthy = 1600 * time.Millisecond
	PulsePeriodOffline = 2400 * time.Millisecond
	PulseDepthHealthy  = 0.40
	PulseDepthOffline  = 0.22

	RollInterval      = 2000 * time.Millisecond
	RollFrameDuration = 70 * time.Millisecond

	GlitchMinInterval        = 1800 * time.Millisecond
	GlitchMaxInterval        = 5000 * time.Millisecond
	GlitchDoubleHitDelay     = 260 * time.Millisecond
	GlitchDoubleHitChance    = 0.30
	GlitchCoincideRollChance = 0.40
)

// State represents the macro reachability state derived from TCP probes.
type State uint8

const (
	StateChecking State = iota
	StateOnline
	StateDegraded
	StateOffline
)

// String returns the canonical state identifier.
func (s State) String() string {
	switch s {
	case StateChecking:
		return "checking"
	case StateOnline:
		return "online"
	case StateDegraded:
		return "degraded"
	case StateOffline:
		return "offline"
	default:
		return "unknown"
	}
}

// TextTone controls text color emphasis during normal, post-transition, and dimmed animation frames.
type TextTone uint8

const (
	ToneSecondary TextTone = iota
	TonePrimary
	ToneDim
)

// RollPhase identifies vertical slot-reel transition progress.
type RollPhase uint8

const (
	RollIdle RollPhase = iota
	RollStageOut
	RollSettle
)

// GlitchColor selects the temporary foreground override during a glitch frame.
type GlitchColor uint8

const (
	GlitchColorNone GlitchColor = iota
	GlitchColorDanger
	GlitchColorAccent
)

// Snapshot is the immutable render frame produced by Machine.Snapshot(now).
// Comparing consecutive Snapshots allows callers to skip redundant redraws when nothing changed.
type Snapshot struct {
	Enabled  bool
	Animated bool
	Style    config.NetworkStyle
	State    State

	// Quantized pulse blend in [0, 100] percent (0 = full state color, 40 = ~40% toward header bg).
	PulsePercent int

	// Text content (already uppercased, single-spaced, and padded to TextWidth).
	Row0Text    string
	Row0Tone    TextTone
	Row1Text    string // populated only during RollStageOut; renderer decides if Row 1 is free
	Row1Tone    TextTone
	RollPhase   RollPhase
	GlitchShift int // -1, 0, or +1 cell whole-widget offset
	GlitchColor GlitchColor
	GlitchDim   bool
}

// Options configures a Machine instance.
type Options struct {
	Enabled       bool
	Animated      bool
	Style         config.NetworkStyle
	Host          string
	ProbeInterval time.Duration
	Rand          *rand.Rand
}

// Machine drives network reachability state transitions, message rotation, pulse, roll, and glitch animations.
type Machine struct {
	opts Options

	state               State
	consecutiveFailures int
	lastLatency         time.Duration
	targetHost          string

	startedAt      time.Time
	lastStepAt     time.Time
	stateChangedAt time.Time
	nextProbeAt    time.Time

	msgIdx           int
	primaryUntilRoll bool

	rollPhase    RollPhase
	rollOldText  string
	rollNewText  string
	rollStageEnd time.Time
	rollTotalEnd time.Time
	nextRollAt   time.Time

	glitchActive      bool
	glitchShift       int
	glitchColor       GlitchColor
	glitchEnd         time.Time
	nextGlitchAt      time.Time
	glitchDoubleDue   bool
	glitchInitialized bool

	rng          *rand.Rand
	lastSnapshot Snapshot
	hasSnapshot  bool
}

// NewMachine initializes a Machine starting in StateChecking.
func NewMachine(now time.Time, opts Options) *Machine {
	if opts.ProbeInterval <= 0 {
		opts.ProbeInterval = 5 * time.Second
	}
	if opts.Style == "" {
		opts.Style = config.NetworkStyleReel
	}
	rng := opts.Rand
	if rng == nil {
		rng = rand.New(rand.NewSource(now.UnixNano()))
	}
	host := formatHostForBudget(opts.Host)
	if host == "" {
		host = formatHostForBudget("ARCHLINUX.ORG")
	}

	m := &Machine{
		opts:           opts,
		state:          StateChecking,
		targetHost:     host,
		startedAt:      now,
		lastStepAt:     now,
		stateChangedAt: now,
		nextProbeAt:    now.Add(opts.ProbeInterval),
		nextRollAt:     now.Add(RollInterval),
		rng:            rng,
	}
	if m.canGlitch() {
		m.scheduleNextGlitch(now, false)
	}
	return m
}

// Configure updates runtime options cleanly without losing probe history.
func (m *Machine) Configure(now time.Time, enabled, animated bool, style config.NetworkStyle, host string, interval time.Duration) {
	if style == "" {
		style = config.NetworkStyleReel
	}
	if interval <= 0 {
		interval = 5 * time.Second
	}
	wasGlitch := m.canGlitch()
	m.opts.Enabled = enabled
	m.opts.Animated = animated
	m.opts.Style = style
	m.opts.ProbeInterval = interval
	if h := formatHostForBudget(host); h != "" {
		m.targetHost = h
	}
	if !m.canAnimate() {
		m.rollPhase = RollIdle
		m.glitchActive = false
		m.glitchDoubleDue = false
	} else if !wasGlitch && m.canGlitch() {
		m.scheduleNextGlitch(now, m.state == StateOffline)
	}
}

// SetHost updates the displayed probe hostname (uppercased and budgeted).
func (m *Machine) SetHost(host string) {
	if h := formatHostForBudget(host); h != "" {
		m.targetHost = h
	}
}

// ApplyProbe ingests one completed TCP probe result cleanly with anti-flap semantics.
func (m *Machine) ApplyProbe(now time.Time, res backend.ProbeResult) bool {
	if res.Target.DisplayHost != "" {
		m.targetHost = formatHostForBudget(res.Target.DisplayHost)
	}
	m.nextProbeAt = now.Add(m.opts.ProbeInterval)

	prevState := m.state
	if res.Err == nil {
		m.consecutiveFailures = 0
		m.lastLatency = res.Latency
		next := StateOnline
		if res.Latency > DegradedLatencyThreshold {
			next = StateDegraded
		}
		if next != prevState {
			m.transitionTo(now, next)
		}
	} else {
		m.consecutiveFailures++
		if m.consecutiveFailures >= OfflineFailureThreshold && m.state != StateOffline {
			m.transitionTo(now, StateOffline)
		}
	}

	snap := m.computeSnapshot(now)
	changed := !m.hasSnapshot || snap != m.lastSnapshot
	m.lastSnapshot = snap
	m.hasSnapshot = true
	return changed || prevState != m.state
}

func (m *Machine) transitionTo(now time.Time, next State) {
	m.state = next
	m.msgIdx = 0
	m.primaryUntilRoll = true
	m.stateChangedAt = now
	m.rollPhase = RollIdle
	m.rollOldText = ""
	m.rollNewText = ""
	m.nextRollAt = now.Add(RollInterval)
	if m.canGlitch() {
		m.scheduleNextGlitch(now, next == StateOffline)
	}
}

// Step advances timers/animations up to now and reports whether visible output changed.
func (m *Machine) Step(now time.Time) bool {
	m.lastStepAt = now
	animated := m.canAnimate()

	if !animated {
		if m.primaryUntilRoll && !now.Before(m.stateChangedAt.Add(RollInterval)) {
			m.primaryUntilRoll = false
		}
	} else {
		// Advance active roll phases.
		switch m.rollPhase {
		case RollStageOut:
			if !now.Before(m.rollStageEnd) {
				m.commitRollMessage()
				if !now.Before(m.rollTotalEnd) {
					m.rollPhase = RollIdle
				} else {
					m.rollPhase = RollSettle
				}
			}
		case RollSettle:
			if !now.Before(m.rollTotalEnd) {
				m.rollPhase = RollIdle
			}
		}

		// Start next vertical roll if dwell interval elapsed.
		if m.rollPhase == RollIdle && !now.Before(m.nextRollAt) {
			msgs := m.messages(now)
			if len(msgs) > 1 {
				oldIdx := m.msgIdx % len(msgs)
				m.rollOldText = msgs[oldIdx]
				nextIdx := (oldIdx + 1) % len(msgs)
				m.rollNewText = msgs[nextIdx]
				m.rollPhase = RollStageOut
				m.rollStageEnd = now.Add(RollFrameDuration)
				m.rollTotalEnd = now.Add(2 * RollFrameDuration)
				m.nextRollAt = now.Add(RollInterval)
			} else {
				m.nextRollAt = now.Add(RollInterval)
			}
		}

		// Advance glitch timeline if enabled by style.
		if m.canGlitch() {
			if m.glitchActive && !now.Before(m.glitchEnd) {
				m.glitchActive = false
				m.glitchShift = 0
				m.glitchColor = GlitchColorNone
				if !m.glitchInitialized || m.nextGlitchAt.Before(now) {
					m.scheduleNextGlitch(now, m.state == StateOffline)
				}
			}
			if !m.glitchActive && m.glitchInitialized && !now.Before(m.nextGlitchAt) {
				m.triggerGlitch(now)
			}
		} else {
			m.glitchActive = false
			m.glitchShift = 0
			m.glitchColor = GlitchColorNone
		}
	}

	snap := m.computeSnapshot(now)
	changed := !m.hasSnapshot || snap != m.lastSnapshot
	m.lastSnapshot = snap
	m.hasSnapshot = true
	return changed
}

func (m *Machine) commitRollMessage() {
	n := len(m.rawMessageKinds())
	if n > 0 {
		m.msgIdx = (m.msgIdx + 1) % n
	}
	m.primaryUntilRoll = false
}

func (m *Machine) triggerGlitch(now time.Time) {
	m.glitchActive = true
	if m.rng.Intn(2) == 0 {
		m.glitchShift = -1
	} else {
		m.glitchShift = 1
	}
	if m.opts.Style == config.NetworkStyleTelemetry && m.state != StateOffline {
		m.glitchColor = GlitchColorAccent
	} else if m.rng.Intn(2) == 0 {
		m.glitchColor = GlitchColorDanger
	} else {
		m.glitchColor = GlitchColorAccent
	}
	dur := FrameInterval
	if m.rng.Intn(2) == 1 {
		dur = 100 * time.Millisecond // 1 to 2 frames (60..100ms)
	}
	m.glitchEnd = now.Add(dur)

	if !m.glitchDoubleDue && m.rng.Float64() < GlitchDoubleHitChance {
		m.glitchDoubleDue = true
		m.nextGlitchAt = now.Add(GlitchDoubleHitDelay)
	} else {
		m.glitchDoubleDue = false
		m.scheduleNextGlitch(m.glitchEnd, m.state == StateOffline)
	}
}

func (m *Machine) scheduleNextGlitch(now time.Time, offline bool) {
	minIv, maxIv := GlitchMinInterval, GlitchMaxInterval
	if offline {
		minIv /= 2
		maxIv /= 2
	}
	span := maxIv - minIv
	d := minIv + time.Duration(m.rng.Int63n(int64(span)+1))
	candidate := now.Add(d)

	// 40% chance of coinciding with an upcoming roll transition inside [minIv, maxIv].
	if m.rng.Float64() < GlitchCoincideRollChance {
		rollT := m.nextRollAt
		for rollT.Before(now.Add(minIv)) {
			rollT = rollT.Add(RollInterval)
		}
		if !rollT.After(now.Add(maxIv)) {
			candidate = rollT
		}
	}

	m.nextGlitchAt = candidate
	m.glitchInitialized = true
}

// Snapshot returns the current render Snapshot at now.
func (m *Machine) Snapshot(now time.Time) Snapshot {
	snap := m.computeSnapshot(now)
	m.lastSnapshot = snap
	m.hasSnapshot = true
	return snap
}

func (m *Machine) computeSnapshot(now time.Time) Snapshot {
	if !m.opts.Enabled {
		return Snapshot{Enabled: false}
	}

	animated := m.canAnimate()
	msgs := m.messages(now)
	idx := 0
	if len(msgs) > 0 && animated {
		idx = m.msgIdx % len(msgs)
	}
	curText := ""
	if len(msgs) > 0 {
		curText = msgs[idx]
	}

	tone := ToneSecondary
	if m.primaryUntilRoll {
		tone = TonePrimary
	}

	snap := Snapshot{
		Enabled:  true,
		Animated: animated,
		Style:    m.opts.Style,
		State:    m.state,
		Row0Text: padText(curText),
		Row0Tone: tone,
	}

	if !animated {
		// Static mode shows only current primary state headline ("NET ONLINE", etc.).
		if len(msgs) > 0 {
			snap.Row0Text = padText(msgs[0])
		}
		snap.PulsePercent = 0
		return snap
	}

	// Smooth cosine dot pulse: 1.6s period & 40% max blend (offline: 2.4s & shallower 22%).
	period := PulsePeriodHealthy
	depth := PulseDepthHealthy
	if m.state == StateOffline {
		period = PulsePeriodOffline
		depth = PulseDepthOffline
	}
	elapsed := now.Sub(m.startedAt)
	if elapsed < 0 {
		elapsed = 0
	}
	phase := 2 * math.Pi * float64(elapsed%period) / float64(period)
	wave := 0.5 * (1 - math.Cos(phase))
	// Quantize to ~25 smooth levels so redundant micro-deltas never force unneeded redraws.
	rawPct := depth * wave * 100
	quant := int(math.Round(rawPct/4.0)) * 4
	if quant > int(depth*100) {
		quant = int(depth * 100)
	}
	snap.PulsePercent = quant

	switch m.rollPhase {
	case RollStageOut:
		snap.RollPhase = RollStageOut
		snap.Row0Text = padText(m.rollOldText)
		snap.Row0Tone = ToneDim
		snap.Row1Text = padText(m.rollNewText)
		snap.Row1Tone = ToneDim
	case RollSettle:
		snap.RollPhase = RollSettle
		snap.Row0Text = padText(m.rollNewText)
		snap.Row0Tone = ToneSecondary
	}

	if m.glitchActive {
		snap.GlitchShift = m.glitchShift
		snap.GlitchColor = m.glitchColor
		snap.GlitchDim = true
	}

	return snap
}

// NextTickDelay returns the exact delay before the next animation/message timer should fire.
// Returns (0, false) when nothing needs periodic wakeups.
func (m *Machine) NextTickDelay(now time.Time) (time.Duration, bool) {
	if !m.opts.Enabled {
		return 0, false
	}
	if m.canAnimate() {
		return FrameInterval, true
	}
	// Static mode only wakes once to drop state-change primary highlight back to secondary text.
	if m.primaryUntilRoll {
		rem := m.stateChangedAt.Add(RollInterval).Sub(now)
		if rem <= 0 {
			return 10 * time.Millisecond, true
		}
		return rem, true
	}
	return 0, false
}

func (m *Machine) canAnimate() bool {
	return m.opts.Enabled && m.opts.Animated && m.opts.Style != config.NetworkStyleStatic
}

func (m *Machine) canGlitch() bool {
	return m.canAnimate() && (m.opts.Style == config.NetworkStyleReel || m.opts.Style == config.NetworkStyleTelemetry)
}

func (m *Machine) rawMessageKinds() []string {
	switch m.state {
	case StateChecking:
		return []string{"checking"}
	case StateOnline, StateDegraded, StateOffline:
		return []string{"state", "metric", "host"}
	default:
		return []string{"checking"}
	}
}

func (m *Machine) messages(now time.Time) []string {
	host := m.targetHost
	if host == "" {
		host = "ARCHLINUX.ORG"
	}
	ms := int(m.lastLatency.Round(time.Millisecond).Milliseconds())
	if ms < 0 {
		ms = 0
	}
	switch m.state {
	case StateChecking:
		return []string{formatMsg("NET CHECKING")}
	case StateOnline:
		if m.opts.Style == config.NetworkStyleTelemetry {
			return []string{
				formatMsg(fmt.Sprintf("%s %dMS", host, ms)),
				formatMsg("NET ONLINE"),
				formatMsg(fmt.Sprintf("%s OK", host)),
			}
		}
		return []string{
			formatMsg("NET ONLINE"),
			formatMsg(fmt.Sprintf("LATENCY %dMS", ms)),
			formatMsg(fmt.Sprintf("%s OK", host)),
		}
	case StateDegraded:
		if m.opts.Style == config.NetworkStyleTelemetry {
			return []string{
				formatMsg(fmt.Sprintf("%s %dMS SLOW", host, ms)),
				formatMsg("NET DEGRADED"),
				formatMsg(fmt.Sprintf("LATENCY %dMS", ms)),
			}
		}
		return []string{
			formatMsg("NET DEGRADED"),
			formatMsg(fmt.Sprintf("LATENCY %dMS", ms)),
			formatMsg(fmt.Sprintf("%s SLOW", host)),
		}
	case StateOffline:
		remSecs := 0
		if rem := m.nextProbeAt.Sub(now); rem > 0 {
			remSecs = int(math.Ceil(rem.Seconds()))
		}
		return []string{
			formatMsg("NET OFFLINE"),
			formatMsg(fmt.Sprintf("NO ROUTE TO %s", host)),
			formatMsg(fmt.Sprintf("RETRY IN %dS", remSecs)),
		}
	default:
		return []string{formatMsg("NET CHECKING")}
	}
}

func formatMsg(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	fields := strings.Fields(s)
	return strings.Join(fields, " ")
}

func padText(s string) string {
	s = formatMsg(s)
	if len(s) > TextWidth {
		s = strings.TrimSpace(s[:TextWidth])
	}
	if len(s) < TextWidth {
		return s + strings.Repeat(" ", TextWidth-len(s))
	}
	return s
}

func formatHostForBudget(host string) string {
	h := strings.ToUpper(strings.TrimSpace(host))
	h = strings.TrimPrefix(h, "HTTPS://")
	h = strings.TrimPrefix(h, "HTTP://")
	if idx := strings.IndexByte(h, '/'); idx >= 0 {
		h = h[:idx]
	}
	if idx := strings.LastIndexByte(h, ':'); idx > 0 && !strings.Contains(h, "]") {
		h = h[:idx]
	}
	h = strings.Trim(h, "[] ")
	if h == "" {
		return ""
	}
	// Max host length inside "NO ROUTE TO {host}" (12 + host <= TextWidth=28 => 16 chars).
	const maxHost = TextWidth - len("NO ROUTE TO ")
	if len(h) <= maxHost {
		return h
	}
	// Preserve recognizable start and TLD suffix inside the 16-char cap.
	return h[:7] + ".." + h[len(h)-(maxHost-9):]
}
