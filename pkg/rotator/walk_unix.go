//go:build !windows

package rotator

import (
	"math"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func readAndProcessDir(
	dir string,
	cleanIgnore string,
	cleanIgnorePrefix string,
	onFile func(FileItem),
) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}

	entries, readErr := f.ReadDir(-1)
	if readErr != nil {
		_ = f.Close()

		return nil, readErr
	}

	fd := f.Fd()
	var dirFd int
	canFstatat := fd <= math.MaxInt
	if canFstatat {
		dirFd = int(fd)
	}

	var subdirs []string
	var st unix.Stat_t

	for _, entry := range entries {
		name := entry.Name()
		fullPath := joinCleanPath(dir, name)

		if entry.IsDir() {
			if !isIgnoredPath(fullPath, cleanIgnore, cleanIgnorePrefix) {
				subdirs = append(subdirs, fullPath)
			}

			continue
		}

		if !entry.Type().IsRegular() || onFile == nil {
			continue
		}

		item, itemErr := statRegularEntry(dirFd, canFstatat, name, fullPath, entry, &st)
		if itemErr != nil {
			_ = f.Close()

			return nil, itemErr
		}
		onFile(item)
	}

	_ = f.Close()

	return subdirs, nil
}

func statRegularEntry(
	dirFd int,
	canFstatat bool,
	name string,
	fullPath string,
	entry os.DirEntry,
	st *unix.Stat_t,
) (FileItem, error) {
	if canFstatat && unix.Fstatat(dirFd, name, st, unix.AT_SYMLINK_NOFOLLOW) == nil {
		return FileItem{
			Path:    fullPath,
			Size:    st.Size,
			ModTime: time.Unix(st.Mtim.Unix()),
		}, nil
	}

	info, err := entry.Info()
	if err != nil {
		return FileItem{}, err
	}

	return FileItem{
		Path:    fullPath,
		Size:    info.Size(),
		ModTime: info.ModTime(),
	}, nil
}
