package backend

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
)

// MultiRepoManager composes multiple RepoManagers (e.g. pacman/apt/dnf/zypper/apk + flatpak remotes).
type MultiRepoManager struct {
	managers []RepoManager
}

// NewMultiRepoManager constructs a composite RepoManager ignoring nil entries.
func NewMultiRepoManager(rms ...RepoManager) *MultiRepoManager {
	var clean []RepoManager
	for _, rm := range rms {
		if rm != nil {
			clean = append(clean, rm)
		}
	}
	return &MultiRepoManager{managers: clean}
}

func (m *MultiRepoManager) ListRepos(ctx context.Context) ([]RepoInfo, error) {
	var all []RepoInfo
	for i, rm := range m.managers {
		repos, err := rm.ListRepos(ctx)
		if err != nil && i == 0 {
			return nil, err
		}
		all = append(all, repos...)
	}
	for i := range all {
		all[i].Priority = i + 1
	}
	return all, nil
}

func sameStringSlice(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (m *MultiRepoManager) partitionOrders(ctx context.Context, orderedIDs, oldIDs []string) (newByIdx, oldByIdx, curByIdx [][]string, fullCur []string) {
	newByIdx = make([][]string, len(m.managers))
	oldByIdx = make([][]string, len(m.managers))
	curByIdx = make([][]string, len(m.managers))
	ownerOf := make(map[string]int)
	for i, rm := range m.managers {
		repos, _ := rm.ListRepos(ctx)
		for _, r := range repos {
			ownerOf[r.ID] = i
			curByIdx[i] = append(curByIdx[i], r.ID)
			fullCur = append(fullCur, r.ID)
		}
	}
	for _, id := range orderedIDs {
		if idx, ok := ownerOf[id]; ok {
			newByIdx[idx] = append(newByIdx[idx], id)
		}
	}
	for _, id := range oldIDs {
		if idx, ok := ownerOf[id]; ok {
			oldByIdx[idx] = append(oldByIdx[idx], id)
		}
	}
	return newByIdx, oldByIdx, curByIdx, fullCur
}

func (m *MultiRepoManager) PreviewReorder(ctx context.Context, orderedIDs []string) (RepoChangeDiff, error) {
	if len(m.managers) == 0 {
		return RepoChangeDiff{}, fmt.Errorf("no repo manager configured")
	}
	if len(m.managers) == 1 {
		return m.managers[0].PreviewReorder(ctx, orderedIDs)
	}
	newByIdx, _, curByIdx, fullCur := m.partitionOrders(ctx, orderedIDs, nil)
	var diffs []string
	var targets []string
	var backupDir string
	for i, rm := range m.managers {
		if len(newByIdx[i]) == 0 || sameStringSlice(newByIdx[i], curByIdx[i]) {
			continue
		}
		d, err := rm.PreviewReorder(ctx, newByIdx[i])
		if err != nil {
			return RepoChangeDiff{}, err
		}
		if d.UnifiedDiff == "" {
			continue
		}
		if d.TargetPath != "" {
			targets = append(targets, d.TargetPath)
		}
		if backupDir == "" {
			backupDir = d.BackupDir
		}
		diffs = append(diffs, d.UnifiedDiff)
	}
	return RepoChangeDiff{
		TargetPath:  strings.Join(targets, ", "),
		UnifiedDiff: strings.Join(diffs, "\n"),
		BackupDir:   backupDir,
		Validated:   true,
		OldOrder:    fullCur,
		NewOrder:    append([]string(nil), orderedIDs...),
		NewContent:  []byte(strings.Join(orderedIDs, "\n")),
	}, nil
}

func (m *MultiRepoManager) ApplyReorder(ctx context.Context, diff RepoChangeDiff) error {
	if len(m.managers) == 0 {
		return fmt.Errorf("no repo manager configured")
	}
	if len(m.managers) == 1 {
		return m.managers[0].ApplyReorder(ctx, diff)
	}
	newByIdx, oldByIdx, curByIdx, _ := m.partitionOrders(ctx, diff.NewOrder, diff.OldOrder)
	for i, rm := range m.managers {
		if len(newByIdx[i]) == 0 {
			continue
		}
		baseline := curByIdx[i]
		if len(diff.OldOrder) > 0 {
			baseline = oldByIdx[i]
		}
		if sameStringSlice(newByIdx[i], baseline) {
			continue
		}
		d, err := rm.PreviewReorder(ctx, newByIdx[i])
		if err != nil {
			return err
		}
		if d.UnifiedDiff != "" {
			if err := rm.ApplyReorder(ctx, d); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *MultiRepoManager) ListBackups(ctx context.Context) ([]BackupEntry, error) {
	if len(m.managers) == 0 {
		return nil, nil
	}
	if len(m.managers) == 1 {
		return m.managers[0].ListBackups(ctx)
	}
	var all []BackupEntry
	seen := make(map[string]bool)
	for i, rm := range m.managers {
		entries, err := rm.ListBackups(ctx)
		if err != nil && i == 0 {
			return nil, err
		}
		for _, e := range entries {
			if !seen[e.ID] {
				seen[e.ID] = true
				all = append(all, e)
			}
		}
	}
	sort.Slice(all, func(i, j int) bool {
		return all[i].ID > all[j].ID
	})
	return all, nil
}

func (m *MultiRepoManager) RollbackBackup(ctx context.Context, backupID string) error {
	if len(m.managers) == 0 {
		return fmt.Errorf("no repo manager configured")
	}
	if len(m.managers) == 1 {
		return m.managers[0].RollbackBackup(ctx, backupID)
	}
	var firstErr error
	for _, rm := range m.managers {
		entries, err := rm.ListBackups(ctx)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.ID == backupID {
				return rm.RollbackBackup(ctx, backupID)
			}
		}
	}
	for _, rm := range m.managers {
		err := rm.RollbackBackup(ctx, backupID)
		if err == nil {
			return nil
		}
		if firstErr == nil && !errors.Is(err, os.ErrNotExist) {
			firstErr = err
		}
	}
	if firstErr != nil {
		return firstErr
	}
	return fmt.Errorf("backup %q not found", backupID)
}
