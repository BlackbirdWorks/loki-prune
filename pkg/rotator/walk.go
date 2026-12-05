package rotator

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

const (
	maxWalkWorkers    = 8
	sliceGrowthFactor = 2
)

// WalkCallbacks defines optional handlers invoked during WalkRegularFiles.
type WalkCallbacks struct {
	OnDir  func(path string)
	OnFile func(item FileItem)
}

// WalkRegularFiles walks dir recursively (skipping ignoreDir and its descendants)
// without sorting directory entries, invoking callbacks for each visited directory
// and regular file.
func WalkRegularFiles(dir, ignoreDir string, cb WalkCallbacks) error {
	cleanDir := filepath.Clean(dir)
	st, err := os.Stat(cleanDir)
	if err != nil {
		return fmt.Errorf("stat path %s: %w", dir, err)
	}

	if !st.IsDir() {
		if st.Mode().IsRegular() && cb.OnFile != nil {
			cb.OnFile(FileItem{
				Path:    dir,
				Size:    st.Size(),
				ModTime: st.ModTime(),
			})
		}

		return nil
	}

	cleanIgnore := filepath.Clean(ignoreDir)
	cleanIgnorePrefix := cleanIgnore + string(filepath.Separator)

	if isIgnoredPath(cleanDir, cleanIgnore, cleanIgnorePrefix) {
		return nil
	}

	stack := []string{cleanDir}
	for len(stack) > 0 {
		curr := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		if cb.OnDir != nil {
			cb.OnDir(curr)
		}

		subdirs, walkErr := readAndProcessDir(curr, cleanIgnore, cleanIgnorePrefix, cb.OnFile)
		if walkErr != nil {
			return walkErr
		}
		stack = append(stack, subdirs...)
	}

	return nil
}

// WalkSnapshot holds the aggregated results of a parallel directory walk.
type WalkSnapshot struct {
	Dirs      []string
	Items     []FileItem
	TotalSize int64
	FileCount int
}

type walkOptions struct {
	collectDirs  bool
	collectItems bool
	sizeHint     int
}

type walkWorkerResult struct {
	dirs      []string
	items     []FileItem
	totalSize int64
	fileCount int
}

func (r *walkWorkerResult) toSnapshot() WalkSnapshot {
	return WalkSnapshot{
		Dirs:      r.dirs,
		Items:     r.items,
		TotalSize: r.totalSize,
		FileCount: r.fileCount,
	}
}

func walkParallel(dir, ignoreDir string, opts walkOptions) (WalkSnapshot, error) {
	cleanDir := filepath.Clean(dir)
	st, err := os.Stat(cleanDir)
	if err != nil {
		return WalkSnapshot{}, fmt.Errorf("stat path %s: %w", dir, err)
	}

	if !st.IsDir() {
		return singleFileSnapshot(dir, st, opts.collectItems), nil
	}

	cleanIgnore := filepath.Clean(ignoreDir)
	cleanIgnorePrefix := cleanIgnore + string(filepath.Separator)
	if isIgnoredPath(cleanDir, cleanIgnore, cleanIgnorePrefix) {
		return WalkSnapshot{}, nil
	}

	var rootRes walkWorkerResult
	if opts.collectItems && opts.sizeHint > 0 {
		rootRes.items = make([]FileItem, 0, opts.sizeHint)
	}

	stack := []string{cleanDir}
	for len(stack) == 1 {
		var walkErr error
		stack, walkErr = stepSingleDir(stack[0], cleanIgnore, cleanIgnorePrefix, opts, &rootRes)
		if walkErr != nil {
			return WalkSnapshot{}, walkErr
		}
	}

	if len(stack) == 0 {
		return rootRes.toSnapshot(), nil
	}

	numWorkers := min(runtime.GOMAXPROCS(0), maxWalkWorkers, len(stack))
	if numWorkers <= 1 {
		if seqErr := walkRemainingSequential(stack, cleanIgnore, cleanIgnorePrefix, opts, &rootRes); seqErr != nil {
			return WalkSnapshot{}, seqErr
		}

		return rootRes.toSnapshot(), nil
	}

	return runParallelWorkers(stack, cleanIgnore, cleanIgnorePrefix, opts, &rootRes, numWorkers)
}

func singleFileSnapshot(dir string, st os.FileInfo, collectItems bool) WalkSnapshot {
	var snap WalkSnapshot
	if !st.Mode().IsRegular() {
		return snap
	}

	snap.TotalSize = st.Size()
	snap.FileCount = 1
	if collectItems {
		snap.Items = []FileItem{{
			Path:    dir,
			Size:    st.Size(),
			ModTime: st.ModTime(),
		}}
	}

	return snap
}

func stepSingleDir(
	curr string,
	cleanIgnore string,
	cleanIgnorePrefix string,
	opts walkOptions,
	res *walkWorkerResult,
) ([]string, error) {
	if opts.collectDirs {
		res.dirs = append(res.dirs, curr)
	}

	return processDirFast(curr, cleanIgnore, cleanIgnorePrefix, opts.collectItems, res)
}

func walkRemainingSequential(
	stack []string,
	cleanIgnore string,
	cleanIgnorePrefix string,
	opts walkOptions,
	res *walkWorkerResult,
) error {
	for len(stack) > 0 {
		curr := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		subdirs, err := stepSingleDir(curr, cleanIgnore, cleanIgnorePrefix, opts, res)
		if err != nil {
			return err
		}
		stack = append(stack, subdirs...)
	}

	return nil
}

type parallelWalkState struct {
	cond          *sync.Cond
	firstErr      error
	cleanIgnore   string
	ignorePrefix  string
	stack         []string
	activeWorkers int
	opts          walkOptions
	mu            sync.Mutex
}

func (s *parallelWalkState) popDir() (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	for len(s.stack) == 0 && s.activeWorkers > 0 && s.firstErr == nil {
		s.cond.Wait()
	}
	if len(s.stack) == 0 || s.firstErr != nil {
		return "", false
	}

	curr := s.stack[len(s.stack)-1]
	s.stack = s.stack[:len(s.stack)-1]
	s.activeWorkers++

	return curr, true
}

func (s *parallelWalkState) finishDir(subdirs []string, walkErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.activeWorkers--
	if walkErr != nil && s.firstErr == nil {
		s.firstErr = walkErr
		s.cond.Broadcast()

		return
	}
	if len(subdirs) > 0 {
		s.stack = append(s.stack, subdirs...)
		s.cond.Broadcast()

		return
	}
	if s.activeWorkers == 0 && len(s.stack) == 0 {
		s.cond.Broadcast()
	}
}

func (s *parallelWalkState) runWorker(res *walkWorkerResult) {
	for {
		curr, ok := s.popDir()
		if !ok {
			return
		}

		subdirs, walkErr := stepSingleDir(curr, s.cleanIgnore, s.ignorePrefix, s.opts, res)
		s.finishDir(subdirs, walkErr)
	}
}

func runParallelWorkers(
	initialStack []string,
	cleanIgnore string,
	cleanIgnorePrefix string,
	opts walkOptions,
	rootRes *walkWorkerResult,
	numWorkers int,
) (WalkSnapshot, error) {
	state := &parallelWalkState{
		stack:        initialStack,
		cleanIgnore:  cleanIgnore,
		ignorePrefix: cleanIgnorePrefix,
		opts:         opts,
	}
	state.cond = sync.NewCond(&state.mu)

	workerResults := make([]walkWorkerResult, numWorkers)
	var wg sync.WaitGroup
	wg.Add(numWorkers)

	for i := range numWorkers {
		go func(workerID int) {
			defer wg.Done()
			state.runWorker(&workerResults[workerID])
		}(i)
	}

	wg.Wait()

	if state.firstErr != nil {
		return WalkSnapshot{}, state.firstErr
	}

	return mergeWorkerResults(rootRes, workerResults, opts), nil
}

func mergeWorkerResults(rootRes *walkWorkerResult, workerResults []walkWorkerResult, opts walkOptions) WalkSnapshot {
	snap := WalkSnapshot{
		TotalSize: rootRes.totalSize,
		FileCount: rootRes.fileCount,
	}

	totalDirs := len(rootRes.dirs)
	totalItems := len(rootRes.items)
	for i := range workerResults {
		totalDirs += len(workerResults[i].dirs)
		totalItems += len(workerResults[i].items)
		snap.TotalSize += workerResults[i].totalSize
		snap.FileCount += workerResults[i].fileCount
	}

	if opts.collectDirs {
		snap.Dirs = make([]string, 0, totalDirs)
		snap.Dirs = append(snap.Dirs, rootRes.dirs...)
		for i := range workerResults {
			snap.Dirs = append(snap.Dirs, workerResults[i].dirs...)
		}
	}

	if opts.collectItems {
		snap.Items = make([]FileItem, 0, totalItems)
		snap.Items = append(snap.Items, rootRes.items...)
		for i := range workerResults {
			snap.Items = append(snap.Items, workerResults[i].items...)
		}
	}

	return snap
}

// CollectAll walks dir in parallel (skipping ignoreDir) and returns all visited
// directories, regular files, total byte size, and file count.
func CollectAll(dir, ignoreDir string, sizeHint int) (WalkSnapshot, error) {
	return walkParallel(dir, ignoreDir, walkOptions{
		collectDirs:  true,
		collectItems: true,
		sizeHint:     sizeHint,
	})
}

func isIgnoredPath(path, cleanIgnore, cleanIgnorePrefix string) bool {
	return path == cleanIgnore || strings.HasPrefix(path, cleanIgnorePrefix)
}

func joinCleanPath(dir, name string) string {
	if len(dir) > 0 && dir[len(dir)-1] == filepath.Separator {
		return dir + name
	}

	return dir + string(filepath.Separator) + name
}
