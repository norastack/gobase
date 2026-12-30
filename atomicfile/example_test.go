package atomicfile_test

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/norastack/gobase/atomicfile"
)

func ExampleReplace() {
	dir, err := os.MkdirTemp("", "settings")
	if err != nil {
		panic(err)
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			panic(err)
		}
	}()
	path := filepath.Join(dir, "config")
	if err := atomicfile.Replace(path, []byte("enabled=true"), 0600); err != nil {
		panic(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	fmt.Println(string(data))
	// Output: enabled=true
}
