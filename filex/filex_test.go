package filex_test

import (
	"archive/zip"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/norastack/gobase/filex"
)

func ExampleShardPath() {
	dir, err := filex.ShardPath("abc123xyz", 2, 3)
	fmt.Println(filepath.ToSlash(dir), err)
	// Output: abc/123 <nil>
}

func TestDiscover(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"z.go", "a.go", "a.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, "b.go"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing")
	if _, err := filex.MatchEntries(missing, ".*"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := filex.MatchEntries(dir, "["); err == nil {
		t.Fatal("invalid pattern")
	}
	a := filepath.Join(dir, "a.go")
	if _, err := filex.OutputDir(a); !errors.Is(err, filex.ErrNotDir) {
		t.Fatal(err)
	}
	if _, err := filex.OutputDir(""); !errors.Is(err, fs.ErrInvalid) {
		t.Fatal(err)
	}
	if yes, err := filex.IsDir(missing); yes || err != nil {
		t.Fatal(yes, err)
	}
	if yes, err := filex.IsRegular(a); !yes || err != nil {
		t.Fatal(yes, err)
	}
	if yes, err := filex.IsRegular(sub); yes || err != nil {
		t.Fatal(yes, err)
	}
	if yes, err := filex.IsDir(sub); !yes || err != nil {
		t.Fatal(yes, err)
	}
	if yes, err := filex.IsRegular("a\x00"); yes || err == nil {
		t.Fatal(yes, err)
	}
	for i := range 4 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			got, err := filex.MatchEntries(dir, `\.go$`)
			if err != nil || !slices.Equal(got, []string{a, filepath.Join(dir, "z.go")}) {
				t.Fatal(got, err)
			}
		})
	}
}

func TestLocal(t *testing.T) {
	for _, invalid := range []string{"", ".", "..", "../file", "a/./b", "a//b", "/root", "C:/file", `..\file`, "nil\x00"} {
		if _, err := filex.JoinLocal("output", invalid); err == nil {
			t.Fatalf("accepted %q", invalid)
		}
	}
	if p, err := filex.JoinLocal("output", "子目录/a.go"); err != nil || p != filepath.Join("output", "子目录", "a.go") {
		t.Fatal(p, err)
	}
	for _, dims := range [][2]int{{0, 1}, {1, 0}, {3, 3}, {math.MaxInt, 2}, {2, math.MaxInt}} {
		if _, err := filex.ShardPath("abcdef", dims[0], dims[1]); !errors.Is(err, fs.ErrInvalid) {
			t.Fatal(err)
		}
	}
	if _, err := filex.ShardPath("../file", 1, 2); !errors.Is(err, fs.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestStoredZIP(t *testing.T) {
	for _, tc := range []struct {
		name    string
		methods []uint16
		want    bool
	}{
		{"empty", nil, false},
		{"stored", []uint16{zip.Store, zip.Store}, true},
		{"mixed", []uint16{zip.Store, zip.Deflate}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "archive.zip")
			f, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := f.Close(); err != nil {
					t.Error(err)
				}
			}()
			w := zip.NewWriter(f)
			if _, err = w.Create("folder/"); err != nil {
				t.Fatal(err)
			}
			for i, m := range tc.methods {
				entry, err := w.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("folder/item%d", i), Method: m})
				if err != nil {
					t.Fatal(err)
				}
				if _, err = entry.Write([]byte("data")); err != nil {
					t.Fatal(err)
				}
			}
			if err = w.Close(); err != nil {
				t.Fatal(err)
			}
			if got, err := filex.ZIPStored(path); err != nil || got != tc.want {
				t.Fatal(got, err)
			}
		})
	}
	if _, err := filex.ZIPStored(filepath.Join(t.TempDir(), "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestParentPaths(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	parent := string(filepath.Separator) + ".."
	for _, name := range []string{"missing", "file"} {
		path := filepath.Join(root, name) + parent
		if got, err := filex.OutputDir(path); err == nil {
			t.Fatal(path, got)
		}
		if got, err := filex.MatchEntries(path, ".*"); err == nil {
			t.Fatal(path, got)
		}
	}
	target := filepath.Join(root, "target", "sub")
	if err := os.MkdirAll(target, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip(err)
	}
	path := link + parent
	entries, err := os.ReadDir(path)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := filex.MatchEntries(path, ".*"); err == nil {
		t.Fatalf("accepted ambiguous path %q, listed %v, direct read %v", path, got, entries)
	}
	if got, err := filex.OutputDir(link); err != nil || got != link {
		t.Fatal(got, err)
	}
}
