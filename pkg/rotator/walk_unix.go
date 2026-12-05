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
	var res walkWorkerResult
	subdirs, err := processDirFast(dir, cleanIgnore, cleanIgnorePrefix, onFile != nil, &res)
	if err != nil {
		return nil, err
	}
	if onFile != nil {
		for _, item := range res.items {
			onFile(item)
		}
	}

	return subdirs, nil
}

func processDirFast(
	dir string,
	cleanIgnore string,
	cleanIgnorePrefix string,
	collectItems bool,
	res *walkWorkerResult,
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

	if collectItems && len(entries) > 0 && cap(res.items)-len(res.items) < len(entries) {
		grown := make([]FileItem, len(res.items), max(len(res.items)*sliceGrowthFactor, len(res.items)+len(entries)))
		copy(grown, res.items)
		res.items = grown
	}

	var subdirs []string
	var st unix.Stat_t

	for _, entry := range entries {
		name := entry.Name()

		if entry.IsDir() {
			fullPath := joinCleanPath(dir, name)
			if !isIgnoredPath(fullPath, cleanIgnore, cleanIgnorePrefix) {
				subdirs = append(subdirs, fullPath)
			}

			continue
		}

		if !entry.Type().IsRegular() {
			continue
		}

		size, modTime, statErr := statEntrySizeAndTime(dirFd, canFstatat, name, entry, &st, collectItems)
		if statErr != nil {
			_ = f.Close()

			return nil, statErr
		}

		res.totalSize += size
		res.fileCount++
		if collectItems {
			res.items = append(res.items, FileItem{
				Path:    joinCleanPath(dir, name),
				Size:    size,
				ModTime: modTime,
			})
		}
	}

	_ = f.Close()

	return subdirs, nil
}

func statEntrySizeAndTime(
	dirFd int,
	canFstatat bool,
	name string,
	entry os.DirEntry,
	st *unix.Stat_t,
	needModTime bool,
) (int64, time.Time, error) {
	if canFstatat && unix.Fstatat(dirFd, name, st, unix.AT_SYMLINK_NOFOLLOW) == nil {
		var modTime time.Time
		if needModTime {
			modTime = time.Unix(st.Mtim.Unix())
		}

		return st.Size, modTime, nil
	}

	info, err := entry.Info()
	if err != nil {
		return 0, time.Time{}, err
	}

	var modTime time.Time
	if needModTime {
		modTime = info.ModTime()
	}

	return info.Size(), modTime, nil
}
