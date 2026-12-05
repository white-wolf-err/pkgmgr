package backend

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// LockInfo describes an active or stale package database lock file.
type LockInfo struct {
	Path       string
	Locked     bool
	HolderPID  int
	HolderComm string
}

// Summary formats a clear user-facing explanation of the detected database lock.
func (l LockInfo) Summary() string {
	if !l.Locked {
		return ""
	}
	if l.HolderPID > 0 {
		return fmt.Sprintf("Database lock %s is held by %s (PID %d)", l.Path, l.HolderComm, l.HolderPID)
	}
	return fmt.Sprintf("Database lock %s exists (another package operation may be running)", l.Path)
}

// CheckLockFile checks whether lockPath exists and inspects /proc for any live holder.
// It never removes lock files automatically.
func CheckLockFile(lockPath string) LockInfo {
	info := LockInfo{Path: lockPath}
	if _, err := os.Stat(lockPath); err != nil {
		return info
	}
	info.Locked = true

	pid, comm := findLockHolder("/proc", lockPath, []string{"pacman", "paru", "yay", "pamac", "checkupdates"})
	info.HolderPID = pid
	info.HolderComm = comm
	return info
}

func findLockHolder(procRoot, lockPath string, knownComms []string) (int, string) {
	cleanTarget, err := filepath.EvalSymlinks(lockPath)
	if err != nil {
		cleanTarget = filepath.Clean(lockPath)
	}

	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return 0, ""
	}

	var fallbackPID int
	var fallbackComm string

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}

		commBytes, err := os.ReadFile(filepath.Join(procRoot, entry.Name(), "comm"))
		if err != nil {
			continue
		}
		comm := strings.TrimSpace(string(commBytes))

		fdDir := filepath.Join(procRoot, entry.Name(), "fd")
		if fds, err := os.ReadDir(fdDir); err == nil {
			for _, fd := range fds {
				target, err := os.Readlink(filepath.Join(fdDir, fd.Name()))
				if err != nil {
					continue
				}
				if target == lockPath || target == cleanTarget {
					return pid, comm
				}
			}
		}

		if fallbackPID == 0 {
			for _, known := range knownComms {
				if comm == known {
					fallbackPID = pid
					fallbackComm = comm
					break
				}
			}
		}
	}
	return fallbackPID, fallbackComm
}
