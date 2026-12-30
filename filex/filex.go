// Package filex checks local files, discovers named entries and prepares
// output paths for generators. It never creates or deletes directories.
package filex

import (
	"archive/zip"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var ErrNotDir = errors.New("filex: expected a directory")

// IsRegular follows symbolic links. Missing paths return false, nil.
// Other filesystem errors are returned to the caller.
func IsRegular(path string) (bool, error) {
	return matches(path, func(info fs.FileInfo) bool { return info.Mode().IsRegular() })
}

// IsDir follows symbolic links. Missing paths return false, nil.
func IsDir(path string) (bool, error) {
	return matches(path, fs.FileInfo.IsDir)
}

func matches(path string, predicate func(fs.FileInfo) bool) (bool, error) {
	if path == "" {
		return false, fs.ErrInvalid
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return predicate(info), nil
}

// OutputDir returns an absolute, cleaned, existing directory path. It does not
// append a separator or guarantee write access. Use filepath.Join for children.
func OutputDir(path string) (string, error) {
	if path == "" {
		return "", fs.ErrInvalid
	}
	// Windows resolves parent segments lexically even for os.Stat.
	if runtime.GOOS == "windows" {
		for part := range strings.SplitSeq(filepath.ToSlash(path[len(filepath.VolumeName(path)):]), "/") {
			if part == ".." {
				return "", &fs.PathError{Op: "output", Path: path, Err: fs.ErrInvalid}
			}
		}
	}
	original, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !original.IsDir() {
		return "", &fs.PathError{Op: "output", Path: path, Err: ErrNotDir}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	// Cleaning "symlink/.." can silently select another directory.
	if !os.SameFile(original, info) {
		return "", &fs.PathError{Op: "output", Path: path, Err: fs.ErrInvalid}
	}
	return abs, nil
}

// MatchEntries matches a regular expression against direct entry names,
// including subdirectories and links. Paths are absolute and sorted by name.
// Missing or unreadable directories are errors, never a search of the parent.
func MatchEntries(dir, pattern string) ([]string, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	abs, err := OutputDir(dir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, entry := range entries {
		if re.MatchString(entry.Name()) {
			out = append(out, filepath.Join(abs, entry.Name()))
		}
	}
	return out, nil
}

// JoinLocal joins one slash-separated relative path to a trusted root. It
// checks syntax only. Open untrusted paths using os.Root for symlink confinement.
func JoinLocal(root, relative string) (string, error) {
	if root == "" || relative == "." || !fs.ValidPath(relative) || strings.ContainsAny(relative, "\\:\x00") {
		return "", fs.ErrInvalid
	}
	local, err := filepath.Localize(relative)
	if err != nil {
		return "", err
	}
	return filepath.Join(root, local), nil
}

var shardID = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

// ShardPath takes depth fixed-width components from the beginning of an
// ASCII identifier and returns a relative platform-native directory path.
func ShardPath(id string, depth, width int) (string, error) {
	if depth < 1 || width < 1 || depth > len(id)/width || !shardID.MatchString(id) {
		return "", fs.ErrInvalid
	}
	parts := make([]string, depth)
	for i := range parts {
		part := id[i*width : (i+1)*width]
		if !filepath.IsLocal(part) {
			return "", fs.ErrInvalid
		}
		parts[i] = part
	}
	return filepath.Join(parts...), nil
}

// ZIPStored checks ZIP directory metadata. True requires at least one
// non-directory entry and the Store method for every such entry.
// It does not decompress, inspect paths or verify content integrity.
func ZIPStored(path string) (stored bool, err error) {
	archive, err := zip.OpenReader(path)
	if archive != nil {
		defer func() {
			if closeErr := archive.Close(); closeErr != nil {
				stored = false
				err = errors.Join(err, closeErr)
			}
		}()
	}
	if err != nil {
		return false, err
	}
	for _, f := range archive.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if f.Method != zip.Store {
			return false, nil
		}
		stored = true
	}
	return stored, nil
}
