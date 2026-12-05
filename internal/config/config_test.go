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
}
