package netstatus

import (
	"errors"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/config"
)

func TestMachineAntiFlapOfflineAndLatencyStates(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	m := NewMachine(t0, Options{
		Enabled:       true,
		Animated:      true,
		Style:         config.NetworkStyleReel,
		Host:          "pkgs.omarchy.org",
		ProbeInterval: 5 * time.Second,
		Rand:          rand.New(rand.NewSource(42)),
	})

	if snap := m.Snapshot(t0); snap.State != StateChecking {
		t.Fatalf("initial state = %s, want checking", snap.State)
	}

	// Online probe (<400ms) -> online + primary text for one cycle.
	m.ApplyProbe(t0.Add(100*time.Millisecond), backend.ProbeResult{
		Target:  backend.NetProbeTarget{DisplayHost: "pkgs.omarchy.org"},
		Latency: 45 * time.Millisecond,
	})
	snap := m.Snapshot(t0.Add(100 * time.Millisecond))
	if snap.State != StateOnline || snap.Row0Tone != TonePrimary || !strings.HasPrefix(snap.Row0Text, "NET ONLINE") {
		t.Fatalf("after fast probe: %+v", snap)
	}
	if len(snap.Row0Text) != TextWidth {
		t.Fatalf("Row0Text len = %d, want %d", len(snap.Row0Text), TextWidth)
	}

	// Single probe failure must NOT transition to offline (avoids flapping).
	m.ApplyProbe(t0.Add(5100*time.Millisecond), backend.ProbeResult{
		Target: backend.NetProbeTarget{DisplayHost: "pkgs.omarchy.org"},
		Err:    errors.New("i/o timeout"),
	})
	if got := m.Snapshot(t0.Add(5100 * time.Millisecond)).State; got != StateOnline {
		t.Fatalf("single failure flapped state to %s, want online", got)
	}

	// Second consecutive failure -> transitions to offline with primary highlight.
	tFail := t0.Add(10100 * time.Millisecond)
	m.ApplyProbe(tFail, backend.ProbeResult{
		Target: backend.NetProbeTarget{DisplayHost: "pkgs.omarchy.org"},
		Err:    errors.New("no route to host"),
	})
	snapOff := m.Snapshot(tFail)
	if snapOff.State != StateOffline || snapOff.Row0Tone != TonePrimary || !strings.HasPrefix(snapOff.Row0Text, "NET OFFLINE") {
		t.Fatalf("after 2 failures: %+v", snapOff)
	}

	// High latency recovery (>400ms) -> degraded and clears failure count.
	tDeg := t0.Add(15100 * time.Millisecond)
	m.ApplyProbe(tDeg, backend.ProbeResult{
		Target:  backend.NetProbeTarget{DisplayHost: "pkgs.omarchy.org"},
		Latency: 520 * time.Millisecond,
	})
	snapDeg := m.Snapshot(tDeg)
	if snapDeg.State != StateDegraded || !strings.HasPrefix(snapDeg.Row0Text, "NET DEGRADED") {
		t.Fatalf("expected degraded on 520ms latency: %+v", snapDeg)
	}
}

func TestMachineVerticalRollAndMessageOrder(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	m := NewMachine(t0, Options{
		Enabled:       true,
		Animated:      true,
		Style:         config.NetworkStyleMinimal, // isolate roll without random glitch
		Host:          "pkgs.omarchy.org",
		ProbeInterval: 5 * time.Second,
		Rand:          rand.New(rand.NewSource(1)),
	})
	m.ApplyProbe(t0, backend.ProbeResult{
		Target:  backend.NetProbeTarget{DisplayHost: "pkgs.omarchy.org"},
		Latency: 37 * time.Millisecond,
	})

	// Dwell message 0: NET ONLINE with TonePrimary.
	s0 := m.Snapshot(t0.Add(500 * time.Millisecond))
	if !strings.HasPrefix(s0.Row0Text, "NET ONLINE") || s0.Row0Tone != TonePrimary {
		t.Fatalf("unexpected msg 0: %+v", s0)
	}

	// Trigger roll at +2s -> RollStageOut (Row0 old dimmed, Row1 new dimmed).
	tRoll := t0.Add(2000 * time.Millisecond)
	if !m.Step(tRoll) {
		t.Fatalf("expected roll start to dirty snapshot")
	}
	s1 := m.Snapshot(tRoll)
	if s1.RollPhase != RollStageOut || s1.Row0Tone != ToneDim || s1.Row1Tone != ToneDim {
		t.Fatalf("expected RollStageOut dimmed on both rows: %+v", s1)
	}
	if !strings.HasPrefix(s1.Row0Text, "NET ONLINE") || !strings.HasPrefix(s1.Row1Text, "LATENCY 37MS") {
		t.Fatalf("unexpected roll staging texts: row0=%q row1=%q", s1.Row0Text, s1.Row1Text)
	}

	// Frame 2 (+70ms) -> RollSettle: Row0 updated to LATENCY 37MS (ToneSecondary), Row1 cleared.
	tF2 := tRoll.Add(75 * time.Millisecond)
	m.Step(tF2)
	s2 := m.Snapshot(tF2)
	if s2.RollPhase != RollSettle || s2.Row0Tone != ToneSecondary || !strings.HasPrefix(s2.Row0Text, "LATENCY 37MS") || s2.Row1Text != "" {
		t.Fatalf("unexpected RollSettle state: %+v", s2)
	}

	// Settled (+150ms) -> RollIdle, normal secondary text.
	m.Step(tRoll.Add(150 * time.Millisecond))
	s3 := m.Snapshot(tRoll.Add(150 * time.Millisecond))
	if s3.RollPhase != RollIdle || !strings.HasPrefix(s3.Row0Text, "LATENCY 37MS") {
		t.Fatalf("unexpected post-roll state: %+v", s3)
	}

	// Roll again (+4s) -> PKGS.OMARCHY.ORG OK.
	m.Step(tRoll.Add(2000 * time.Millisecond))
	m.Step(tRoll.Add(2150 * time.Millisecond))
	s4 := m.Snapshot(tRoll.Add(2150 * time.Millisecond))
	if !strings.HasPrefix(s4.Row0Text, "PKGS.OMARCHY.ORG OK") {
		t.Fatalf("expected host OK message on 3rd cycle, got %q", s4.Row0Text)
	}
}

func TestMachineOfflineCountdownAndStaticTimer(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	// First verify offline live countdown messages in animated mode.
	m := NewMachine(t0, Options{
		Enabled:       true,
		Animated:      true,
		Style:         config.NetworkStyleMinimal,
		Host:          "stable-mirror.omarchy.org", // >16 chars tests host budget
		ProbeInterval: 5 * time.Second,
		Rand:          rand.New(rand.NewSource(7)),
	})
	m.ApplyProbe(t0, backend.ProbeResult{Err: errors.New("down 1")})
	m.ApplyProbe(t0, backend.ProbeResult{Err: errors.New("down 2")})

	// Roll twice cleanly (2s -> NO ROUTE TO ..., 4s -> RETRY IN 1S).
	m.Step(t0.Add(2000 * time.Millisecond))
	m.Step(t0.Add(2150 * time.Millisecond))
	sRoute := m.Snapshot(t0.Add(2150 * time.Millisecond))
	if !strings.HasPrefix(sRoute.Row0Text, "NO ROUTE TO ") || len(sRoute.Row0Text) != TextWidth {
		t.Fatalf("unexpected NO ROUTE message (len=%d): %q", len(sRoute.Row0Text), sRoute.Row0Text)
	}

	m.Step(t0.Add(4000 * time.Millisecond))
	m.Step(t0.Add(4150 * time.Millisecond))
	sRetry := m.Snapshot(t0.Add(4150 * time.Millisecond))
	if !strings.HasPrefix(sRetry.Row0Text, "RETRY IN 1S") {
		t.Fatalf("expected RETRY IN 1S, got %q", sRetry.Row0Text)
	}

	// Verify static mode does not run a 15fps loop once state highlight expires.
	stat := NewMachine(t0, Options{
		Enabled:       true,
		Animated:      false,
		Style:         config.NetworkStyleReel,
		Host:          "archlinux.org",
		ProbeInterval: 5 * time.Second,
	})
	stat.ApplyProbe(t0, backend.ProbeResult{Latency: 10 * time.Millisecond})
	if d, ok := stat.NextTickDelay(t0); !ok || d <= FrameInterval {
		t.Fatalf("expected single highlight-expiry delay > frame interval in static mode, got (%v, %v)", d, ok)
	}
	stat.Step(t0.Add(RollInterval))
	if _, ok := stat.NextTickDelay(t0.Add(RollInterval)); ok {
		t.Fatalf("static mode should stop scheduling timers once transition highlight expires")
	}
}

func TestMachineGlitchBoundsAndDoubleHit(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	m := NewMachine(t0, Options{
		Enabled:       true,
		Animated:      true,
		Style:         config.NetworkStyleReel,
		Host:          "archlinux.org",
		ProbeInterval: 5 * time.Second,
		Rand:          rand.New(rand.NewSource(99)),
	})
	m.ApplyProbe(t0, backend.ProbeResult{Latency: 25 * time.Millisecond})

	sawGlitch := false
	for step := 1; step <= 200; step++ {
		now := t0.Add(time.Duration(step) * FrameInterval)
		m.Step(now)
		s := m.Snapshot(now)
		if len(s.Row0Text) != TextWidth {
			t.Fatalf("text width shifted during glitch at step %d: %d", step, len(s.Row0Text))
		}
		if s.GlitchShift < -1 || s.GlitchShift > 1 {
			t.Fatalf("glitch shift out of [-1, 1] bounds: %d", s.GlitchShift)
		}
		if s.GlitchShift != 0 {
			sawGlitch = true
			if !s.GlitchDim || s.GlitchColor == GlitchColorNone {
				t.Fatalf("active glitch must dim and override fg color: %+v", s)
			}
		}
	}
	if !sawGlitch {
		t.Fatalf("expected at least one subtle glitch within 13.2s")
	}
}
