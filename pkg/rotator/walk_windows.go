//go:build windows

package rotator

import "os"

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
	_ = f.Close()
	if readErr != nil {
		return nil, readErr
	}

	var subdirs []string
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

		info, infoErr := entry.Info()
		if infoErr != nil {
			return nil, infoErr
		}

		onFile(FileItem{
			Path:    fullPath,
			Size:    info.Size(),
			ModTime: info.ModTime(),
		})
	}

	return subdirs, nil
}
