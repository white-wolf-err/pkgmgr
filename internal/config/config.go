// Package config manages XDG-compliant TOML configuration for the TUI.
package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"

	"github.com/white-wolf-err/rig/internal/appmeta"
)

// ExecutionMode controls whether transactions run non-interactively by default.
type ExecutionMode string

const (
	ExecNonInteractive ExecutionMode = "non_interactive"
	ExecInteractive    ExecutionMode = "interactive"
)

// ThemeMode selects color adaptation behavior.
type ThemeMode string

const (
	ThemeTerminal     ThemeMode = "terminal"
	ThemeHighContrast ThemeMode = "high_contrast"
	ThemeMono         ThemeMode = "mono"
)

// IconMode selects glyph complexity in list rows and badges.
type IconMode string

const (
	IconAuto    IconMode = "auto"
	IconNerd    IconMode = "nerd"
	IconUnicode IconMode = "unicode"
	IconAscii   IconMode = "ascii"
)

// UIVariant selects one of the built-in TUI layout & visual styles.
type UIVariant string

const (
	VariantModern    UIVariant = "modern"
	VariantMinimal   UIVariant = "minimal"
	VariantWorkbench UIVariant = "workbench"
	VariantCompact   UIVariant = "compact"
)

// UIVariants lists all supported layout presets in cycle order.
var UIVariants = []UIVariant{VariantModern, VariantMinimal, VariantWorkbench, VariantCompact}

// NetworkStyle selects the visual animation variation for the header network status widget.
type NetworkStyle string

const (
	NetworkStyleReel      NetworkStyle = "reel"
	NetworkStyleMinimal   NetworkStyle = "minimal"
	NetworkStyleTelemetry NetworkStyle = "telemetry"
	NetworkStyleStatic    NetworkStyle = "static"
)

// NetworkStyles lists all supported network header variations in cycle order.
var NetworkStyles = []NetworkStyle{
	NetworkStyleReel,
	NetworkStyleMinimal,
	NetworkStyleTelemetry,
	NetworkStyleStatic,
}

// Config represents persisted user preferences stored in config.toml.
type Config struct {
	General    GeneralConfig    `toml:"general"`
	Priorities PrioritiesConfig `toml:"priorities"`
	Network    NetworkConfig    `toml:"network"`
}

// NetworkConfig configures the background network probe and header widget behavior.
type NetworkConfig struct {
	Enabled         bool         `toml:"enabled"`
	Animation       bool         `toml:"animation"`
	RespectExecMode bool         `toml:"respect_exec_mode"`
	Style           NetworkStyle `toml:"style"`
	Host            string       `toml:"host"`
	IntervalMs      int          `toml:"interval_ms"`
	TimeoutMs       int          `toml:"timeout_ms"`
}

// AURHelperMode selects AUR helper binary preference or disables AUR integration.
type AURHelperMode string

const (
	AURAuto AURHelperMode = "auto"
	AURParu AURHelperMode = "paru"
	AURYay  AURHelperMode = "yay"
	AUROff  AURHelperMode = "off"
)

// GeneralConfig controls execution mode, defaults, icons, theming, and safety locks.
type GeneralConfig struct {
	ExecutionMode     ExecutionMode `toml:"execution_mode"`
	RemoveFlags       string        `toml:"remove_flags"`
	AURHelper         AURHelperMode `toml:"aur_helper"`
	IconMode          IconMode      `toml:"icon_mode"`
	ThemeMode         ThemeMode     `toml:"theme_mode"`
	UIVariant         UIVariant     `toml:"ui_variant"`
	CacheTTLSeconds   int           `toml:"cache_ttl_seconds"`
	ProtectedPackages []string      `toml:"protected_packages"`
}

// PrioritiesConfig captures repository ordering preferences.
type PrioritiesConfig struct {
	PacmanRepoOrder    []string `toml:"pacman_repo_order"`
	PreferredRepo      string   `toml:"preferred_repo"`
	ExplicitRepoPrefix bool     `toml:"explicit_repo_prefix"`
}

// Default returns safe baseline settings matching Phase 1 defaults.
func Default() Config {
	return Config{
		General: GeneralConfig{
			ExecutionMode:   ExecNonInteractive,
			RemoveFlags:     "-Rs",
			AURHelper:       AURAuto,
			IconMode:        IconAuto,
			ThemeMode:       ThemeTerminal,
			UIVariant:       VariantModern,
			CacheTTLSeconds: 86400,
			ProtectedPackages: []string{
				"base",
				"base-devel",
				"pacman",
				"glibc",
				"systemd",
				"filesystem",
				"bash",
				"sudo",
			},
		},
		Priorities: PrioritiesConfig{
			PacmanRepoOrder:    nil,
			PreferredRepo:      "auto",
			ExplicitRepoPrefix: true,
		},
		Network: NetworkConfig{
			Enabled:         true,
			Animation:       true,
			RespectExecMode: false,
			Style:           NetworkStyleReel,
			Host:            "",
			IntervalMs:      5000,
			TimeoutMs:       1500,
		},
	}
}

// DefaultPath returns $XDG_CONFIG_HOME/<app>/config.toml.
func DefaultPath() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, appmeta.Name, "config.toml"), nil
}

// Load reads config.toml from path (or the XDG default if path is empty).
// Missing files cleanly return Default() without error.
func Load(path string) (Config, string, error) {
	var err error
	if path == "" {
		path, err = DefaultPath()
		if err != nil {
			return Default(), "", err
		}
	}

	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, path, nil
		}
		return cfg, path, err
	}

	if _, err := toml.Decode(string(data), &cfg); err != nil {
		return Default(), path, err
	}
	cfg.Normalize()
	return cfg, path, nil
}

// Normalize clamps invalid or legacy configuration values back to safe defaults.
func (c *Config) Normalize() {
	switch c.General.ExecutionMode {
	case ExecNonInteractive, ExecInteractive:
	default:
		c.General.ExecutionMode = ExecNonInteractive
	}

	switch c.General.RemoveFlags {
	case "-Rs", "-Rns", "-R":
	default:
		c.General.RemoveFlags = "-Rs"
	}

	switch c.General.AURHelper {
	case AURAuto, AURParu, AURYay, AUROff:
	default:
		c.General.AURHelper = AURAuto
	}

	switch c.General.IconMode {
	case IconAuto, IconNerd, IconUnicode, IconAscii:
	default:
		c.General.IconMode = IconAuto
	}

	switch c.General.ThemeMode {
	case ThemeTerminal, ThemeHighContrast, ThemeMono:
	default:
		c.General.ThemeMode = ThemeTerminal
	}

	switch c.General.UIVariant {
	case VariantModern, VariantMinimal, VariantWorkbench, VariantCompact:
	default:
		c.General.UIVariant = VariantModern
	}

	if c.General.CacheTTLSeconds <= 0 {
		c.General.CacheTTLSeconds = 86400
	}
	if c.Priorities.PreferredRepo == "" {
		c.Priorities.PreferredRepo = "auto"
	}

	switch c.Network.Style {
	case NetworkStyleReel, NetworkStyleMinimal, NetworkStyleTelemetry, NetworkStyleStatic:
	default:
		c.Network.Style = NetworkStyleReel
	}
	if c.Network.IntervalMs <= 0 {
		c.Network.IntervalMs = 5000
	}
	if c.Network.TimeoutMs <= 0 {
		c.Network.TimeoutMs = 1500
	}
}

// Save atomically persists cfg to path using a temp file and rename.
func Save(path string, cfg Config) error {
	if path == "" {
		var err error
		path, err = DefaultPath()
		if err != nil {
			return err
		}
	}
	cfg.Normalize()

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	var buf bytes.Buffer
	enc := toml.NewEncoder(&buf)
	if err := enc.Encode(cfg); err != nil {
		return err
	}

	tmp, err := os.CreateTemp(dir, ".config-*.toml.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if _, err := tmp.Write(buf.Bytes()); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
