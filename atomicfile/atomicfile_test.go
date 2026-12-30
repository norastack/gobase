package atomicfile

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestReplace(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		data string
		perm fs.FileMode
	}{
		{"first", 0600}, {"second", 0444}, {"second", 0600}, {"", 0600},
	} {
		if err := Replace("settings", []byte(tc.data), tc.perm); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile("settings"); err != nil || string(b) != tc.data {
			t.Fatal(string(b), err)
		}
		if info, err := os.Stat("settings"); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != tc.perm {
			t.Fatal(info, err)
		} else if runtime.GOOS == "windows" {
			if info.Mode().Perm()&0200 != tc.perm&0200 {
				t.Fatal(info.Mode())
			}
			// A read-only destination cannot be overwritten on Windows.
			if tc.perm&0200 == 0 {
				if err := os.Chmod("settings", 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 1 {
		t.Fatal(entries, err)
	}
}

func TestRefuseInvalid(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings")
	if err := Replace(path, nil, fs.ModeSetuid|0600); !errors.Is(err, fs.ErrInvalid) {
		t.Fatal(err)
	}
	for _, p := range []string{"", dir, path + string(os.PathSeparator), filepath.Join(dir, "no", "file")} {
		if err := Replace(p, nil, 0600); err == nil {
			t.Fatalf("accepted %q", p)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	if err := os.Symlink("missing", path); err != nil {
		t.Skip(err)
	}
	if err := Replace(path, nil, 0600); !errors.Is(err, fs.ErrInvalid) {
		t.Fatal(err)
	}
}

type faultyFile struct {
	*os.File
	step              string
	failure, closeErr error
	closed            int
}

func (f *faultyFile) Write(p []byte) (int, error) {
	if f.step == "write" {
		return 0, f.failure
	}
	if f.step == "short" {
		return f.File.Write(p[:1])
	}
	return f.File.Write(p)
}
func (f *faultyFile) Chmod(m fs.FileMode) error {
	if f.step == "chmod" {
		return f.failure
	}
	return f.File.Chmod(m)
}
func (f *faultyFile) Sync() error {
	if f.step == "sync" {
		return f.failure
	}
	return f.File.Sync()
}
func (f *faultyFile) Close() error {
	f.closed++
	return errors.Join(f.File.Close(), f.closeErr)
}

func TestNoPublishOnFailure(t *testing.T) {
	for _, step := range []string{"write", "short", "chmod", "sync", "close", "rename", "cleanup"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "settings")
			if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			tmp, err := os.CreateTemp(dir, "test")
			if err != nil {
				t.Fatal(err)
			}
			f := &faultyFile{File: tmp, step: step, failure: errors.New("failed " + step)}
			dst := path
			switch step {
			case "short":
				f.failure = io.ErrShortWrite
			case "close":
				f.closeErr = f.failure
			case "rename":
				dst = dir
			case "cleanup":
				f.step = "write"
				f.closeErr = errors.New("close")
				if runtime.GOOS == "windows" {
					if err := tmp.Close(); err != nil {
						t.Fatal(err)
					}
					t.Skip("cannot unlink open file")
				}
				if err := os.Remove(tmp.Name()); err != nil {
					t.Fatal(err)
				}
			}
			err = commit(f, dst, []byte("new"), 0600)
			if err == nil || f.closed != 1 || step != "rename" && !errors.Is(err, f.failure) {
				t.Fatal(err, f.closed)
			}
			if step == "cleanup" && (!errors.Is(err, f.closeErr) || !errors.Is(err, fs.ErrNotExist)) {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != "old" {
				t.Fatal(string(b), err)
			}
			if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
				t.Fatal(entries, err)
			}
		})
	}
}

func TestConcurrentRead(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires atomic rename over an open file")
	}
	path := filepath.Join(t.TempDir(), ".atomic-target")
	a, b := bytes.Repeat([]byte("x"), 8192), bytes.Repeat([]byte("y"), 8192)
	if err := Replace(path, a, 0600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 100 {
				data, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(a, data) && !bytes.Equal(b, data) {
					t.Errorf("incomplete read: %d, %v", len(data), err)
					return
				}
			}
		})
	}
	defer wg.Wait()
	for range 8 {
		for _, p := range [][]byte{b, a} {
			if err := Replace(path, p, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
