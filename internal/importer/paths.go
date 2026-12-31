package importer

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SafeFilePath validates that relPath stays strictly inside dvrRoot (including
// after symlink resolution) and refers to an existing regular file.
func SafeFilePath(dvrRoot, relPath string) (string, int64, error) {
	if strings.TrimSpace(dvrRoot) == "" {
		return "", 0, errors.New("dvr folder is not granted")
	}
	if strings.TrimSpace(relPath) == "" || strings.ContainsRune(relPath, 0) {
		return "", 0, errors.New("empty or invalid recording path")
	}
	cleanRel := filepath.Clean(filepath.FromSlash(relPath))
	if !filepath.IsLocal(cleanRel) {
		return "", 0, fmt.Errorf("recording path escapes dvr folder: %q", relPath)
	}
	cleanRoot := filepath.Clean(dvrRoot)
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", 0, fmt.Errorf("dvr folder inaccessible: %w", err)
	}
	candidate := filepath.Join(realRoot, cleanRel)
	realFull, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", 0, fmt.Errorf("recording file inaccessible: %w", err)
	}
	relCheck, err := filepath.Rel(realRoot, realFull)
	if err != nil || !filepath.IsLocal(relCheck) {
		return "", 0, fmt.Errorf("recording symlink escapes dvr folder: %q", relPath)
	}
	fi, err := os.Stat(realFull)
	if err != nil {
		return "", 0, err
	}
	if !fi.Mode().IsRegular() {
		return "", 0, errors.New("recording path is not a regular file")
	}
	return realFull, fi.Size(), nil
}
