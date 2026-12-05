// Package history stores transaction audit logs and configuration backups
// under $XDG_STATE_HOME/<app>.
package history

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/white-wolf-err/pkgmgr/internal/appmeta"
	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

// TxRecord represents one run, lifecycle event, or package transaction log entry.
type TxRecord struct {
	RunID       string    `json:"run_id,omitempty"`
	Event       string    `json:"event,omitempty"`
	Timestamp   time.Time `json:"timestamp"`
	Status      string    `json:"status,omitempty"`
	Operation   string    `json:"operation,omitempty"`
	Mode        string    `json:"mode"`
	Command     string    `json:"command"`
	Targets     []string  `json:"targets,omitempty"`
	Packages    []string  `json:"packages,omitempty"`
	Success     bool      `json:"success"`
	ExitCode    int       `json:"exit_code"`
	DurationMs  int64     `json:"duration_ms"`
	Signal      string    `json:"signal,omitempty"`
	ErrorDetail string    `json:"error,omitempty"`
}

// ActiveRunState persists metadata about a currently executing session or transaction
// so unexpected crashes / SIGKILL can be detected and logged on next startup.
type ActiveRunState struct {
	PID             int       `json:"pid"`
	SessionID       string    `json:"session_id"`
	RunID           string    `json:"run_id,omitempty"`
	Event           string    `json:"event"`
	StartedAt       time.Time `json:"started_at"`
	Operation       string    `json:"operation"`
	Mode            string    `json:"mode"`
	Command         string    `json:"command"`
	Targets         []string  `json:"targets,omitempty"`
	PlannedPackages []string  `json:"planned_packages,omitempty"`
	AppliedPackages []string  `json:"applied_packages,omitempty"`
}

// BackupManifest records metadata for an atomic config backup snapshot.
type BackupManifest struct {
	ID         string    `json:"id"`
	Timestamp  time.Time `json:"timestamp"`
	TargetPath string    `json:"target_path"`
	FileName   string    `json:"file_name"`
	Mode       uint32    `json:"mode"`
	SHA256     string    `json:"sha256"`
	Summary    string    `json:"summary"`
}

// Store manages audit logs and backup snapshots in $XDG_STATE_HOME/<app>.
type Store struct {
	dir string
	mu  sync.Mutex
}

// DefaultDir returns $XDG_STATE_HOME/<app>.
func DefaultDir() (string, error) {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, appmeta.Name), nil
}

// NewStore opens or prepares a history Store rooted at dir (or XDG default).
func NewStore(dir string) (*Store, error) {
	if dir == "" {
		var err error
		dir, err = DefaultDir()
		if err != nil {
			return nil, err
		}
	}
	return &Store{dir: dir}, nil
}

// LogPath returns the full path to history.log (structured JSONL audit log).
func (s *Store) LogPath() string {
	return filepath.Join(s.dir, "history.log")
}

// HumanLogPath returns the full path to operations.log (human-readable audit log).
func (s *Store) HumanLogPath() string {
	return filepath.Join(s.dir, "operations.log")
}

// ActiveRunPath returns the path to the crash-recovery active-run journal file.
func (s *Store) ActiveRunPath() string {
	return filepath.Join(s.dir, "active_run.json")
}

// BackupsDir returns the root directory storing timestamped configuration backups.
func (s *Store) BackupsDir() string {
	return filepath.Join(s.dir, "backups")
}

// AppendTx writes a single synced JSONL record to history.log and a matching
// human-readable entry to operations.log.
func (s *Store) AppendTx(rec TxRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	if rec.Timestamp.IsZero() {
		rec.Timestamp = time.Now()
	}
	if rec.Status == "" {
		if rec.Success {
			rec.Status = "success"
		} else {
			rec.Status = "failed"
		}
	}
	if rec.Event == "" {
		rec.Event = "tx_done"
	}

	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(s.LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(append(line, '\n'))
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if syncErr != nil {
		return syncErr
	}
	if closeErr != nil {
		return closeErr
	}

	if hf, err := os.OpenFile(s.HumanLogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
		_, _ = hf.WriteString(formatHumanRecord(rec) + "\n")
		_ = hf.Sync()
		_ = hf.Close()
	}
	return nil
}

func formatHumanRecord(rec TxRecord) string {
	ts := rec.Timestamp.Local().Format("2006-01-02 15:04:05 -0700")
	status := strings.ToUpper(rec.Status)
	if status == "" {
		if rec.Success {
			status = "SUCCESS"
		} else {
			status = "FAILED"
		}
	}
	op := rec.Operation
	if op == "" {
		op = rec.Event
	}
	parts := []string{fmt.Sprintf("[%s] [%s]", ts, status)}
	if op != "" {
		parts = append(parts, "op="+op)
	}
	if rec.Mode != "" {
		parts = append(parts, "mode="+rec.Mode)
	}
	if rec.DurationMs > 0 {
		parts = append(parts, fmt.Sprintf("dur=%.2fs", float64(rec.DurationMs)/1000.0))
	}
	if rec.ExitCode != 0 {
		parts = append(parts, fmt.Sprintf("exit=%d", rec.ExitCode))
	}
	if rec.Signal != "" {
		parts = append(parts, "signal="+rec.Signal)
	}
	if len(rec.Targets) > 0 {
		parts = append(parts, "targets=["+strings.Join(rec.Targets, ", ")+"]")
	}
	if len(rec.Packages) > 0 {
		parts = append(parts, "packages=["+strings.Join(rec.Packages, ", ")+"]")
	}
	if rec.Command != "" {
		parts = append(parts, fmt.Sprintf("cmd=%q", rec.Command))
	}
	if rec.ErrorDetail != "" {
		parts = append(parts, fmt.Sprintf("err=%q", rec.ErrorDetail))
	}
	return strings.Join(parts, " | ")
}

// ReadRecent reads up to limit history records from history.log sorted newest-first.
func (s *Store) ReadRecent(limit int) ([]TxRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	f, err := os.Open(s.LogPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()

	var all []TxRecord
	sc := bufio.NewScanner(f)
	buf := make([]byte, 0, 16*1024)
	sc.Buffer(buf, 512*1024)
	for sc.Scan() {
		raw := strings.TrimSpace(sc.Text())
		if raw == "" {
			continue
		}
		var rec TxRecord
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			continue
		}
		all = append(all, rec)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}

	// Reverse newest-first.
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	if limit > 0 && len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// WriteActiveRun atomically persists active run state for crash recovery.
func (s *Store) WriteActiveRun(state ActiveRunState) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.dir, ".active_run-*.tmp")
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
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return err
	}
	_ = tmp.Chmod(0o600)
	_ = tmp.Sync()
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.ActiveRunPath()); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// ClearActiveRun removes the active-run marker cleanly.
func (s *Store) ClearActiveRun() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := os.Remove(s.ActiveRunPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// ReconcileStaleRuns checks if a prior instance crashed or was killed (SIGKILL)
// mid-run or mid-session and logs an explicit recovery record before clearing the marker.
func (s *Store) ReconcileStaleRuns() error {
	s.mu.Lock()
	raw, err := os.ReadFile(s.ActiveRunPath())
	s.mu.Unlock()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}

	var st ActiveRunState
	if err := json.Unmarshal(raw, &st); err != nil {
		_ = s.ClearActiveRun()
		return nil
	}
	if st.PID != 0 && st.PID != os.Getpid() && isProcessAlive(st.PID) {
		return nil
	}

	now := time.Now()
	dur := int64(0)
	if !st.StartedAt.IsZero() {
		dur = now.Sub(st.StartedAt).Milliseconds()
	}
	pkgs := st.AppliedPackages
	if len(pkgs) == 0 {
		pkgs = st.PlannedPackages
	}
	ev := "tx_done"
	if st.RunID == "" {
		ev = "session_end"
	}
	err = s.AppendTx(TxRecord{
		RunID:       st.RunID,
		Event:       ev,
		Timestamp:   now,
		Status:      "crashed",
		Operation:   st.Operation,
		Mode:        st.Mode,
		Command:     st.Command,
		Targets:     st.Targets,
		Packages:    pkgs,
		Success:     false,
		ExitCode:    -1,
		DurationMs:  dur,
		Signal:      "SIGKILL/CRASH",
		ErrorDetail: fmt.Sprintf("previous process (pid %d) exited unexpectedly without clean shutdown", st.PID),
	})
	_ = s.ClearActiveRun()
	return err
}

// SaveBackup snapshots targetPath into a timestamped backup directory with a SHA-256 manifest.
func (s *Store) SaveBackup(targetPath, summary string, maxKeep int) (BackupManifest, string, error) {
	content, err := os.ReadFile(targetPath)
	if err != nil {
		return BackupManifest{}, "", err
	}
	info, err := os.Stat(targetPath)
	if err != nil {
		return BackupManifest{}, "", err
	}

	now := time.Now().UTC()
	id := now.Format("20060102-150405.000000")
	backupDir := filepath.Join(s.BackupsDir(), id)
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		return BackupManifest{}, "", err
	}

	fileName := filepath.Base(targetPath)
	dataPath := filepath.Join(backupDir, fileName)
	if err := os.WriteFile(dataPath, content, 0o600); err != nil {
		return BackupManifest{}, "", err
	}

	sum := sha256.Sum256(content)
	manifest := BackupManifest{
		ID:         id,
		Timestamp:  now,
		TargetPath: targetPath,
		FileName:   fileName,
		Mode:       uint32(info.Mode().Perm()),
		SHA256:     hex.EncodeToString(sum[:]),
		Summary:    summary,
	}
	rawManifest, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return BackupManifest{}, "", err
	}
	if err := os.WriteFile(filepath.Join(backupDir, "manifest.json"), rawManifest, 0o600); err != nil {
		return BackupManifest{}, "", err
	}

	if maxKeep > 0 {
		s.pruneBackups(maxKeep)
	}
	return manifest, backupDir, nil
}

// ListBackups returns all valid stored backups sorted newest-first.
func (s *Store) ListBackups() ([]backend.BackupEntry, error) {
	entries, err := os.ReadDir(s.BackupsDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}

	var out []backend.BackupEntry
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(s.BackupsDir(), entry.Name(), "manifest.json"))
		if err != nil {
			continue
		}
		var m BackupManifest
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		out = append(out, backend.BackupEntry{
			ID:         m.ID,
			Timestamp:  m.Timestamp.Local().Format("2006-01-02 15:04:05"),
			TargetPath: m.TargetPath,
			Summary:    m.Summary,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// LoadBackup reads and SHA-256-verifies a stored backup snapshot.
func (s *Store) LoadBackup(backupID string) (BackupManifest, []byte, error) {
	backupDir := filepath.Join(s.BackupsDir(), filepath.Base(backupID))
	rawManifest, err := os.ReadFile(filepath.Join(backupDir, "manifest.json"))
	if err != nil {
		return BackupManifest{}, nil, err
	}
	var m BackupManifest
	if err := json.Unmarshal(rawManifest, &m); err != nil {
		return BackupManifest{}, nil, err
	}
	content, err := os.ReadFile(filepath.Join(backupDir, filepath.Base(m.FileName)))
	if err != nil {
		return BackupManifest{}, nil, err
	}
	sum := sha256.Sum256(content)
	if hex.EncodeToString(sum[:]) != m.SHA256 {
		return BackupManifest{}, nil, fmt.Errorf("backup %s failed sha256 integrity check", backupID)
	}
	return m, content, nil
}

// SaveBackupSnapshot satisfies backend.BackupStore without exposing BackupManifest in backend.
func (s *Store) SaveBackupSnapshot(targetPath, summary string, maxBackups int) (string, string, error) {
	m, path, err := s.SaveBackup(targetPath, summary, maxBackups)
	return m.ID, path, err
}

// LoadBackupBytes satisfies backend.BackupStore without exposing BackupManifest in backend.
func (s *Store) LoadBackupBytes(backupID string) (backend.BackupEntry, []byte, error) {
	m, content, err := s.LoadBackup(backupID)
	if err != nil {
		return backend.BackupEntry{}, nil, err
	}
	return backend.BackupEntry{
		ID:         m.ID,
		Timestamp:  m.Timestamp.Local().Format("2006-01-02 15:04:05"),
		TargetPath: m.TargetPath,
		Summary:    m.Summary,
	}, content, nil
}

func (s *Store) pruneBackups(maxKeep int) {
	entries, err := os.ReadDir(s.BackupsDir())
	if err != nil || len(entries) <= maxKeep {
		return
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	for i := 0; i < len(names)-maxKeep; i++ {
		_ = os.RemoveAll(filepath.Join(s.BackupsDir(), names[i]))
	}
}
