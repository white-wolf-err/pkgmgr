package backend

import (
	"bufio"
	"context"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	// DefaultNetworkFallbackTarget is used when no distro mirror URL is configured or reachable from config.
	DefaultNetworkFallbackTarget = "archlinux.org:443"
	// DefaultNetworkTimeout is the per-probe TCP dial timeout.
	DefaultNetworkTimeout = 1500 * time.Millisecond
)

// NetProbeTarget describes the resolved remote endpoint for async connectivity checks.
type NetProbeTarget struct {
	Address     string
	Host        string
	Port        string
	DisplayHost string
	Source      string
}

// ProbeResult captures one non-blocking TCP connectivity check outcome.
type ProbeResult struct {
	CheckedAt time.Time
	Target    NetProbeTarget
	Latency   time.Duration
	Err       error
}

// NetProber performs asynchronous reachability checks against a target host:port.
type NetProber interface {
	Target() NetProbeTarget
	Probe(ctx context.Context) ProbeResult
}

// TCPProber connects via unprivileged TCP sockets using net.Dialer (never ICMP).
type TCPProber struct {
	target      NetProbeTarget
	timeout     time.Duration
	dialContext func(ctx context.Context, network, address string) (net.Conn, error)
}

// NewTCPProber returns a TCPProber with a safe positive timeout.
func NewTCPProber(target NetProbeTarget, timeout time.Duration) *TCPProber {
	if target.Address == "" {
		target, _ = NormalizeProbeTarget(DefaultNetworkFallbackTarget, "fallback")
	}
	if timeout <= 0 {
		timeout = DefaultNetworkTimeout
	}
	return &TCPProber{
		target:  target,
		timeout: timeout,
	}
}

// Target returns the endpoint probed by this TCPProber.
func (p *TCPProber) Target() NetProbeTarget {
	return p.target
}

// Probe executes a single TCP connect attempt honoring ctx cancellation and p.timeout.
func (p *TCPProber) Probe(ctx context.Context) ProbeResult {
	if ctx == nil {
		ctx = context.Background()
	}
	dialCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	dial := p.dialContext
	if dial == nil {
		d := &net.Dialer{Timeout: p.timeout}
		dial = d.DialContext
	}

	start := time.Now()
	conn, err := dial(dialCtx, "tcp", p.target.Address)
	latency := time.Since(start)
	if conn != nil {
		_ = conn.Close()
	}
	return ProbeResult{
		CheckedAt: time.Now(),
		Target:    p.target,
		Latency:   latency,
		Err:       err,
	}
}

// MirrorSearchPaths overrides system paths for unit tests.
type MirrorSearchPaths struct {
	PacmanConf      string
	PacmanMirror    string
	AptSourcesList  string
	AptSourcesDir   string
	DnfReposDir     string
	ZypperReposDir  string
	ApkRepositories string
}

// ResolveProbeTarget resolves the remote mirror host:port for connectivity checks.
// Precedence: explicit configuredHost -> configured pacman mirror -> active distro repo -> archlinux.org:443.
func ResolveProbeTarget(caps SystemCapabilities, configuredHost string) NetProbeTarget {
	return ResolveProbeTargetFromPaths(caps, configuredHost, MirrorSearchPaths{
		PacmanConf:      "/etc/pacman.conf",
		PacmanMirror:    "/etc/pacman.d/mirrorlist",
		AptSourcesList:  "/etc/apt/sources.list",
		AptSourcesDir:   "/etc/apt/sources.list.d",
		DnfReposDir:     "/etc/yum.repos.d",
		ZypperReposDir:  "/etc/zypp/repos.d",
		ApkRepositories: "/etc/apk/repositories",
	})
}

// ResolveProbeTargetFromPaths resolves a TCP probe target using explicit config/repo file paths.
func ResolveProbeTargetFromPaths(caps SystemCapabilities, configuredHost string, paths MirrorSearchPaths) NetProbeTarget {
	if t, ok := NormalizeProbeTarget(configuredHost, "config"); ok {
		return t
	}
	if caps.HasPacman || caps.IsArchBased() {
		if t, ok := resolvePacmanMirror(paths.PacmanConf, paths.PacmanMirror); ok {
			return t
		}
	}
	if caps.HasApt {
		if t, ok := resolveAptMirror(paths.AptSourcesList, paths.AptSourcesDir); ok {
			return t
		}
	}
	if caps.HasDnf {
		if t, ok := resolveRepoDirBaseURL(paths.DnfReposDir, "dnf"); ok {
			return t
		}
	}
	if caps.HasZypper {
		if t, ok := resolveRepoDirBaseURL(paths.ZypperReposDir, "zypper"); ok {
			return t
		}
	}
	if caps.HasApk {
		if t, ok := resolveApkMirror(paths.ApkRepositories); ok {
			return t
		}
	}
	// Try pacman files even when caps were partially initialized (e.g., tests).
	if paths.PacmanConf != "" || paths.PacmanMirror != "" {
		if t, ok := resolvePacmanMirror(paths.PacmanConf, paths.PacmanMirror); ok {
			return t
		}
	}
	t, _ := NormalizeProbeTarget(DefaultNetworkFallbackTarget, "fallback")
	return t
}

// NormalizeProbeTarget turns a URL, host, or host:port string into a canonical NetProbeTarget.
func NormalizeProbeTarget(raw, source string) (NetProbeTarget, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return NetProbeTarget{}, false
	}
	if strings.HasPrefix(s, "file://") || strings.HasPrefix(s, "/") {
		return NetProbeTarget{}, false
	}

	var host, port string
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return NetProbeTarget{}, false
		}
		host = u.Hostname()
		port = u.Port()
		if port == "" {
			switch strings.ToLower(u.Scheme) {
			case "http":
				port = "80"
			default:
				port = "443"
			}
		}
	} else {
		// Support host:port, [ipv6]:port, or bare hostname/ip.
		clean := s
		if strings.Contains(clean, "/") {
			clean, _, _ = strings.Cut(clean, "/")
		}
		if h, p, err := net.SplitHostPort(clean); err == nil {
			host = strings.Trim(h, "[]")
			port = p
		} else {
			host = strings.Trim(clean, "[]")
			port = "443"
		}
	}

	host = strings.TrimSpace(host)
	if host == "" || strings.ContainsAny(host, "$ \t\r\n") {
		return NetProbeTarget{}, false
	}
	if port == "" {
		port = "443"
	}

	return NetProbeTarget{
		Address:     net.JoinHostPort(host, port),
		Host:        host,
		Port:        port,
		DisplayHost: strings.ToUpper(host),
		Source:      source,
	}, true
}

func resolvePacmanMirror(confPath, fallbackMirrorlist string) (NetProbeTarget, bool) {
	seenIncludes := make(map[string]struct{})
	if confPath != "" {
		if data, err := os.ReadFile(confPath); err == nil {
			inRepoSection := false
			scanner := bufio.NewScanner(strings.NewReader(string(data)))
			for scanner.Scan() {
				line := trimComment(scanner.Text())
				if line == "" {
					continue
				}
				if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
					sec := strings.TrimSpace(line[1 : len(line)-1])
					inRepoSection = sec != "" && !strings.EqualFold(sec, "options")
					continue
				}
				if !inRepoSection {
					continue
				}
				k, v, ok := splitKeyEqVal(line)
				if !ok {
					continue
				}
				switch strings.ToLower(k) {
				case "server":
					if t, ok := NormalizeProbeTarget(v, "pacman.conf"); ok {
						return t, true
					}
				case "include":
					if t, ok := scanMirrorlistGlob(v, seenIncludes); ok {
						return t, true
					}
				}
			}
		}
	}
	if fallbackMirrorlist != "" {
		if t, ok := scanMirrorlistFile(fallbackMirrorlist, "mirrorlist"); ok {
			return t, true
		}
	}
	return NetProbeTarget{}, false
}

func scanMirrorlistGlob(pattern string, seen map[string]struct{}) (NetProbeTarget, bool) {
	matches, err := filepath.Glob(pattern)
	if err != nil || len(matches) == 0 {
		matches = []string{pattern}
	}
	sort.Strings(matches)
	for _, p := range matches {
		if _, done := seen[p]; done {
			continue
		}
		seen[p] = struct{}{}
		if t, ok := scanMirrorlistFile(p, "mirrorlist"); ok {
			return t, true
		}
	}
	return NetProbeTarget{}, false
}

func scanMirrorlistFile(path, source string) (NetProbeTarget, bool) {
	f, err := os.Open(path)
	if err != nil {
		return NetProbeTarget{}, false
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := trimComment(scanner.Text())
		if line == "" {
			continue
		}
		k, v, ok := splitKeyEqVal(line)
		if !ok {
			continue
		}
		if strings.EqualFold(k, "Server") {
			if t, ok := NormalizeProbeTarget(v, source); ok {
				return t, true
			}
		}
	}
	return NetProbeTarget{}, false
}

func resolveAptMirror(sourcesList, sourcesDir string) (NetProbeTarget, bool) {
	var candidates []string
	if sourcesList != "" {
		candidates = append(candidates, sourcesList)
	}
	if sourcesDir != "" {
		if entries, err := os.ReadDir(sourcesDir); err == nil {
			for _, e := range entries {
				if !e.IsDir() && (strings.HasSuffix(e.Name(), ".list") || strings.HasSuffix(e.Name(), ".sources")) {
					candidates = append(candidates, filepath.Join(sourcesDir, e.Name()))
				}
			}
		}
	}
	for _, p := range candidates {
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := trimComment(scanner.Text())
			if line == "" {
				continue
			}
			for _, field := range strings.Fields(line) {
				if strings.HasPrefix(field, "http://") || strings.HasPrefix(field, "https://") {
					if t, ok := NormalizeProbeTarget(field, "apt"); ok {
						_ = f.Close()
						return t, true
					}
				}
			}
		}
		_ = f.Close()
	}
	return NetProbeTarget{}, false
}

func resolveRepoDirBaseURL(dir, source string) (NetProbeTarget, bool) {
	if dir == "" {
		return NetProbeTarget{}, false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return NetProbeTarget{}, false
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".repo") {
			continue
		}
		f, err := os.Open(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		enabled := true
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := trimComment(scanner.Text())
			if line == "" {
				continue
			}
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				enabled = true
				continue
			}
			k, v, ok := splitKeyEqVal(line)
			if !ok {
				continue
			}
			if strings.EqualFold(k, "enabled") && (v == "0" || strings.EqualFold(v, "false")) {
				enabled = false
				continue
			}
			if !enabled {
				continue
			}
			kl := strings.ToLower(k)
			if kl == "baseurl" || kl == "mirrorlist" || kl == "metalink" {
				if t, ok := NormalizeProbeTarget(v, source); ok {
					_ = f.Close()
					return t, true
				}
			}
		}
		_ = f.Close()
	}
	return NetProbeTarget{}, false
}

func resolveApkMirror(repoFile string) (NetProbeTarget, bool) {
	if repoFile == "" {
		return NetProbeTarget{}, false
	}
	f, err := os.Open(repoFile)
	if err != nil {
		return NetProbeTarget{}, false
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := trimComment(scanner.Text())
		if line == "" {
			continue
		}
		if t, ok := NormalizeProbeTarget(line, "apk"); ok {
			return t, true
		}
	}
	return NetProbeTarget{}, false
}

func trimComment(s string) string {
	if idx := strings.IndexByte(s, '#'); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

func splitKeyEqVal(line string) (string, string, bool) {
	k, v, ok := strings.Cut(line, "=")
	if !ok {
		return "", "", false
	}
	return strings.TrimSpace(k), strings.TrimSpace(v), true
}
