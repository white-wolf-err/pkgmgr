package history

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackupSaveListVerify(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "state"))
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	target := filepath.Join(dir, "pacman.conf")
	orig := []byte("[core]\nInclude = /etc/pacman.d/mirrorlist\n")
	if err := os.WriteFile(target, orig, 0o644); err != nil {
		t.Fatalf("write target: %v", err)
	}

	manifest, _, err := store.SaveBackup(target, "reorder repos", 5)
	if err != nil {
		t.Fatalf("SaveBackup failed: %v", err)
	}

	list, err := store.ListBackups()
	if err != nil || len(list) != 1 || list[0].ID != manifest.ID {
		t.Fatalf("unexpected backup list: %#v err=%v", list, err)
	}

	_, data, err := store.LoadBackup(manifest.ID)
	if err != nil || string(data) != string(orig) {
		t.Fatalf("LoadBackup failed: err=%v data=%q", err, string(data))
	}
}
