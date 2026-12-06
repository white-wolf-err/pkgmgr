package config

import (
	"path/filepath"
	"testing"
)

func TestLoadSaveConfigRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")

	cfg, loadedPath, err := Load(path)
	if err != nil {
		t.Fatalf("unexpected error loading missing config: %v", err)
	}
	if loadedPath != path {
		t.Fatalf("expected %q, got %q", path, loadedPath)
	}
	if cfg.General.ExecutionMode != ExecNonInteractive {
		t.Fatalf("expected default non_interactive, got %q", cfg.General.ExecutionMode)
	}

	cfg.General.ExecutionMode = ExecInteractive
	cfg.General.RemoveFlags = "-Rns"
	cfg.Priorities.PacmanRepoOrder = []string{"extra", "core"}
	if err := Save(path, cfg); err != nil {
		t.Fatalf("save failed: %v", err)
	}

	got, _, err := Load(path)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if got.General.ExecutionMode != ExecInteractive || got.General.RemoveFlags != "-Rns" {
		t.Fatalf("round-trip mismatch: %+v", got.General)
	}
	if len(got.Priorities.PacmanRepoOrder) != 2 || got.Priorities.PacmanRepoOrder[0] != "extra" {
		t.Fatalf("repo order mismatch: %#v", got.Priorities.PacmanRepoOrder)
	}
	if !got.Network.Enabled || !got.Network.Animation || got.Network.Style != NetworkStyleReel || got.Network.IntervalMs != 5000 || got.Network.TimeoutMs != 1500 {
		t.Fatalf("unexpected default network config: %+v", got.Network)
	}

	got.Network.Enabled = false
	got.Network.Animation = false
	got.Network.RespectExecMode = true
	got.Network.Style = NetworkStyleTelemetry
	got.Network.Host = "1.1.1.1:443"
	got.Network.IntervalMs = 2500
	got.Network.TimeoutMs = 900
	if err := Save(path, got); err != nil {
		t.Fatalf("save network config failed: %v", err)
	}
	reloaded, _, err := Load(path)
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if reloaded.Network != got.Network {
		t.Fatalf("network round-trip mismatch: got %+v want %+v", reloaded.Network, got.Network)
	}
}
