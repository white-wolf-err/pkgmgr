package backend

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"strings"
)

// OSRelease captures host distribution metadata parsed from /etc/os-release.
type OSRelease struct {
	ID         string
	Name       string
	PrettyName string
	IDLike     []string
}

// SystemCapabilities summarizes OS identity and already-installed package tools.
// Tool detection never installs missing dependencies.
type SystemCapabilities struct {
	OS              OSRelease
	HasPacman       bool
	HasPacmanConf   bool
	HasExpac        bool
	HasCheckupdates bool
	HasPaccache     bool
	HasParu         bool
	HasYay          bool
	HasMakepkg      bool
	HasGit          bool
	HasFlatpak      bool
	HasApt          bool
	HasDpkgQuery    bool
	HasAptMark      bool
	HasDnf          bool
	DnfBinary       string
	HasRpm          bool
	HasZypper       bool
	HasSnap         bool
	HasApk          bool
	HasSudo         bool
	HasDoas         bool
	HasPkexec       bool
	HasNotifySend   bool
	DBusAvailable   bool
	HasOmarchyGuard bool
}

// IsArchBased reports whether the host OS is Arch Linux or an Arch derivative
// (e.g., Omarchy, CachyOS, EndeavourOS, Manjaro, Garuda) or provides pacman.
func (c SystemCapabilities) IsArchBased() bool {
	if c.OS.ID == "arch" || c.HasPacman {
		return true
	}
	for _, like := range c.OS.IDLike {
		if like == "arch" {
			return true
		}
	}
	return false
}

// ParseOSRelease parses key=value pairs from an os-release stream.
func ParseOSRelease(r io.Reader) OSRelease {
	var out OSRelease
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		v = strings.Trim(v, `"'`)
		switch k {
		case "ID":
			out.ID = strings.ToLower(v)
		case "NAME":
			out.Name = v
		case "PRETTY_NAME":
			out.PrettyName = v
		case "ID_LIKE":
			out.IDLike = strings.Fields(strings.ToLower(v))
		}
	}
	if out.PrettyName == "" {
		if out.Name != "" {
			out.PrettyName = out.Name
		} else {
			out.PrettyName = "Linux"
		}
	}
	return out
}

// DetectSystem inspects /etc/os-release and probes installed system binaries.
func DetectSystem() SystemCapabilities {
	var caps SystemCapabilities
	if f, err := os.Open("/etc/os-release"); err == nil {
		defer f.Close()
		caps.OS = ParseOSRelease(f)
	} else {
		caps.OS = OSRelease{ID: "linux", Name: "Linux", PrettyName: "Linux"}
	}

	hasBin := func(name string) bool {
		_, err := exec.LookPath(name)
		return err == nil
	}

	caps.HasPacman = hasBin("pacman")
	caps.HasPacmanConf = hasBin("pacman-conf")
	caps.HasExpac = hasBin("expac")
	caps.HasCheckupdates = hasBin("checkupdates")
	caps.HasPaccache = hasBin("paccache")
	caps.HasParu = hasBin("paru")
	caps.HasYay = hasBin("yay")
	caps.HasMakepkg = hasBin("makepkg")
	caps.HasGit = hasBin("git")
	caps.HasFlatpak = hasBin("flatpak")
	caps.HasDpkgQuery = hasBin("dpkg-query")
	caps.HasAptMark = hasBin("apt-mark")
	caps.HasApt = hasBin("apt-get") && hasBin("apt-cache") && caps.HasDpkgQuery
	if hasBin("dnf5") {
		caps.HasDnf = true
		caps.DnfBinary = "dnf5"
	} else if hasBin("dnf") {
		caps.HasDnf = true
		caps.DnfBinary = "dnf"
	}
	caps.HasRpm = hasBin("rpm")
	caps.HasZypper = hasBin("zypper")
	caps.HasSnap = hasBin("snap")
	caps.HasApk = hasBin("apk")
	caps.HasSudo = hasBin("sudo")
	caps.HasDoas = hasBin("doas")
	caps.HasPkexec = hasBin("pkexec")
	hasOmarchyHook := fileExists("/etc/pacman.d/hooks/00-omarchy-update-guard.hook") ||
		fileExists("/usr/share/libalpm/hooks/00-omarchy-update-guard.hook")
	caps.HasOmarchyGuard = caps.HasPacman && hasOmarchyHook && (hasBin("omarchy-update-pacman-guard") || hasBin("omarchy"))
	caps.HasNotifySend = hasBin("notify-send")
	caps.DBusAvailable = os.Getenv("DBUS_SESSION_BUS_ADDRESS") != ""
	return caps
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
