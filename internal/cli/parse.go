// Package cli implements flag/subcommand parsing, terminal-formatted help,
// smart multi-source resolution, and headless cross-distro package operations.
package cli

import (
	"fmt"
	"strings"

	"github.com/white-wolf-err/rig/internal/config"
)

// Command names the requested CLI operation. Empty means launch the TUI.
type Command string

const (
	CmdTUI          Command = ""
	CmdInstall      Command = "install"
	CmdRemove       Command = "remove"
	CmdUpdate       Command = "update"
	CmdSearch       Command = "search"
	CmdInfo         Command = "info"
	CmdList         Command = "list"
	CmdOrphans      Command = "orphans"
	CmdCleanCache   Command = "clean-cache"
	CmdReinstall    Command = "reinstall"
	CmdReinstallAll Command = "reinstall-all"
	CmdRepos        Command = "repos"
	CmdPick         Command = "pick"
	CmdCompletion   Command = "completion"
	CmdComplete     Command = "__complete"
)

// Options captures all parsed CLI flags, subcommands, and positional targets.
type Options struct {
	Command   Command
	Args      []string
	Tab       string
	Variant   string
	Source    string
	Search    string
	Aur       bool
	Flatpak   bool
	Snap      bool
	Pacman    bool
	Apt       bool
	Dnf       bool
	Zypper    bool
	Apk       bool
	Installer bool
	UpdateTab bool

	Interactive       bool
	Yes               bool
	DryRun            bool
	Sync              bool
	Fzf               bool
	FullClean         bool
	BypassOmarchyHook bool
	AllowRoot         bool
	Backends          bool
	Version           bool
	Help              bool
	ConfigPath        string

	// List/search state filters
	OnlyInstalled bool
	OnlyUpdates   bool
	OnlyOrphans   bool
	OnlyExplicit  bool
	OnlyForeign   bool
}

var valueFlags = map[string]bool{
	"tab":     true,
	"variant": true,
	"source":  true,
	"search":  true,
	"config":  true,
}

// ParseArgs parses CLI arguments while permitting flags before or after the
// subcommand and validating enum flags cleanly.
func ParseArgs(argv []string) (Options, error) {
	opts := Options{Tab: "install"}
	if idx := findCompleteSubcommand(argv); idx >= 0 {
		// Parse any leading flags before __complete (such as --config <path>),
		// then preserve all remaining words raw so partial user flags never error.
		if idx > 0 {
			pre, err := ParseArgs(argv[:idx])
			if err != nil {
				return opts, err
			}
			opts = pre
		}
		opts.Command = CmdComplete
		opts.Args = append([]string(nil), argv[idx+1:]...)
		return opts, nil
	}

	var positional []string
	var flagErrors []string

	endOfFlags := false
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if endOfFlags || arg == "" || arg[0] != '-' || arg == "-" {
			positional = append(positional, arg)
			continue
		}
		if arg == "--" {
			endOfFlags = true
			continue
		}

		// Handle short clusters like -yn or single short flags -i, -y, -n, -h, -V.
		if !strings.HasPrefix(arg, "--") && len(arg) > 2 {
			cluster := arg[1:]
			allShort := true
			for _, r := range cluster {
				if !strings.ContainsRune("iynVh", r) {
					allShort = false
					break
				}
			}
			if allShort {
				for _, r := range cluster {
					if err := applyShortFlag(&opts, string(r)); err != nil {
						return opts, err
					}
				}
				continue
			}
		}

		if !strings.HasPrefix(arg, "--") {
			name := arg[1:]
			if valueFlags[name] {
				if i+1 >= len(argv) {
					return opts, fmt.Errorf("flag %s requires a value\nRun 'rig --help' for usage", arg)
				}
				i++
				setValueFlag(&opts, name, argv[i])
				continue
			}
			if err := applyShortFlag(&opts, name); err != nil {
				return opts, err
			}
			continue
		}

		body := arg[2:]
		name := body
		val := ""
		hasEq := false
		if eq := strings.IndexByte(body, '='); eq >= 0 {
			name = body[:eq]
			val = body[eq+1:]
			hasEq = true
		}

		if valueFlags[name] {
			if !hasEq {
				if i+1 >= len(argv) {
					return opts, fmt.Errorf("flag --%s requires a value\nRun 'rig --help' for usage", name)
				}
				i++
				val = argv[i]
			}
			setValueFlag(&opts, name, val)
			continue
		}

		if err := applyLongFlag(&opts, name, val, hasEq); err != nil {
			flagErrors = append(flagErrors, err.Error())
		}
	}

	if len(flagErrors) > 0 {
		return opts, fmt.Errorf("%s", strings.Join(flagErrors, "\n"))
	}

	if opts.Help {
		return opts, nil
	}

	if opts.Interactive && opts.Yes {
		return opts, fmt.Errorf("cannot combine --interactive (-i) and --yes (-y)")
	}

	if err := validateTab(opts.Tab); err != nil {
		return opts, err
	}
	if err := validateVariant(opts.Variant); err != nil {
		return opts, err
	}

	if len(positional) > 0 {
		cmdName := strings.ToLower(strings.TrimSpace(positional[0]))
		rest := positional[1:]
		if cmdName == "help" {
			opts.Help = true
			return opts, nil
		}
		cmd, ok := resolveSubcommand(cmdName)
		if !ok {
			return opts, fmt.Errorf("unknown command %q\n\nRun 'rig --help' to see available commands and options", positional[0])
		}
		opts.Command = cmd
		opts.Args = rest
		if err := validateCommandArgs(opts); err != nil {
			return opts, err
		}
	}

	return opts, nil
}

func applyShortFlag(opts *Options, name string) error {
	switch name {
	case "h", "?":
		opts.Help = true
	case "i":
		opts.Interactive = true
	case "y":
		opts.Yes = true
	case "n":
		opts.DryRun = true
	case "V":
		opts.Version = true
	default:
		return applyLongFlag(opts, name, "", false)
	}
	return nil
}

func applyLongFlag(opts *Options, name, val string, hasEq bool) error {
	parseBool := func() (bool, error) {
		if !hasEq {
			return true, nil
		}
		switch strings.ToLower(val) {
		case "1", "t", "true", "yes":
			return true, nil
		case "0", "f", "false", "no":
			return false, nil
		default:
			return false, fmt.Errorf("invalid boolean value %q for --%s", val, name)
		}
	}
	b, err := parseBool()
	if err != nil {
		return err
	}

	switch name {
	case "help":
		opts.Help = b
	case "aur":
		opts.Aur = b
	case "flatpak":
		opts.Flatpak = b
	case "snap":
		opts.Snap = b
	case "pacman":
		opts.Pacman = b
	case "apt":
		opts.Apt = b
	case "dnf":
		opts.Dnf = b
	case "zypper":
		opts.Zypper = b
	case "apk":
		opts.Apk = b
	case "installer", "native":
		opts.Installer = b
	case "update":
		opts.UpdateTab = b
	case "interactive":
		opts.Interactive = b
	case "yes":
		opts.Yes = b
	case "dry-run":
		opts.DryRun = b
	case "sync":
		opts.Sync = b
	case "fzf":
		opts.Fzf = b
	case "full", "all":
		opts.FullClean = b
	case "bypass-omarchy-hook":
		opts.BypassOmarchyHook = b
	case "allow-root":
		opts.AllowRoot = b
	case "backends":
		opts.Backends = b
	case "version":
		opts.Version = b
	case "installed":
		opts.OnlyInstalled = b
	case "updates":
		opts.OnlyUpdates = b
	case "orphans":
		opts.OnlyOrphans = b
	case "explicit":
		opts.OnlyExplicit = b
	case "foreign":
		opts.OnlyForeign = b
	case "install", "remove", "upgrade", "info", "list", "reinstall", "reinstall-all":
		return fmt.Errorf("unknown flag --%s (did you mean subcommand %q? Try: rig %s ...)", name, name, name)
	default:
		return fmt.Errorf("unknown flag --%s\nRun 'rig --help' for available flags and commands", name)
	}
	return nil
}

func setValueFlag(opts *Options, name, val string) {
	switch name {
	case "tab":
		opts.Tab = strings.ToLower(strings.TrimSpace(val))
	case "variant":
		opts.Variant = strings.ToLower(strings.TrimSpace(val))
	case "source":
		opts.Source = strings.TrimSpace(val)
	case "search":
		opts.Search = val
	case "config":
		opts.ConfigPath = val
	}
}

func validateTab(tab string) error {
	switch strings.ToLower(strings.TrimSpace(tab)) {
	case "", "install", "remove", "updates", "repos":
		return nil
	default:
		return fmt.Errorf("invalid --tab %q (valid values: install, remove, updates, repos)", tab)
	}
}

func validateVariant(variant string) error {
	v := strings.ToLower(strings.TrimSpace(variant))
	if v == "" {
		return nil
	}
	for _, allowed := range config.UIVariants {
		if config.UIVariant(v) == allowed {
			return nil
		}
	}
	return fmt.Errorf("invalid --variant %q (valid values: modern, minimal, workbench, compact)", variant)
}

func resolveSubcommand(name string) (Command, bool) {
	switch name {
	case "install", "i", "add":
		return CmdInstall, true
	case "remove", "rm", "uninstall", "del":
		return CmdRemove, true
	case "update", "upgrade", "up":
		return CmdUpdate, true
	case "search", "find":
		return CmdSearch, true
	case "info", "show":
		return CmdInfo, true
	case "list", "ls":
		return CmdList, true
	case "orphans", "clean-orphans", "autoremove":
		return CmdOrphans, true
	case "clean-cache", "clean", "cache-clean":
		return CmdCleanCache, true
	case "reinstall":
		return CmdReinstall, true
	case "reinstall-all":
		return CmdReinstallAll, true
	case "repos", "repo":
		return CmdRepos, true
	case "pick":
		return CmdPick, true
	case "completion", "completions":
		return CmdCompletion, true
	case "__complete":
		return CmdComplete, true
	default:
		return "", false
	}
}

func findCompleteSubcommand(argv []string) int {
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if arg == "--" {
			return -1
		}
		if arg == "__complete" {
			return i
		}
		if strings.HasPrefix(arg, "--") {
			name := arg[2:]
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				continue
			}
			if valueFlags[name] {
				i++
			}
			continue
		}
		if strings.HasPrefix(arg, "-") && len(arg) > 1 {
			if valueFlags[arg[1:]] {
				i++
			}
			continue
		}
		return -1
	}
	return -1
}

func validateCommandArgs(opts Options) error {
	switch opts.Command {
	case CmdInstall:
		if len(opts.Args) == 0 && !opts.Interactive && !opts.Fzf {
			return fmt.Errorf("usage: rig install [options] <pkg...>")
		}
	case CmdRemove:
		if len(opts.Args) == 0 && !opts.Interactive && !opts.Fzf {
			return fmt.Errorf("usage: rig remove [options] <pkg...>")
		}
	case CmdReinstall:
		if len(opts.Args) == 0 && !opts.Interactive && !opts.Fzf {
			return fmt.Errorf("usage: rig reinstall [options] <pkg...>")
		}
	case CmdInfo:
		if len(opts.Args) == 0 && !opts.Interactive && !opts.Fzf {
			return fmt.Errorf("usage: rig info [options] <pkg...>")
		}
	case CmdCompletion:
		if len(opts.Args) != 1 {
			return fmt.Errorf("usage: rig completion <zsh|fish|bash|nushell>")
		}
		if _, ok := normalizeShellName(opts.Args[0]); !ok {
			return fmt.Errorf("unsupported shell %q (valid: zsh, fish, bash, nushell)", opts.Args[0])
		}
	case CmdSearch:
		if len(opts.Args) == 0 && opts.Source == "" && !opts.Aur && !opts.Flatpak && !opts.Snap &&
			!opts.Pacman && !opts.Apt && !opts.Dnf && !opts.Zypper && !opts.Apk &&
			!opts.OnlyInstalled && !opts.OnlyUpdates && !opts.OnlyOrphans && !opts.OnlyExplicit && !opts.OnlyForeign {
			return fmt.Errorf("usage: rig search [options] <query>")
		}
	case CmdRepos:
		if len(opts.Args) > 0 {
			sub := strings.ToLower(opts.Args[0])
			switch sub {
			case "list", "backups":
			case "rollback":
				if len(opts.Args) < 2 {
					return fmt.Errorf("usage: rig repos rollback <backup-id>")
				}
			default:
				return fmt.Errorf("unknown repos subcommand %q (valid: list, backups, rollback <id>)", opts.Args[0])
			}
		}
	}
	return nil
}
