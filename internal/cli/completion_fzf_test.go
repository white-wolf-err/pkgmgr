package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/white-wolf-err/rig/internal/backend"
	"github.com/white-wolf-err/rig/internal/cache"
	"github.com/white-wolf-err/rig/internal/config"
	"github.com/white-wolf-err/rig/internal/history"
	"github.com/white-wolf-err/rig/internal/runner"
)

func buildTestEnv(t *testing.T) (Env, *fakeProvider, *fakeProvider, *fakeProvider, *bytes.Buffer) {
	t.Helper()
	pac := &fakeProvider{
		id:   "pacman",
		name: "Pacman",
		avail: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firefox"}, Version: "158.0-1", RepoPriority: 2, DownloadSize: 80 << 20, InstalledSize: 240 << 20, Description: "Web browser"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, Version: "161.0-1", RepoPriority: 1, DownloadSize: 86 << 20, InstalledSize: 254 << 20, Description: "Omarchy Firefox"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firejail"}, Version: "0.9.72-1", RepoPriority: 2, DownloadSize: 1 << 20, InstalledSize: 3 << 20, Description: "Linux namespaces sandbox"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "pacman"}, Version: "7.1.0-1", RepoPriority: 1, Installed: true, Description: "Library-based package manager"},
		},
		installed: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "core", Scope: "system", Name: "pacman"}, Version: "7.1.0-1", Installed: true, Protected: true, ProtectReason: "HoldPkg", Reason: backend.ReasonExplicit, InstalledSize: 5 << 20, Description: "Library-based package manager"},
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, Version: "161.0-1", Installed: true, Reason: backend.ReasonExplicit, InstalledSize: 254 << 20, Description: "Omarchy Firefox"},
			{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"}, Version: "12.5-1", Installed: true, Foreign: true, Description: "Yet another Yogurt"},
		},
		repos: []backend.RepoInfo{
			{ID: "omarchy", Backend: "pacman", PackageCount: 400, Source: "/etc/pacman.conf"},
			{ID: "core", Backend: "pacman", PackageCount: 300, Source: "/etc/pacman.conf"},
			{ID: "extra", Backend: "pacman", PackageCount: 15000, Source: "/etc/pacman.conf"},
		},
		backups: []backend.BackupEntry{
			{ID: "20261206-120000", Timestamp: "2026-12-06 12:00:00", Summary: "pacman.conf backup"},
		},
	}
	aur := &fakeProvider{
		id:   "aur",
		name: "AUR",
		avail: []backend.Package{
			{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "firefox-nightly"}, Version: "162.0a1-1", RepoPriority: 1000, Description: "AUR nightly browser"},
			{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"}, Version: "12.5-1", RepoPriority: 1000, Description: "Yet another Yogurt"},
		},
		installed: []backend.Package{
			{Key: backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "yay-bin"}, Version: "12.5-1", Installed: true, Foreign: true, Description: "Yet another Yogurt"},
		},
	}
	fp := &fakeProvider{
		id:   "flatpak",
		name: "Flatpak",
		avail: []backend.Package{
			{Key: backend.PkgKey{Backend: "flatpak", Repo: "flathub", Scope: "user", Name: "org.mozilla.firefox"}, Version: "161.0", RepoPriority: 950, Description: "Mozilla Firefox"},
		},
		repos: []backend.RepoInfo{
			{ID: "flathub (user)", Backend: "flatpak", Source: "https://flathub.org/repo/flathub.flatpakrepo"},
		},
	}

	mp := backend.NewMultiProvider(pac, aur, fp)
	rm := backend.NewMultiRepoManager(pac, fp)
	cacheStore, err := cache.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	histStore, err := history.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	env := Env{
		Provider:    mp,
		RepoManager: rm,
		Caps: backend.SystemCapabilities{
			OS:         backend.OSRelease{ID: "omarchy", IDLike: []string{"arch"}, PrettyName: "Omarchy"},
			HasPacman:  true,
			HasYay:     true,
			HasFlatpak: true,
		},
		Config:     config.Default(),
		CacheStore: cacheStore,
		History:    histStore,
		Tracker:    history.NewTracker(histStore),
		Out:        &out,
		Err:        &out,
	}
	return env, pac, aur, fp, &out
}

func TestTransactionSummarySuccessFailureCancelledAndInteractive(t *testing.T) {
	ctx := context.Background()

	// 1. Success install with pacman output sizes & package counts.
	env, _, _, _, out := buildTestEnv(t)
	env.Hooks = RunnerHooks{
		NeedsSudo: func([]backend.CommandSpec) bool { return false },
		RunNonInteractive: func(_ context.Context, specs []backend.CommandSpec, _ *history.Store, _ *history.RunTracker, _ string, _ []string, _ []string, _ string, emit func(runner.ProgressEvent)) runner.TxResult {
			lines := []string{
				"Total Download Size:    1.00 MiB",
				"Total Installed Size:   3.00 MiB",
				"(1/1) installing firejail...",
			}
			for _, l := range lines {
				emit(runner.ParsePacmanLine(l))
			}
			return runner.TxResult{
				Success:         true,
				ExitCode:        0,
				Elapsed:         2400 * time.Millisecond,
				Lines:           lines,
				AppliedPackages: []string{"installing:firejail"},
			}
		},
	}

	opts, err := ParseArgs([]string{"install", "firejail"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, opts, env); err != nil {
		t.Fatalf("install failed: %v", err)
	}
	got := out.String()
	for _, want := range []string{
		"Transaction Summary",
		"Status:",
		"Success (exit 0)",
		"Elapsed:",
		"2.4s",
		"State:",
		"Not installed -> Installed",
		"Packages:",
		"1 installed, 0 upgraded, 0 removed",
		"Download 1.00 MiB",
		"Net Delta +3.00 MiB",
		"Applied:",
		"installing:firejail",
		"Audit Log:",
		"operations.log",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %q in transaction summary:\n%s", want, got)
		}
	}

	// 2. Failed transaction captures error diagnostics, retry tip, and exit code.
	out.Reset()
	env.Hooks.RunNonInteractive = func(_ context.Context, _ []backend.CommandSpec, _ *history.Store, _ *history.RunTracker, _ string, _ []string, _ []string, _ string, emit func(runner.ProgressEvent)) runner.TxResult {
		lines := []string{
			":: looking for conflicting packages...",
			"error: unresolvable package conflicts detected",
			"error: failed to prepare transaction (conflicting dependencies)",
		}
		for _, l := range lines {
			emit(runner.ParsePacmanLine(l))
		}
		return runner.TxResult{
			Success:          false,
			ExitCode:         2,
			Elapsed:          500 * time.Millisecond,
			Lines:            lines,
			ErrorSummary:     "error: failed to prepare transaction (conflicting dependencies)",
			RetryInteractive: true,
		}
	}
	err = Run(ctx, opts, env)
	if err == nil {
		t.Fatalf("expected error on failed transaction")
	}
	var coded interface{ ExitCode() int }
	if !errors.As(err, &coded) || coded.ExitCode() != 2 {
		t.Fatalf("expected ExitError code 2, got %v", err)
	}
	gotFail := out.String()
	for _, want := range []string{
		"Failed (exit 2)",
		"Not installed -> Not installed",
		"0 installed, 0 upgraded, 0 removed",
		"Diagnostics (output tail):",
		"error: unresolvable package conflicts detected",
		"Retry with -i / --interactive",
	} {
		if !strings.Contains(gotFail, want) {
			t.Fatalf("expected %q in failure summary:\n%s", want, gotFail)
		}
	}

	// 3. Cancelled transaction reports Cancelled status.
	out.Reset()
	env.Hooks.RunNonInteractive = func(_ context.Context, _ []backend.CommandSpec, _ *history.Store, _ *history.RunTracker, _ string, _ []string, _ []string, _ string, _ func(runner.ProgressEvent)) runner.TxResult {
		return runner.TxResult{
			Success:     false,
			UserAborted: true,
			ExitCode:    130,
			Elapsed:     300 * time.Millisecond,
		}
	}
	err = Run(ctx, opts, env)
	if err == nil || !strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("expected cancelled error, got %v", err)
	}
	if !strings.Contains(out.String(), "Cancelled (exit 130)") {
		t.Fatalf("expected Cancelled status in summary:\n%s", out.String())
	}

	// 4. Interactive -i keeps true interactive specs (NO --noconfirm / -y) and prints summary.
	out.Reset()
	var capturedInteractiveSpecs []backend.CommandSpec
	env.In = strings.NewReader("y\n")
	env.Hooks.RunInteractive = func(_ context.Context, specs []backend.CommandSpec, _ io.Reader, _, _ io.Writer) error {
		capturedInteractiveSpecs = specs
		return nil
	}
	optsInt, err := ParseArgs([]string{"remove", "-i", "firefox"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, optsInt, env); err != nil {
		t.Fatalf("interactive remove failed: %v", err)
	}
	if len(capturedInteractiveSpecs) == 0 {
		t.Fatalf("expected interactive specs")
	}
	if strings.Contains(capturedInteractiveSpecs[0].CommandLine(), "--noconfirm") || strings.Contains(capturedInteractiveSpecs[0].CommandLine(), " -y") {
		t.Fatalf("interactive mode must NOT include --noconfirm/-y, got: %s", capturedInteractiveSpecs[0].CommandLine())
	}
	if !strings.Contains(out.String(), "Installed -> Removed") || !strings.Contains(out.String(), "Success (exit 0)") {
		t.Fatalf("expected interactive remove summary:\n%s", out.String())
	}
}

func TestParseTxOutputMetricsCrossDistro(t *testing.T) {
	aptLines := []string{
		"Need to get 12.5 MB of archives.",
		"After this operation, 42.0 MB of additional disk space will be used.",
		"1 upgraded, 2 newly installed, 0 to remove and 0 not upgraded.",
	}
	m := parseTxOutputMetrics(nil, aptLines)
	if m.UpgradedCount != 1 || m.InstalledCount != 2 || m.RemovedCount != 0 {
		t.Fatalf("unexpected apt counts: %+v", m)
	}
	if !m.HasDownload || m.DownloadBytes <= 0 || !m.HasNetDelta || m.NetDeltaBytes <= 0 {
		t.Fatalf("unexpected apt sizes: %+v", m)
	}

	pacFreed := []string{
		"Total Removed Size:    120.00 MiB",
		"(1/1) removing firefox...",
	}
	m2 := parseTxOutputMetrics(nil, pacFreed)
	if m2.RemovedCount != 1 || !m2.HasNetDelta || m2.NetDeltaBytes >= 0 {
		t.Fatalf("unexpected pacman removal metrics: %+v", m2)
	}
}

type blockingCatalogProvider struct {
	fakeProvider
	called bool
}

func (b *blockingCatalogProvider) ListAvailable(context.Context) ([]backend.Package, error) {
	b.called = true
	return nil, errors.New("slow network RPC should not be called by __complete")
}

func (b *blockingCatalogProvider) HasCachedMeta() bool { return false }

func TestDynamicCompletionContextAndNoSlowNetwork(t *testing.T) {
	ctx := context.Background()
	env, pac, aur, fp, out := buildTestEnv(t)

	// Populate cache so completion reads fast cached catalog.
	if err := env.CacheStore.Save(cache.CatalogSnapshot{
		CreatedAt: time.Now().UTC(),
		DistroID:  "omarchy",
		Repos:     append(append([]backend.RepoInfo{}, pac.repos...), fp.repos...),
		Available: append(append(append([]backend.Package{}, pac.avail...), aur.avail...), fp.avail...),
		Installed: append(append([]backend.Package{}, pac.installed...), aur.installed...),
	}); err != nil {
		t.Fatal(err)
	}

	runComp := func(args ...string) string {
		out.Reset()
		o, err := ParseArgs(append([]string{"__complete"}, args...))
		if err != nil {
			t.Fatalf("ParseArgs __complete %v failed: %v", args, err)
		}
		if err := Run(ctx, o, env); err != nil {
			t.Fatalf("Run __complete %v failed: %v", args, err)
		}
		return out.String()
	}

	// 1. Subcommands & flags.
	if got := runComp("in"); !strings.Contains(got, "install\t") || !strings.Contains(got, "info\t") {
		t.Fatalf("expected install & info subcommand completions, got:\n%s", got)
	}
	if got := runComp("--f"); !strings.Contains(got, "--flatpak\t") || !strings.Contains(got, "--fzf\t") {
		t.Fatalf("expected flag completions, got:\n%s", got)
	}

	// 2. Value flags (--source, --tab, --variant, completion, repos rollback).
	if got := runComp("--source", "om"); !strings.Contains(got, "omarchy\t") {
		t.Fatalf("expected omarchy repo completion, got:\n%s", got)
	}
	if got := runComp("--tab", ""); !strings.Contains(got, "updates\t") || !strings.Contains(got, "repos\t") {
		t.Fatalf("expected --tab completions, got:\n%s", got)
	}
	if got := runComp("--variant", ""); !strings.Contains(got, "workbench\t") || !strings.Contains(got, "minimal\t") {
		t.Fatalf("expected --variant completions, got:\n%s", got)
	}
	if got := runComp("completion", ""); !strings.Contains(got, "zsh\t") || !strings.Contains(got, "nushell\t") {
		t.Fatalf("expected completion shell options, got:\n%s", got)
	}
	if got := runComp("repos", "rollback", ""); !strings.Contains(got, "20261206-120000\t") {
		t.Fatalf("expected backup id completion, got:\n%s", got)
	}

	// 3. Available packages after install / info / i / add + repo/pkg prefix + --aur / --flatpak filtering.
	gotInstall := runComp("install", "fire")
	if !strings.Contains(gotInstall, "firefox\t[omarchy] 161.0-1 - Omarchy Firefox") ||
		!strings.Contains(gotInstall, "firejail\t[extra] 0.9.72-1") {
		t.Fatalf("unexpected install fire completions:\n%s", gotInstall)
	}
	gotRepoSlash := runComp("i", "extra/fire")
	if !strings.Contains(gotRepoSlash, "extra/firefox\t[extra] 158.0-1") || strings.Contains(gotRepoSlash, "omarchy") {
		t.Fatalf("unexpected repo/pkg completion:\n%s", gotRepoSlash)
	}
	gotAur := runComp("install", "--aur", "fire")
	if !strings.Contains(gotAur, "firefox-nightly\t[aur]") || strings.Contains(gotAur, "[omarchy]") {
		t.Fatalf("expected only AUR matches when --aur is set, got:\n%s", gotAur)
	}
	gotFP := runComp("info", "--flatpak", "fire")
	if !strings.Contains(gotFP, "org.mozilla.firefox\t[flathub]") {
		t.Fatalf("expected flatpak match for --flatpak info, got:\n%s", gotFP)
	}

	// 4. Installed packages only for remove, native non-foreign only for reinstall.
	gotRm := runComp("remove", "")
	if !strings.Contains(gotRm, "pacman\t") || !strings.Contains(gotRm, "yay-bin\t") || strings.Contains(gotRm, "firejail\t") {
		t.Fatalf("remove should complete only installed packages, got:\n%s", gotRm)
	}
	gotReinst := runComp("reinstall", "")
	if !strings.Contains(gotReinst, "pacman\t") || !strings.Contains(gotReinst, "firefox\t") || strings.Contains(gotReinst, "yay-bin") {
		t.Fatalf("reinstall should complete only native non-foreign installed packages, got:\n%s", gotReinst)
	}

	// 5. Partial/incomplete flags inside __complete never fail.
	_ = runComp("install", "--unknown-partial", "--source")

	// 6. Missing cache fallback queries fast primary only and never triggers slow AUR network RPC.
	_ = env.CacheStore.Invalidate()
	slowAur := &blockingCatalogProvider{
		fakeProvider: fakeProvider{id: "aur", name: "AUR", installed: aur.installed},
	}
	env.Provider = backend.NewMultiProvider(pac, slowAur, fp)
	gotMissingCache := runComp("install", "--aur", "yay")
	if slowAur.called {
		t.Fatalf("__complete must NOT call slow network ListAvailable when aur-meta cache is absent")
	}
	if !strings.Contains(gotMissingCache, "yay-bin\t") {
		t.Fatalf("expected fallback to local installed AUR package when aur-meta absent, got:\n%s", gotMissingCache)
	}
	gotPrimaryFallback := runComp("install", "fire")
	if !strings.Contains(gotPrimaryFallback, "firefox\t") {
		t.Fatalf("expected primary catalog fallback when cache missing, got:\n%s", gotPrimaryFallback)
	}
}

func TestFzfPickerAndFallbackBehavior(t *testing.T) {
	ctx := context.Background()

	// 1. Direct rig install -i with PickWithFzf hook.
	env, _, _, _, out := buildTestEnv(t)
	var sawCfg FzfPickConfig
	var ranSpecs []backend.CommandSpec
	env.Hooks = RunnerHooks{
		NeedsSudo: func([]backend.CommandSpec) bool { return false },
		PickWithFzf: func(_ context.Context, cfg FzfPickConfig) ([]string, error) {
			sawCfg = cfg
			return []string{"extra/firejail"}, nil
		},
		RunInteractive: func(_ context.Context, specs []backend.CommandSpec, _ io.Reader, _, _ io.Writer) error {
			ranSpecs = specs
			return nil
		},
	}

	opts, err := ParseArgs([]string{"install", "-i"})
	if err != nil {
		t.Fatalf("ParseArgs install -i failed: %v", err)
	}
	if err := Run(ctx, opts, env); err != nil {
		t.Fatalf("Run install -i failed: %v\n%s", err, out.String())
	}
	if !sawCfg.Multi || !strings.Contains(sawCfg.PreviewCmd, "info {1}") {
		t.Fatalf("unexpected fzf config: %+v", sawCfg)
	}
	if len(ranSpecs) != 1 || !strings.Contains(ranSpecs[0].CommandLine(), "firejail") {
		t.Fatalf("expected chosen fzf package firejail to execute, got %+v", ranSpecs)
	}

	// 2. Reinstall -i filters candidate list strictly to native non-foreign packages.
	out.Reset()
	sawCfg = FzfPickConfig{}
	optsRe, err := ParseArgs([]string{"reinstall", "--fzf"})
	if err != nil {
		t.Fatal(err)
	}
	env.Hooks.RunNonInteractive = func(_ context.Context, specs []backend.CommandSpec, _ *history.Store, _ *history.RunTracker, _ string, _ []string, _ []string, _ string, _ func(runner.ProgressEvent)) runner.TxResult {
		ranSpecs = specs
		return runner.TxResult{Success: true}
	}
	env.Hooks.PickWithFzf = func(_ context.Context, cfg FzfPickConfig) ([]string, error) {
		sawCfg = cfg
		return []string{"omarchy/firefox"}, nil
	}
	if err := Run(ctx, optsRe, env); err != nil {
		t.Fatalf("reinstall --fzf failed: %v", err)
	}
	for _, it := range sawCfg.Items {
		if strings.Contains(it.Target, "yay-bin") {
			t.Fatalf("reinstall fzf picker must exclude foreign package yay-bin, got %+v", sawCfg.Items)
		}
	}

	// 3. Fallback numbered picker when fzf is NOT on PATH.
	out.Reset()
	ranSpecs = nil
	env.Hooks.PickWithFzf = nil
	env.Hooks.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	env.Hooks.IsTTY = func(io.Reader, io.Writer) bool { return true }
	env.In = strings.NewReader("firejail\n1\n")
	optsPick, err := ParseArgs([]string{"pick"})
	if err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, optsPick, env); err != nil {
		t.Fatalf("fallback picker failed: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "fzf not found; numbered picker") {
		t.Fatalf("expected numbered fallback message, got:\n%s", out.String())
	}
	if len(ranSpecs) != 1 || !strings.Contains(ranSpecs[0].CommandLine(), "firejail") {
		t.Fatalf("expected fallback selected package firejail, got %+v", ranSpecs)
	}

	// 4. End-to-end runFzfPicker against a fake fzf script on PATH (including NO_COLOR=1).
	binDir := t.TempDir()
	argsFile := filepath.Join(binDir, "fzf.args")
	fakeFzf := filepath.Join(binDir, "fzf")
	script := "#!/bin/sh\nprintf '%s\n' \"$*\" > \"" + argsFile + "\"\nhead -n 1\n"
	if err := os.WriteFile(fakeFzf, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NO_COLOR", "1")

	picked, err := runFzfPicker(ctx, FzfPickConfig{
		Title:      "Test Picker",
		Prompt:     "Test> ",
		Query:      "fire",
		Multi:      true,
		PreviewCmd: "rig info {1}",
		Items: []FzfCandidate{
			{Target: "omarchy/firefox", Line: "omarchy/firefox\t[omarchy] 161.0-1 - Omarchy Firefox"},
		},
		Err: io.Discard,
	})
	if err != nil {
		t.Fatalf("runFzfPicker failed: %v", err)
	}
	if len(picked) != 1 || picked[0] != "omarchy/firefox" {
		t.Fatalf("expected omarchy/firefox, got %v", picked)
	}
	argsRaw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	argsStr := string(argsRaw)
	for _, want := range []string{"--multi", "--preview rig info {1}", "--query fire", "--color=bw"} {
		if !strings.Contains(argsStr, want) {
			t.Fatalf("expected fzf arg %q in %q", want, argsStr)
		}
	}
}

func TestCompletionScriptsMatchFilesAndHelpFilters(t *testing.T) {
	files := map[string]string{
		"zsh":     filepath.Join("..", "..", "completions", "_rig"),
		"bash":    filepath.Join("..", "..", "completions", "rig.bash"),
		"fish":    filepath.Join("..", "..", "completions", "rig.fish"),
		"nushell": filepath.Join("..", "..", "completions", "rig.nu"),
	}
	for shell, path := range files {
		diskBytes, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		embedded, ok := CompletionScript(shell)
		if !ok {
			t.Fatalf("CompletionScript(%q) returned ok=false", shell)
		}
		if string(diskBytes) != embedded {
			t.Fatalf("%s on disk differs from CompletionScript(%q)", path, shell)
		}
		if strings.Contains(embedded, "`") && shell != "bash" {
			t.Fatalf("unexpected backtick in %s", shell)
		}
	}

	var buf bytes.Buffer
	help := FormatHelp(&buf)
	for _, want := range []string{
		`[aur] / size: 100MB - 500MB`,
		`@installed`,
		`completion <shell>`,
		`--fzf`,
		`pick`,
	} {
		if !strings.Contains(help, want) {
			t.Fatalf("expected %q in FormatHelp:\n%s", want, help)
		}
	}
}

func TestReconcileInstalledStateCopiesInstalledSize(t *testing.T) {
	const aurSize int64 = 450 << 20
	avail := []backend.Package{
		{
			Key:           backend.PkgKey{Backend: "aur", Repo: "aur", Scope: "system", Name: "antigravity-manager-bin"},
			Version:       "1.0.0-1",
			InstalledSize: 0,
		},
		{
			Key:           backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"},
			Version:       "161.0-1",
			InstalledSize: 0,
		},
		{
			Key:           backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firefox"},
			Version:       "158.0-1",
			InstalledSize: 0,
		},
	}
	inst := []backend.Package{
		{
			// Simulated live pacman -Qm / expac -Q entry when aurNames is not loaded yet.
			Key:           backend.PkgKey{Backend: "pacman", Repo: "foreign", Scope: "system", Name: "antigravity-manager-bin"},
			Version:       "1.0.0-1",
			Installed:     true,
			Foreign:       true,
			Reason:        backend.ReasonExplicit,
			InstalledSize: aurSize,
		},
		{
			Key:           backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"},
			Version:       "161.0-1",
			Installed:     true,
			Reason:        backend.ReasonExplicit,
			InstalledSize: 254 << 20,
		},
	}

	reconcileInstalledState(avail, inst)

	if !avail[0].Installed || avail[0].InstalledSize != aurSize {
		t.Fatalf("expected AUR pkg to reconcile Installed=true and InstalledSize=%d, got %+v", aurSize, avail[0])
	}
	if !avail[1].Installed || avail[1].InstalledSize != 254<<20 {
		t.Fatalf("expected omarchy/firefox to reconcile InstalledSize, got %+v", avail[1])
	}
	if avail[2].Installed || avail[2].InstalledSize != 0 {
		t.Fatalf("overlapping extra/firefox must NOT be marked installed or steal omarchy size, got %+v", avail[2])
	}

	// Verify loadCatalog propagates InstalledSize from SyncAllFast & CacheStore.Load paths.
	ctx := context.Background()
	pac := &fakeProvider{
		id:        "pacman",
		name:      "Pacman",
		avail:     []backend.Package{avail[1], avail[2]},
		installed: inst,
	}
	aur := &fakeProvider{
		id:    "aur",
		name:  "AUR",
		avail: []backend.Package{avail[0]},
	}
	cacheStore, err := cache.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	env := Env{
		Provider:   backend.NewMultiProvider(pac, aur),
		Caps:       backend.SystemCapabilities{OS: backend.OSRelease{ID: "omarchy", IDLike: []string{"arch"}}, HasPacman: true, HasYay: true},
		Config:     config.Default(),
		CacheStore: cacheStore,
	}

	// SyncAllFast path (cache miss)
	gotAvail, _, _, fromCache, err := loadCatalog(ctx, env, "", nil, false, true)
	if err != nil || fromCache {
		t.Fatalf("loadCatalog SyncAllFast failed: fromCache=%v err=%v", fromCache, err)
	}
	foundAUR := false
	for _, p := range gotAvail {
		if p.Key.Name == "antigravity-manager-bin" {
			foundAUR = true
			if p.InstalledSize != aurSize || !p.Installed {
				t.Fatalf("SyncAllFast path missing reconciled AUR InstalledSize: %+v", p)
			}
		}
	}
	if !foundAUR {
		t.Fatalf("expected antigravity-manager-bin in catalog")
	}

	// CacheStore.Load path (cache hit)
	gotCached, _, _, fromCache2, err := loadCatalog(ctx, env, "", nil, false, true)
	if err != nil || !fromCache2 {
		t.Fatalf("loadCatalog cache hit failed: fromCache=%v err=%v", fromCache2, err)
	}
	for _, p := range gotCached {
		if p.Key.Name == "antigravity-manager-bin" && p.InstalledSize != aurSize {
			t.Fatalf("CacheStore.Load path missing reconciled AUR InstalledSize: %+v", p)
		}
	}
}

func TestSearchOrphansListUpdatesCacheInvalidationReinstallAndRollback(t *testing.T) {
	ctx := context.Background()
	env, pac, _, fp, out := buildTestEnv(t)

	// 1. `rig search --orphans` parses without query and filters strictly to orphans.
	pac.avail = append(pac.avail, backend.Package{
		Key:     backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "orphan-lib"},
		Version: "1.0-1",
	})
	pac.installed = append(pac.installed, backend.Package{
		Key:       backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "orphan-lib"},
		Version:   "1.0-1",
		Installed: true,
		Orphan:    true,
		Reason:    backend.ReasonDependency,
	})
	oSearchOrph, err := ParseArgs([]string{"search", "--orphans"})
	if err != nil {
		t.Fatalf("ParseArgs search --orphans failed: %v", err)
	}
	if err := Run(ctx, oSearchOrph, env); err != nil {
		t.Fatalf("Run search --orphans failed: %v", err)
	}
	if !strings.Contains(out.String(), "orphan-lib") || strings.Contains(out.String(), "firefox") {
		t.Fatalf("expected only orphan-lib in `search --orphans` output, got:\n%s", out.String())
	}

	// 2. `rig list --updates --source all` and `--source updates` return pending updates.
	pac.updates = []backend.UpdateItem{{
		Key:            backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"},
		CurrentVersion: "160.0-1",
		NewVersion:     "161.0-1",
	}}
	for _, src := range []string{"all", "updates"} {
		out.Reset()
		oListUp, err := ParseArgs([]string{"list", "--updates", "--source", src})
		if err != nil {
			t.Fatalf("ParseArgs list --updates --source %s failed: %v", src, err)
		}
		if err := Run(ctx, oListUp, env); err != nil {
			t.Fatalf("Run list --updates --source %s failed: %v", src, err)
		}
		if !strings.Contains(out.String(), "firefox") || !strings.Contains(out.String(), "1 pending update") {
			t.Fatalf("expected firefox update for --source %s, got:\n%s", src, out.String())
		}
	}

	// 3. Cache hit clears stale Installed/Upgradable after external uninstall or upgrade,
	// and honors CacheTTLSeconds expiration.
	err = env.CacheStore.Save(cache.CatalogSnapshot{
		CreatedAt: time.Now().UTC(),
		DistroID:  "omarchy",
		Available: []backend.Package{
			{
				Key:              backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"},
				Version:          "161.0-1",
				Installed:        true,
				InstalledVersion: "160.0-1",
				Upgradable:       true,
			},
			{
				Key:              backend.PkgKey{Backend: "pacman", Repo: "extra", Scope: "system", Name: "firejail"},
				Version:          "0.9.72-1",
				Installed:        true,
				InstalledVersion: "0.9.72-1",
				Upgradable:       true,
			},
		},
		Updates: []backend.UpdateItem{{
			Key:            backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"},
			CurrentVersion: "160.0-1",
			NewVersion:     "161.0-1",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate external upgrade of firefox to 161.0-1 and external removal of firejail.
	pac.installed = []backend.Package{{
		Key:              backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"},
		Version:          "161.0-1",
		Installed:        true,
		InstalledVersion: "161.0-1",
		Reason:           backend.ReasonExplicit,
	}}
	gotAvail, _, _, fromCache, err := loadCatalog(ctx, env, "", nil, false, true)
	if err != nil || !fromCache {
		t.Fatalf("expected cache hit, got fromCache=%v err=%v", fromCache, err)
	}
	for _, p := range gotAvail {
		if p.Key.Name == "firefox" && (!p.Installed || p.Upgradable || p.InstalledVersion != "161.0-1") {
			t.Fatalf("expected externally upgraded firefox to clear Upgradable, got %+v", p)
		}
		if p.Key.Name == "firejail" && (p.Installed || p.Upgradable || p.InstalledVersion != "") {
			t.Fatalf("expected externally removed firejail to clear Installed/Upgradable, got %+v", p)
		}
	}
	// SyncAllFast reconciles updates into avail when fresh.
	_ = env.CacheStore.Save(cache.CatalogSnapshot{
		CreatedAt: time.Now().UTC().Add(-2 * time.Minute),
		DistroID:  "omarchy",
		Available: gotAvail,
	})
	env.Config.General.CacheTTLSeconds = 30
	pac.installed[0].InstalledVersion = "160.0-1"
	pac.installed[0].Version = "160.0-1"
	gotFresh, _, _, fromCacheFresh, err := loadCatalog(ctx, env, "", nil, false, true)
	if err != nil || fromCacheFresh {
		t.Fatalf("expected expired CacheTTLSeconds=30 to trigger fresh sync, got fromCache=%v err=%v", fromCacheFresh, err)
	}
	for _, p := range gotFresh {
		if p.Key.Name == "firefox" && p.Key.Repo == "omarchy" && !p.Upgradable {
			t.Fatalf("expected SyncAllFast to reconcile Upgradable=true from ListUpdates, got %+v", p)
		}
	}
	env.Config.General.CacheTTLSeconds = 86400

	// 4. `runReinstall` ignores Flatpak/Snap package sharing same name without false ambiguity.
	fp.installed = []backend.Package{{
		Key:       backend.PkgKey{Backend: "flatpak", Repo: "flathub", Scope: "user", Name: "firefox"},
		Version:   "161.0",
		Installed: true,
	}}
	env.Hooks = RunnerHooks{
		NeedsSudo: func([]backend.CommandSpec) bool { return false },
		RunNonInteractive: func(_ context.Context, _ []backend.CommandSpec, _ *history.Store, _ *history.RunTracker, _ string, _ []string, _ []string, _ string, _ func(runner.ProgressEvent)) runner.TxResult {
			return runner.TxResult{Success: true}
		},
	}
	out.Reset()
	oReinst, _ := ParseArgs([]string{"reinstall", "firefox"})
	if err := Run(ctx, oReinst, env); err != nil {
		t.Fatalf("expected reinstall firefox to ignore flatpak duplicate, got %v", err)
	}

	// 5. `repos rollback` prompts sudo + passes WithSudoPassword on permission err and logs to Tracker.
	attempts := 0
	pac.rollbackFn = func(rbCtx context.Context, _ string) error {
		attempts++
		if attempts == 1 && os.Geteuid() != 0 {
			return errors.New("elevated install /etc/pacman.conf failed: sudo: a password is required")
		}
		return nil
	}
	env.Hooks = RunnerHooks{
		NeedsSudo:    func([]backend.CommandSpec) bool { return true },
		ReadPassword: func(string) (string, error) { return "pw-rb", nil },
		ValidateSudo: func(context.Context, string) error { return nil },
	}
	out.Reset()
	oRB, _ := ParseArgs([]string{"repos", "rollback", "20261206-120000"})
	if err := Run(ctx, oRB, env); err != nil {
		t.Fatalf("repos rollback with sudo prompt failed: %v", err)
	}
	if os.Geteuid() != 0 && attempts != 2 {
		t.Fatalf("expected rollback retry with sudo password, got %d attempts", attempts)
	}
	recs, err := env.History.ReadRecent(5)
	if err != nil || len(recs) == 0 || recs[0].Event != "repo_rollback" || !recs[0].Success {
		t.Fatalf("expected repo_rollback recorded in history, got %+v err=%v", recs, err)
	}

	// 6. Preview command includes --allow-root when requested; fzf Flatpak prefers user scope;
	// bash completion keeps Flatpak short-name hits.
	if prev := resolvePreviewCommand(func(string) (string, error) { return "/usr/bin/rig", nil }, "", true); !strings.Contains(prev, "--allow-root") {
		t.Fatalf("expected --allow-root in fzf preview command, got %q", prev)
	}
	cands := buildFzfCandidates([]backend.Package{
		{Key: backend.PkgKey{Backend: "flatpak", Repo: "flathub (system)", Scope: "system", Name: "org.mozilla.firefox"}},
		{Key: backend.PkgKey{Backend: "flatpak", Repo: "flathub (user)", Scope: "user", Name: "org.mozilla.firefox"}},
	}, "pacman", nil, "auto")
	if len(cands) != 1 || cands[0].Pkg.Key.Scope != "user" {
		t.Fatalf("expected user scope Flatpak candidate preferred over system, got %+v", cands)
	}

	if bashBin, bErr := exec.LookPath("bash"); bErr == nil {
		scriptPath := filepath.Join("..", "..", "completions", "rig.bash")
		fakeBin := t.TempDir()
		fakeRig := filepath.Join(fakeBin, "rig")
		if err := os.WriteFile(fakeRig, []byte("#!/bin/sh\nprintf 'org.mozilla.firefox\\t[flathub] 161.0\\n'\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(bashBin, "-c", fmt.Sprintf(
			`PATH=%q:"$PATH"; source %q; COMP_WORDS=(rig install --flatpak fire); COMP_CWORD=3; _rig_completions; printf '%%s\n' "${COMPREPLY[@]}"`,
			fakeBin, scriptPath,
		))
		gotBash, err := cmd.CombinedOutput()
		if err != nil || strings.TrimSpace(string(gotBash)) != "org.mozilla.firefox" {
			t.Fatalf("expected bash completion to retain Flatpak short-name match, err=%v out=%q", err, string(gotBash))
		}
	}
}

func TestInstallerFlagFzfTabCompletionAndScriptsParity(t *testing.T) {
	ctx := context.Background()
	env, _, _, _, out := buildTestEnv(t)

	// 1. ResolvePrimaryNativeSource + ResolveOptionsSource maps --installer / --native per distro.
	for _, tc := range []struct {
		caps backend.SystemCapabilities
		want string
	}{
		{backend.SystemCapabilities{OS: backend.OSRelease{PrettyName: "Omarchy"}, HasPacman: true}, "pacman"},
		{backend.SystemCapabilities{OS: backend.OSRelease{PrettyName: "Ubuntu"}, HasApt: true}, "apt"},
		{backend.SystemCapabilities{OS: backend.OSRelease{PrettyName: "Fedora"}, HasDnf: true}, "dnf"},
		{backend.SystemCapabilities{OS: backend.OSRelease{PrettyName: "openSUSE"}, HasZypper: true}, "zypper"},
		{backend.SystemCapabilities{OS: backend.OSRelease{PrettyName: "Alpine"}, HasApk: true}, "apk"},
	} {
		for _, flag := range []string{"--installer", "--native"} {
			opts, err := ParseArgs([]string{flag})
			if err != nil || !opts.Installer {
				t.Fatalf("ParseArgs(%s) failed: opts=%+v err=%v", flag, opts, err)
			}
			got, _, err := ResolveOptionsSource(tc.caps, config.Default(), "/tmp/cfg.toml", opts, nil)
			if err != nil || got != tc.want {
				t.Fatalf("distro=%s flag=%s: got=%q want=%q err=%v", tc.caps.OS.PrettyName, flag, got, tc.want, err)
			}
		}
	}

	// 2. RIG_COMPLETE_SHELL=fzf-tab activates fuzzy substring + --installer source scoping.
	t.Setenv("RIG_COMPLETE_SHELL", "fzf-tab")
	out.Reset()
	cOpts, _ := ParseArgs([]string{"__complete", "install", "--installer", "jail"})
	if err := Run(ctx, cOpts, env); err != nil {
		t.Fatalf("__complete --installer failed: %v", err)
	}
	if !strings.Contains(out.String(), "firejail\t") || strings.Contains(out.String(), "firefox-nightly") {
		t.Fatalf("expected fzf-tab --installer fuzzy substring match for firejail only, got:\n%s", out.String())
	}

	// Also verify --apt completion on Debian capability host.
	debApt := &fakeProvider{
		id:   "apt",
		name: "APT",
		avail: []backend.Package{
			{Key: backend.PkgKey{Backend: "apt", Repo: "main", Scope: "system", Name: "curl"}, Version: "8.5.0"},
		},
	}
	debEnv := env
	debEnv.Caps = backend.SystemCapabilities{OS: backend.OSRelease{ID: "debian", PrettyName: "Debian"}, HasApt: true}
	debEnv.Provider = backend.NewMultiProvider(debApt)
	debEnv.CacheStore = nil
	out.Reset()
	debComp, _ := ParseArgs([]string{"__complete", "install", "--installer", "cu"})
	if err := Run(ctx, debComp, debEnv); err != nil {
		t.Fatalf("apt --installer completion failed: %v", err)
	}
	if !strings.Contains(out.String(), "curl\t") {
		t.Fatalf("expected curl completion under Debian --installer, got:\n%s", out.String())
	}

	// 3. Static completion files under completions/ stay in sync with CompletionScript().
	files := []struct {
		shell string
		path  string
	}{
		{"zsh", filepath.Join("..", "..", "completions", "_rig")},
		{"bash", filepath.Join("..", "..", "completions", "rig.bash")},
		{"fish", filepath.Join("..", "..", "completions", "rig.fish")},
		{"nushell", filepath.Join("..", "..", "completions", "rig.nu")},
	}
	for _, f := range files {
		want, ok := CompletionScript(f.shell)
		if !ok {
			t.Fatalf("CompletionScript(%q) missing", f.shell)
		}
		disk, err := os.ReadFile(f.path)
		if err != nil {
			t.Fatalf("read %s: %v", f.path, err)
		}
		if string(disk) != want {
			t.Fatalf("%s out of sync with CompletionScript(%q); regenerate completions/", f.path, f.shell)
		}
	}

	// 4. Fast `info --installed` works directly from cache.
	out.Reset()
	infoOpts, _ := ParseArgs([]string{"info", "--installed", "firefox"})
	if err := Run(ctx, infoOpts, env); err != nil || !strings.Contains(out.String(), "pacman:omarchy/firefox") {
		t.Fatalf("fast info --installed failed: err=%v out=%q", err, out.String())
	}
}
