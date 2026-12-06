package backend

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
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

	pid, comm := findLockHolder("/proc", lockPath, []string{"pacman", "paru", "yay", "pamac", "checkupdates", "dnf", "dnf5", "rpm"})
	info.HolderPID = pid
	info.HolderComm = comm
	return info
}

// CheckAdvisoryLockFile reports whether a Linux advisory lock is held on path.
// Unlike sentinel locks, advisory lock files commonly remain after the holder exits.
func CheckAdvisoryLockFile(lockPath string) LockInfo {
	info := LockInfo{Path: lockPath}
	var fileStat unix.Stat_t
	if err := unix.Stat(lockPath, &fileStat); err != nil {
		return info
	}
	devices := resolveLockDeviceIDs(lockPath, fileStat)
	locks, err := os.ReadFile("/proc/locks")
	if err != nil {
		return info
	}

	for _, line := range strings.Split(string(locks), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[1] == "->" {
			continue
		}
		for i, field := range fields {
			if i == 0 || !matchesAnyDevice(field, devices) {
				continue
			}
			info.Locked = true
			if pid, err := strconv.Atoi(fields[i-1]); err == nil && pid > 0 {
				info.HolderPID = pid
				if comm, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "comm")); err == nil {
					info.HolderComm = strings.TrimSpace(string(comm))
				}
			}
			return info
		}
	}
	return info
}

// CheckPIDOrAdvisoryLockFile reports whether path has an active advisory lock
// in /proc/locks or contains the PID of a live process in /proc. Persistent
// zero-byte or stale PID files (such as idle /var/run/zypp.pid) are ignored.
func CheckPIDOrAdvisoryLockFile(lockPath string) LockInfo {
	if info := CheckAdvisoryLockFile(lockPath); info.Locked {
		return info
	}
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return LockInfo{Path: lockPath}
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return LockInfo{Path: lockPath}
	}
	commBytes, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "comm"))
	if err != nil {
		return LockInfo{Path: lockPath}
	}
	return LockInfo{
		Path:       lockPath,
		Locked:     true,
		HolderPID:  pid,
		HolderComm: strings.TrimSpace(string(commBytes)),
	}
}

func matchesAnyDevice(field string, devices []string) bool {
	for _, dev := range devices {
		if field == dev {
			return true
		}
	}
	return false
}

// resolveLockDeviceIDs returns both stat(2).st_dev and the underlying mount
// superblock device from /proc/self/mountinfo because Btrfs subvolumes expose
// an anonymous virtual st_dev in stat(2) while /proc/locks records s_dev.
func resolveLockDeviceIDs(lockPath string, fileStat unix.Stat_t) []string {
	primary := fmt.Sprintf("%02x:%02x:%d", unix.Major(uint64(fileStat.Dev)), unix.Minor(uint64(fileStat.Dev)), fileStat.Ino)
	out := []string{primary}

	mountinfo, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return out
	}
	absPath, err := filepath.Abs(lockPath)
	if err != nil {
		absPath = filepath.Clean(lockPath)
	}
	if resolved, err := filepath.EvalSymlinks(absPath); err == nil {
		absPath = resolved
	}

	bestLen := -1
	bestDev := ""
	for _, line := range strings.Split(string(mountinfo), "\n") {
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		mountPoint := unescapeMountinfoField(fields[4])
		if mountPoint == "" {
			continue
		}
		if mountPoint != "/" && absPath != mountPoint && !strings.HasPrefix(absPath, mountPoint+"/") {
			continue
		}
		if len(mountPoint) > bestLen {
			majStr, minStr, ok := strings.Cut(fields[2], ":")
			if !ok {
				continue
			}
			maj, err1 := strconv.ParseUint(majStr, 10, 32)
			min, err2 := strconv.ParseUint(minStr, 10, 32)
			if err1 == nil && err2 == nil {
				bestLen = len(mountPoint)
				bestDev = fmt.Sprintf("%02x:%02x:%d", maj, min, fileStat.Ino)
			}
		}
	}
	if bestDev != "" && bestDev != primary {
		out = append(out, bestDev)
	}
	return out
}

func unescapeMountinfoField(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	replacer := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	return replacer.Replace(s)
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
