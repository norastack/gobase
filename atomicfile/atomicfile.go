// Package atomicfile replaces small regular files in trusted local directories.
// Visibility is atomic only where os.Rename supports atomic replacement.
// It does not serialize writers or guarantee crash durability of directory entries.
package atomicfile

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Replace writes data to a private file alongside path, sets the final
// permission bits, syncs and closes the file, then renames it over path.
// The parent must already exist. Existing non-regular targets are rejected.
// This check is not protection against concurrent changes to an untrusted path.
func Replace(path string, data []byte, perm fs.FileMode) error {
	dir, base := filepath.Split(path)
	if perm&^fs.ModePerm != 0 || base == "" || base == "." || base == ".." {
		return &os.PathError{Op: "replace", Path: path, Err: fs.ErrInvalid}
	}
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return &os.PathError{Op: "replace", Path: path, Err: fs.ErrInvalid}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if dir == "" {
		dir = "."
	} // An empty CreateTemp directory would select os.TempDir.
	// Keep the temporary name distinct even on the first write.
	prefix := ".atomic-"
	if strings.HasPrefix(strings.ToLower(base), prefix) {
		prefix = ".replace-"
	}
	f, err := os.CreateTemp(dir, prefix)
	if err != nil {
		return err
	}
	return commit(f, path, data, perm)
}

type temporary interface {
	io.WriteCloser
	Name() string
	Chmod(fs.FileMode) error
	Sync() error
}

func commit(f temporary, path string, data []byte, perm fs.FileMode) (err error) {
	tmp := f.Name()
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(tmp))
		}
	}()
	n, err := f.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err == nil {
		err = f.Chmod(perm)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errors.Join(err, closeErr)
	}
	return os.Rename(tmp, path)
}
