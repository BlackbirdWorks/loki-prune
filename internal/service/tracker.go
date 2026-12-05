// Package service implements the stateful daemon service, file tracking, debouncing,
// and lifecycle orchestration for loki-prune.
package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/blackbirdworks/loki-prune/pkg/rotator"
)

// ErrTrackerClosed is returned when operating on a closed tracker.
var ErrTrackerClosed = errors.New("tracker is closed")

const defaultDebounceDuration = 1 * time.Second

// Tracker maintains an in-memory inventory of monitored files and signals on debounced filesystem changes.
type Tracker struct {
	watcher        *fsnotify.Watcher
	debounceTimer  *time.Timer
	items          map[string]rotator.FileItem
	watchedDirs    map[string]struct{}
	pendingUpdates map[string]struct{}
	events         chan struct{}
	stopCh         chan struct{}
	rootPath       string
	archiveDir     string
	archivePrefix  string
	sortedItems    []rotator.FileItem
	debounceDelay  time.Duration
	totalSize      int64
	loopWg         sync.WaitGroup
	mu             sync.RWMutex
	startOnce      sync.Once
	closeOnce      sync.Once
	closed         bool
	synced         bool
}

// NewTracker creates a new Tracker for rootPath, ignoring paths under archiveDir.
func NewTracker(rootPath, archiveDir string, debounceDelay time.Duration) (*Tracker, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("creating fsnotify watcher: %w", err)
	}

	cleanRoot := filepath.Clean(rootPath)
	cleanArchive := filepath.Clean(archiveDir)

	if debounceDelay <= 0 {
		debounceDelay = defaultDebounceDuration
	}

	trk := &Tracker{
		watcher:        watcher,
		items:          make(map[string]rotator.FileItem),
		watchedDirs:    make(map[string]struct{}),
		pendingUpdates: make(map[string]struct{}),
		events:         make(chan struct{}, 1),
		stopCh:         make(chan struct{}),
		rootPath:       cleanRoot,
		archiveDir:     cleanArchive,
		archivePrefix:  cleanArchive + string(filepath.Separator),
		debounceDelay:  debounceDelay,
	}

	if _, statErr := os.Stat(cleanRoot); statErr == nil {
		trk.addWatchLocked(cleanRoot)
	}

	return trk, nil
}

// Start begins the event processing loop in a background goroutine.
func (t *Tracker) Start(ctx context.Context) {
	t.startOnce.Do(func() {
		t.loopWg.Go(func() {
			t.eventLoop(ctx)
		})
	})
}

func (t *Tracker) eventLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.stopCh:
			return
		case event, ok := <-t.watcher.Events:
			if !ok {
				return
			}
			t.handleFSEvent(event)
		case _, ok := <-t.watcher.Errors:
			if !ok {
				return
			}
		}
	}
}

func (t *Tracker) isArchive(path string) bool {
	return path == t.archiveDir || strings.HasPrefix(path, t.archivePrefix)
}

func (t *Tracker) handleFSEvent(event fsnotify.Event) {
	if t.isArchive(event.Name) {
		return
	}

	switch {
	case event.Has(fsnotify.Create) || event.Has(fsnotify.Write):
		st, err := os.Stat(event.Name)
		if err == nil && st.IsDir() {
			t.watchRecursively(event.Name)

			return
		}

		t.recordPendingUpdate(event.Name)
		t.triggerDebounce()

	case event.Has(fsnotify.Remove) || event.Has(fsnotify.Rename):
		t.removeFSEventItem(event.Name)
		t.triggerDebounce()
	}
}

func (t *Tracker) recordPendingUpdate(path string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.pendingUpdates[path] = struct{}{}
}

func (t *Tracker) removeFSEventItem(path string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if old, exists := t.items[path]; exists {
		t.totalSize -= old.Size
		delete(t.items, path)
		t.sortedItems = nil
	}
	delete(t.watchedDirs, path)
	delete(t.pendingUpdates, path)
}

func (t *Tracker) addWatchLocked(path string) {
	if _, watched := t.watchedDirs[path]; watched {
		return
	}
	if err := t.watcher.Add(path); err == nil {
		t.watchedDirs[path] = struct{}{}
	}
}

// watchRecursively registers a directory and all its subdirectories with the watcher,
// and queues any already-created files inside it for debounced size updates.
func (t *Tracker) watchRecursively(dir string) {
	var dirs []string
	var files []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if t.isArchive(path) {
				return filepath.SkipDir
			}
			dirs = append(dirs, path)

			return nil
		}
		if !t.isArchive(path) && d.Type().IsRegular() {
			files = append(files, path)
		}

		return nil
	})

	if len(dirs) == 0 && len(files) == 0 {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	for _, d := range dirs {
		t.addWatchLocked(d)
	}
	for _, f := range files {
		t.pendingUpdates[f] = struct{}{}
	}
	if len(files) > 0 {
		t.triggerDebounceLocked()
	}
}

func (t *Tracker) triggerDebounce() {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.triggerDebounceLocked()
}

func (t *Tracker) triggerDebounceLocked() {
	if t.closed {
		return
	}

	if t.debounceTimer == nil {
		t.debounceTimer = time.AfterFunc(t.debounceDelay, t.onDebounceTimer)
	} else {
		t.debounceTimer.Reset(t.debounceDelay)
	}
}

func (t *Tracker) onDebounceTimer() {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.closed {
		return
	}

	for path := range t.pendingUpdates {
		st, err := os.Stat(path)
		if err != nil {
			if old, exists := t.items[path]; exists {
				t.totalSize -= old.Size
				delete(t.items, path)
				t.sortedItems = nil
			}

			continue
		}
		if !st.Mode().IsRegular() {
			continue
		}

		old, exists := t.items[path]
		if exists {
			t.totalSize += st.Size() - old.Size
		} else {
			t.totalSize += st.Size()
		}
		t.items[path] = rotator.FileItem{
			Path:    path,
			Size:    st.Size(),
			ModTime: st.ModTime(),
		}
		t.sortedItems = nil
	}
	clear(t.pendingUpdates)

	select {
	case t.events <- struct{}{}:
	default:
	}
}

// Sync scans the filesystem to populate the in-memory cache and registers watches on directories recursively.
func (t *Tracker) Sync() (int64, int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.closed {
		return 0, 0, ErrTrackerClosed
	}

	st, err := os.Stat(t.rootPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			clear(t.items)
			t.sortedItems = nil
			clear(t.watchedDirs)
			clear(t.pendingUpdates)
			t.totalSize = 0
			t.synced = true

			return 0, 0, nil
		}

		return 0, 0, fmt.Errorf("stat %s: %w", t.rootPath, err)
	}

	if !st.IsDir() {
		clear(t.items)
		if t.items == nil {
			t.items = make(map[string]rotator.FileItem, 1)
		}
		t.items[t.rootPath] = rotator.FileItem{
			Path:    t.rootPath,
			Size:    st.Size(),
			ModTime: st.ModTime(),
		}
		t.sortedItems = nil
		clear(t.pendingUpdates)
		t.totalSize = st.Size()
		t.synced = true

		return t.totalSize, 1, nil
	}

	if t.items == nil {
		t.items = make(map[string]rotator.FileItem)
	}

	dirs, totalSize, walkErr := rotator.CollectIntoMap(t.rootPath, t.archiveDir, t.items)
	if walkErr != nil {
		return 0, 0, fmt.Errorf("walking %s: %w", t.rootPath, walkErr)
	}

	for _, dir := range dirs {
		t.addWatchLocked(dir)
	}

	t.sortedItems = nil
	clear(t.pendingUpdates)
	t.totalSize = totalSize
	t.synced = true

	return t.totalSize, len(t.items), nil
}

// Synced reports whether Sync has been successfully executed at least once.
func (t *Tracker) Synced() bool {
	t.mu.RLock()
	defer t.mu.RUnlock()

	return t.synced
}

// Size returns the cached total byte size and file count in O(1) time without disk I/O.
func (t *Tracker) Size() (int64, int) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	return t.totalSize, len(t.items)
}

// OldestItems returns a slice of cached entries sorted from oldest to newest by ModTime.
func (t *Tracker) OldestItems() []rotator.FileItem {
	t.mu.RLock()
	if t.sortedItems != nil {
		if len(t.sortedItems) == 0 {
			t.mu.RUnlock()

			return []rotator.FileItem{}
		}
		out := slices.Clone(t.sortedItems)
		t.mu.RUnlock()

		return out
	}
	t.mu.RUnlock()

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.sortedItems == nil {
		entries := make([]rotator.FileItem, 0, len(t.items))
		for _, entry := range t.items {
			entries = append(entries, entry)
		}

		slices.SortFunc(entries, func(a, b rotator.FileItem) int {
			return a.ModTime.Compare(b.ModTime)
		})
		t.sortedItems = entries
	}

	if len(t.sortedItems) == 0 {
		return []rotator.FileItem{}
	}

	return slices.Clone(t.sortedItems)
}

// Remove deletes a file from the in-memory cache and updates totalSize.
func (t *Tracker) Remove(path string) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if entry, ok := t.items[path]; ok {
		t.totalSize -= entry.Size
		delete(t.items, path)
		t.sortedItems = nil
	}
}

// RemoveBatch deletes multiple files from the in-memory cache under a single lock.
func (t *Tracker) RemoveBatch(items []rotator.FileItem) {
	if len(items) == 0 {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	removed := false
	for _, item := range items {
		if entry, ok := t.items[item.Path]; ok {
			t.totalSize -= entry.Size
			delete(t.items, item.Path)
			removed = true
		}
	}
	if removed {
		t.sortedItems = nil
	}
}

// Events returns the channel signaling when debounced filesystem changes occurred.
func (t *Tracker) Events() <-chan struct{} {
	return t.events
}

// Close terminates the filesystem watcher and cleans up resources.
func (t *Tracker) Close() error {
	var err error
	t.closeOnce.Do(func() {
		t.mu.Lock()
		t.closed = true
		if t.debounceTimer != nil {
			t.debounceTimer.Stop()
		}
		t.mu.Unlock()

		close(t.stopCh)
		err = t.watcher.Close()
		t.loopWg.Wait()

		t.mu.Lock()
		if t.debounceTimer != nil {
			t.debounceTimer.Stop()
		}
		close(t.events)
		t.mu.Unlock()
	})

	return err
}
