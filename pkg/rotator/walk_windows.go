//go:build windows

package rotator

import "os"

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
	_ = f.Close()
	if readErr != nil {
		return nil, readErr
	}

	if collectItems && len(entries) > 0 && cap(res.items)-len(res.items) < len(entries) {
		grown := make([]FileItem, len(res.items), max(len(res.items)*sliceGrowthFactor, len(res.items)+len(entries)))
		copy(grown, res.items)
		res.items = grown
	}

	var subdirs []string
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

		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil, infoErr
		}

		size := info.Size()
		res.totalSize += size
		res.fileCount++
		if collectItems {
			res.items = append(res.items, FileItem{
				Path:    joinCleanPath(dir, name),
				Size:    size,
				ModTime: info.ModTime(),
			})
		}
	}

	return subdirs, nil
}
