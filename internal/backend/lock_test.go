package backend

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCheckPIDOrAdvisoryLockFileIgnoresIdleAndStaleFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zypp.pid")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if info := CheckPIDOrAdvisoryLockFile(path); info.Locked {
		t.Fatalf("empty idle pid/lock file must not report locked: %+v", info)
	}
	if err := os.WriteFile(path, []byte("99999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if info := CheckPIDOrAdvisoryLockFile(path); info.Locked {
		t.Fatalf("stale dead pid file must not report locked: %+v", info)
	}
	if err := os.WriteFile(path, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if info := CheckPIDOrAdvisoryLockFile(path); !info.Locked || info.HolderPID != os.Getpid() {
		t.Fatalf("live pid file must report locked with holder PID=%d, got %+v", os.Getpid(), info)
	}
}

func TestCheckAdvisoryLockFileIgnoresPersistentUnlockedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apt-lock")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if info := CheckAdvisoryLockFile(path); info.Locked {
		t.Fatalf("persistent unlocked lock file reported as held: %+v", info)
	}
}

func TestCheckAdvisoryLockFileDetectsHeldLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apt-lock")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	if err := unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	defer unix.Flock(int(file.Fd()), unix.LOCK_UN)

	info := CheckAdvisoryLockFile(path)
	if !info.Locked {
		t.Fatal("held advisory lock was not detected")
	}
	if info.HolderPID != os.Getpid() {
		t.Fatalf("holder PID = %d, want %d", info.HolderPID, os.Getpid())
	}
}

func TestHelpersOmarchyAndFileList(t *testing.T) {
	count, bins := ParseInstalledFileList("/usr/bin/rg\n/sbin/ldconfig\n/usr/sbin/useradd\n/usr/share/doc/\n")
	if count != 3 || len(bins) != 3 || bins[1] != "ldconfig" {
		t.Fatalf("expected 3 files and 3 bins incl /sbin/ldconfig, got count=%d bins=%v", count, bins)
	}

	if !TransactionUsesArchUpgrade("pacman", nil, true) {
		t.Fatal("expected sysUpgrade=true on pacman to trigger Omarchy guard")
	}
	if TransactionUsesArchUpgrade("pacman", []TxAction{{Op: OpUpgrade, Pkg: Package{Key: PkgKey{Backend: "aur", Name: "yay-bin"}}}}, false) {
		t.Fatal("AUR-only OpUpgrade uses yay -S (not -Syu) and should not trigger pacman -Syu guard")
	}
	if !TransactionUsesArchUpgrade("pacman", []TxAction{{Op: OpUpgrade, Pkg: Package{Key: PkgKey{Backend: "pacman", Name: "bash"}}}}, false) {
		t.Fatal("pacman OpUpgrade uses -Syu and must trigger Omarchy guard")
	}

	bypassed := WithOmarchyBypass([]CommandSpec{{Name: "pacman"}, {Name: "flatpak"}, {Name: "yay"}})
	if !bypassed[0].BypassOmarchyGuard || bypassed[1].BypassOmarchyGuard || !bypassed[2].BypassOmarchyGuard {
		t.Fatalf("unexpected WithOmarchyBypass flags: %+v", bypassed)
	}
}
