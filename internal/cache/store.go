// Package cache provides an atomic stale-while-revalidate GOB catalog cache
// under $XDG_CACHE_HOME/<app>.
package cache

import (
	"encoding/gob"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/white-wolf-err/pkgmgr/internal/appmeta"
	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

const currentSchemaVersion = 5

// CatalogSnapshot represents a cached package catalog and update state.
type CatalogSnapshot struct {
	SchemaVersion int
	CreatedAt     time.Time
	DistroID      string
	RepoOrder     []string
	Repos         []backend.RepoInfo
	Available     []backend.Package
	Installed     []backend.Package
	Updates       []backend.UpdateItem
}

// IsFresh reports whether the snapshot is within the configured TTL.
func (s CatalogSnapshot) IsFresh(ttl time.Duration, now time.Time) bool {
	if s.SchemaVersion != currentSchemaVersion || s.CreatedAt.IsZero() {
		return false
	}
	return now.Sub(s.CreatedAt) < ttl
}

// Store reads and writes versioned catalog snapshots atomically.
type Store struct {
	dir    string
	envKey string
}

// DefaultDir returns $XDG_CACHE_HOME/<app>.
func DefaultDir() (string, error) {
	base := os.Getenv("XDG_CACHE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".cache")
	}
	return filepath.Join(base, appmeta.Name), nil
}

// NewStore returns a cache Store rooted at dir (or XDG default when dir is empty).
func NewStore(dir string) (*Store, error) {
	return NewStoreForDistro(dir, "")
}

// NewStoreForDistro returns a cache Store keyed by distroID so shared $HOME directories
// (such as host + Distrobox containers) never overwrite each other's catalog snapshot.
func NewStoreForDistro(dir, distroID string) (*Store, error) {
	if dir == "" {
		var err error
		dir, err = DefaultDir()
		if err != nil {
			return nil, err
		}
	}
	return &Store{dir: dir, envKey: sanitizeEnvKey(distroID)}, nil
}

func sanitizeEnvKey(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range raw {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Dir returns the cache root directory.
func (s *Store) Dir() string {
	return s.dir
}

// CheckupdatesDBDir returns the isolated checkupdates database directory inside the user cache.
func (s *Store) CheckupdatesDBDir() string {
	return filepath.Join(s.dir, "checkup-db")
}

func (s *Store) snapshotPath() string {
	if s.envKey != "" {
		return filepath.Join(s.dir, "catalog-"+s.envKey+".gob")
	}
	return filepath.Join(s.dir, "catalog.gob")
}

// Load reads the persisted catalog snapshot, returning ok=false on missing or schema-mismatched files.
func (s *Store) Load() (CatalogSnapshot, bool, error) {
	f, err := os.Open(s.snapshotPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return CatalogSnapshot{}, false, nil
		}
		return CatalogSnapshot{}, false, err
	}
	defer f.Close()

	var snap CatalogSnapshot
	if err := gob.NewDecoder(f).Decode(&snap); err != nil {
		return CatalogSnapshot{}, false, nil
	}
	if snap.SchemaVersion != currentSchemaVersion {
		return CatalogSnapshot{}, false, nil
	}
	return snap, true, nil
}

// Save writes snap atomically using a temporary file inside the 0700 cache dir.
func (s *Store) Save(snap CatalogSnapshot) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	snap.SchemaVersion = currentSchemaVersion
	if snap.CreatedAt.IsZero() {
		snap.CreatedAt = time.Now().UTC()
	}

	tmp, err := os.CreateTemp(s.dir, ".catalog-*.gob.tmp")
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

	if err := gob.NewEncoder(tmp).Encode(snap); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.snapshotPath()); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// Invalidate deletes the cached catalog snapshot if present.
func (s *Store) Invalidate() error {
	err := os.Remove(s.snapshotPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
