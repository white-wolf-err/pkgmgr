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
