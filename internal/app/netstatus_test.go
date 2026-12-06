package app

import (
	"image/color"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/cache"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/history"
	"github.com/white-wolf-err/rig/internal/ui/components"
)

func TestAppNetworkLiveTCPProbeAndCleanShutdown(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	target, ok := backend.NormalizeProbeTarget(ln.Addr().String(), "test")
	if !ok {
		t.Fatalf("failed to normalize %q", ln.Addr().String())
	}

	fb := &fakeBackend{
		available: []backend.Package{{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Name: "neovim"}, Version: "0.11.0-1"}},
		repos:     []backend.RepoInfo{{ID: "extra", Backend: "pacman", PackageCount: 1}},
	}
	cs, _ := cache.NewStore(t.TempDir())
	hs, _ := history.NewStore(t.TempDir())

	m := NewModel(Options{
		Provider:    fb,
		RepoManager: fb,
		Caps:        backend.SystemCapabilities{OS: backend.OSRelease{ID: "omarchy", PrettyName: "Omarchy"}, HasPacman: true},
		Config:      config.Default(),
		ConfigPath:  filepath.Join(t.TempDir(), "config.toml"),
		CacheStore:  cs,
		History:     hs,
		InitialTab:  components.TabInstall,
		DryRun:      true,
		NetProber:   backend.NewTCPProber(target, 500*time.Millisecond),
		TermProfile: colorprofile.TrueColor,
	})

	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(140, 34))
	waitOutputContainsAll(t, tm, "1 Install", "NET ONLINE")

	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))

	select {
	case <-m.net.ctx.Done():
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("expected network probe context canceled cleanly on quit")
	}
}

func TestAppNetworkStaticConstraintsAndPaletteOSC(t *testing.T) {
	reNon16 := regexp.MustCompile(`\x1b\[[0-9;]*(?:38|48);(?:2|5);`)

	// Non-truecolor terminal -> static mode, no truecolor/256 escapes in header.
	mANSI := NewModel(Options{
		Config:          config.Default(),
		DisableNetProbe: true,
		TermProfile:     colorprofile.ANSI,
	})
	if mANSI.isNetAnimated() {
		t.Fatalf("non-truecolor ANSI terminal must disable animation")
	}
	mANSI.net.machine.ApplyProbe(time.Now(), backend.ProbeResult{Latency: 12 * time.Millisecond})
	hdrANSI := components.RenderHeader(mANSI.theme, 120, components.HeaderState{
		DistroLabel: "Omarchy",
		Variant:     config.VariantModern,
		Network:     mANSI.net.machine.Snapshot(time.Now()),
		TermColors:  mANSI.net.termColors,
	})
	if reNon16.MatchString(hdrANSI) {
		t.Fatalf("non-truecolor header emitted 256/truecolor escape: %q", hdrANSI)
	}

	// NO_COLOR disables animation completely.
	t.Setenv("NO_COLOR", "1")
	mNoCol := NewModel(Options{
		Config:          config.Default(),
		DisableNetProbe: true,
		TermProfile:     colorprofile.TrueColor,
	})
	if mNoCol.isNetAnimated() {
		t.Fatalf("NO_COLOR must disable animation even on TrueColor profile")
	}
	t.Setenv("NO_COLOR", "")

	// RespectExecMode respects [Non-Interactive] mode when enabled.
	cfgResp := config.Default()
	cfgResp.General.ExecutionMode = config.ExecNonInteractive
	cfgResp.Network.RespectExecMode = true
	mResp := NewModel(Options{
		Config:          cfgResp,
		DisableNetProbe: true,
		TermProfile:     colorprofile.TrueColor,
	})
	if mResp.isNetAnimated() {
		t.Fatalf("RespectExecMode=true under ExecNonInteractive must disable animation")
	}

	// OSC 4 + BackgroundColorMsg populates runtime terminal palette without hardcoded hex.
	mPal := NewModel(Options{
		Config:          config.Default(),
		DisableNetProbe: true,
		TermProfile:     colorprofile.TrueColor,
	})
	bg := color.RGBA{R: 30, G: 30, B: 46, A: 255}
	nxt, _ := mPal.Update(tea.BackgroundColorMsg{Color: bg})
	mPal = nxt.(Model)
	nxt, _ = mPal.Update(uv.UnknownOscEvent("\x1b]4;2;rgb:a6a6/e3e3/a1a1\x07"))
	mPal = nxt.(Model)
	if !mPal.net.termColors.HasBg || mPal.net.termColors.Green == nil {
		t.Fatalf("expected runtime bg and OSC4 green parsed, got %+v", mPal.net.termColors)
	}
}

func TestAppNetworkSettingsVariationsAndBodyCache(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	m := newTestModel(t, true)
	m.configPath = cfgPath
	m.net.trueColor = true

	fb := m.provider.(*fakeBackend)
	m.repos = fb.repos
	m.rebuildInstallChips(fb.repos)
	m.applySnapshot(fb.available, fb.installed, fb.updates)

	next, _ := m.Update(tea.WindowSizeMsg{Width: 140, Height: 34})
	m = next.(Model)

	// Populate cache with first main layout render, then verify netAnimTickMsg reuses body cache cleanly.
	v1 := m.View().Content
	genBefore := m.uiGen
	next, _ = m.Update(netAnimTickMsg{seq: m.net.animSeq})
	m = next.(Model)
	if m.uiGen != genBefore {
		t.Fatalf("netAnimTickMsg should not bump body uiGen (before=%d after=%d)", genBefore, m.uiGen)
	}
	v2 := m.View().Content
	if ansi.Strip(strings.SplitN(v1, "\n", 3)[2]) != ansi.Strip(strings.SplitN(v2, "\n", 3)[2]) {
		t.Fatalf("body changed unexpectedly across netAnimTickMsg")
	}

	// Settings modal cycles rows 8 (Status), 9 (Style variation), 10 (Anim) cleanly.
	next, _ = m.Update(tea.KeyPressMsg{Code: 's', Text: "s"})
	m = next.(Model)
	m.settingsCur = 9 // Network Style
	next, _ = m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	m = next.(Model)
	if m.cfg.Network.Style != config.NetworkStyleMinimal {
		t.Fatalf("expected style minimal after right cycle, got %q", m.cfg.Network.Style)
	}
	m.settingsCur = 10 // Network Anim
	next, _ = m.Update(tea.KeyPressMsg{Code: ' ', Text: " "})
	m = next.(Model)
	if m.cfg.Network.Animation {
		t.Fatalf("expected animation toggled off")
	}
	loaded, _, err := config.Load(cfgPath)
	if err != nil || loaded.Network.Style != config.NetworkStyleMinimal || loaded.Network.Animation {
		t.Fatalf("expected network settings saved to config.toml, got %+v err=%v", loaded.Network, err)
	}
}
