// Package history stores transaction audit logs and configuration backups
// under $XDG_STATE_HOME/<app>.
package history

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/white-wolf-err/pkgmgr/internal/appmeta"
	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

// TxRecord represents one completed or failed package transaction entry.
type TxRecord struct {
	Timestamp   time.Time `json:"timestamp"`
	Mode        string    `json:"mode"`
	Command     string    `json:"command"`
	Targets     []string  `json:"targets,omitempty"`
	Success     bool      `json:"success"`
	ExitCode    int       `json:"exit_code"`
	DurationMs  int64     `json:"duration_ms"`
	ErrorDetail string    `json:"error,omitempty"`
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

// LogPath returns the full path to history.log.
func (s *Store) LogPath() string {
	return filepath.Join(s.dir, "history.log")
}

// BackupsDir returns the root directory storing timestamped configuration backups.
func (s *Store) BackupsDir() string {
	return filepath.Join(s.dir, "backups")
}

// AppendTx writes a single JSONL record to history.log.
func (s *Store) AppendTx(rec TxRecord) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	if rec.Timestamp.IsZero() {
		rec.Timestamp = time.Now().UTC()
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return err
	}

	f, err := os.OpenFile(s.LogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	_, err = f.Write(append(line, '\n'))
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
