package rotator

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

func isIgnoredPath(path, cleanIgnore, cleanIgnorePrefix string) bool {
	return path == cleanIgnore || strings.HasPrefix(path, cleanIgnorePrefix)
}

func joinCleanPath(dir, name string) string {
	if len(dir) > 0 && dir[len(dir)-1] == filepath.Separator {
		return dir + name
	}

	return dir + string(filepath.Separator) + name
}
