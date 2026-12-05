package cache

import (
	"testing"
	"time"

	"github.com/white-wolf-err/pkgmgr/internal/backend"
)

func TestStoreSaveLoadInvalidate(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	_, ok, err := store.Load()
	if err != nil || ok {
		t.Fatalf("expected missing cache ok=false err=nil, got ok=%v err=%v", ok, err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	want := CatalogSnapshot{
		CreatedAt: now,
		DistroID:  "omarchy",
		RepoOrder: []string{"omarchy", "core", "extra"},
		Available: []backend.Package{
			{Key: backend.PkgKey{Backend: "pacman", Repo: "omarchy", Scope: "system", Name: "firefox"}, Version: "161.0.1-1"},
		},
	}
	if err := store.Save(want); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	got, ok, err := store.Load()
	if err != nil || !ok {
		t.Fatalf("Load failed: ok=%v err=%v", ok, err)
	}
	if len(got.Available) != 1 || got.Available[0].Key.Repo != "omarchy" {
		t.Fatalf("unexpected cached packages: %+v", got.Available)
	}
	if !got.IsFresh(time.Hour, now.Add(30*time.Minute)) {
		t.Fatalf("expected snapshot to be fresh")
	}
	if got.IsFresh(time.Hour, now.Add(2*time.Hour)) {
		t.Fatalf("expected snapshot to be stale")
	}

	if err := store.Invalidate(); err != nil {
		t.Fatalf("Invalidate failed: %v", err)
	}
	_, ok, _ = store.Load()
	if ok {
		t.Fatalf("expected cache gone after Invalidate")
	}
}
