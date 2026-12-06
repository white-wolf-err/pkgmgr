package backend

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNormalizeProbeTarget(t *testing.T) {
	cases := []struct {
		raw      string
		wantOK   bool
		wantAddr string
		wantDisp string
	}{
		{"https://pkgs.omarchy.org/stable/$arch", true, "pkgs.omarchy.org:443", "PKGS.OMARCHY.ORG"},
		{"http://mirror.example.org/$repo/os/$arch", true, "mirror.example.org:80", "MIRROR.EXAMPLE.ORG"},
		{"http://mirror.example.org:8080/archlinux", true, "mirror.example.org:8080", "MIRROR.EXAMPLE.ORG"},
		{"archlinux.org", true, "archlinux.org:443", "ARCHLINUX.ORG"},
		{"archlinux.org:443", true, "archlinux.org:443", "ARCHLINUX.ORG"},
		{"[2001:db8::1]:8443", true, "[2001:db8::1]:8443", "2001:DB8::1"},
		{"file:///var/cache/localrepo", false, "", ""},
		{"", false, "", ""},
	}
	for _, tc := range cases {
		got, ok := NormalizeProbeTarget(tc.raw, "test")
		if ok != tc.wantOK {
			t.Fatalf("NormalizeProbeTarget(%q) ok=%v, want %v", tc.raw, ok, tc.wantOK)
		}
		if !ok {
			continue
		}
		if got.Address != tc.wantAddr || got.DisplayHost != tc.wantDisp {
			t.Fatalf("NormalizeProbeTarget(%q) = %+v, want addr=%q disp=%q", tc.raw, got, tc.wantAddr, tc.wantDisp)
		}
	}
}

func TestResolveProbeTargetFromPaths(t *testing.T) {
	dir := t.TempDir()
	mirrorlist := filepath.Join(dir, "mirrorlist")
	if err := os.WriteFile(mirrorlist, []byte("# comment\nServer = https://geo.mirror.pkgbuild.com/$repo/os/$arch\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pacmanConf := filepath.Join(dir, "pacman.conf")
	if err := os.WriteFile(pacmanConf, []byte("[options]\n[local]\nServer = file:///srv/repo\n[core]\nInclude = "+mirrorlist+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	got := ResolveProbeTargetFromPaths(SystemCapabilities{HasPacman: true}, "", MirrorSearchPaths{
		PacmanConf:   pacmanConf,
		PacmanMirror: mirrorlist,
	})
	if got.Address != "geo.mirror.pkgbuild.com:443" || got.Source != "mirrorlist" {
		t.Fatalf("pacman include resolution = %+v", got)
	}

	// Explicit config override wins over files.
	override := ResolveProbeTargetFromPaths(SystemCapabilities{HasPacman: true}, "1.1.1.1:443", MirrorSearchPaths{
		PacmanConf:   pacmanConf,
		PacmanMirror: mirrorlist,
	})
	if override.Address != "1.1.1.1:443" || override.Source != "config" {
		t.Fatalf("config override = %+v", override)
	}

	// Fallback when no files exist.
	fb := ResolveProbeTargetFromPaths(SystemCapabilities{}, "", MirrorSearchPaths{})
	if fb.Address != DefaultNetworkFallbackTarget || fb.Source != "fallback" {
		t.Fatalf("fallback = %+v", fb)
	}

	// APT and APK non-Arch resolution.
	aptList := filepath.Join(dir, "sources.list")
	if err := os.WriteFile(aptList, []byte("# deb cdrom:\ndeb http://deb.debian.org/debian bookworm main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	aptGot := ResolveProbeTargetFromPaths(SystemCapabilities{HasApt: true}, "", MirrorSearchPaths{AptSourcesList: aptList})
	if aptGot.Address != "deb.debian.org:80" || aptGot.Source != "apt" {
		t.Fatalf("apt resolution = %+v", aptGot)
	}

	apkRepos := filepath.Join(dir, "repositories")
	if err := os.WriteFile(apkRepos, []byte("/media/cdrom/apks\nhttps://dl-cdn.alpinelinux.org/alpine/edge/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	apkGot := ResolveProbeTargetFromPaths(SystemCapabilities{HasApk: true}, "", MirrorSearchPaths{ApkRepositories: apkRepos})
	if apkGot.Address != "dl-cdn.alpinelinux.org:443" || apkGot.Source != "apk" {
		t.Fatalf("apk resolution = %+v", apkGot)
	}
}

func TestTCPProberSuccessFailureAndCancel(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	addr := ln.Addr().String()
	target, ok := NormalizeProbeTarget(addr, "test")
	if !ok {
		t.Fatalf("failed to normalize %q", addr)
	}
	prober := NewTCPProber(target, 500*time.Millisecond)
	res := prober.Probe(context.Background())
	if res.Err != nil {
		t.Fatalf("expected successful local TCP probe, got err: %v", res.Err)
	}
	if res.Latency < 0 || res.Target.Address != addr {
		t.Fatalf("unexpected probe result: %+v", res)
	}

	// Close listener -> connection refused failure.
	_ = ln.Close()
	<-acceptDone
	failRes := prober.Probe(context.Background())
	if failRes.Err == nil {
		t.Fatalf("expected failure against closed listener")
	}

	// Cancelled context returns promptly with context.Canceled.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelRes := prober.Probe(cctx)
	if cancelRes.Err == nil {
		t.Fatalf("expected error on cancelled context")
	}
}
