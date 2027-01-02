package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/pkg/durable"
)

func TestReadRejectsUnsafeEntries(t *testing.T) {
	for _, kind := range []string{"oversized", "malformed", "duplicate", "mode", "symlink", "hard link", "directory"} {
		t.Run(kind, func(t *testing.T) {
			r := fixture(t)
			must(t, r.PublishLaunch(t.Context(), launch()))
			path := filepath.Join(r.directory, "launch.json")
			other := filepath.Join(r.directory, "other")
			switch kind {
			case "oversized", "duplicate", "malformed":
				data, err := os.ReadFile(path)
				must(t, err)
				switch kind {
				case "oversized":
					data = append(data, strings.Repeat(" ", 4097-len(data))...)
				case "duplicate":
					data = append([]byte(`{"schema":1,`), data[1:]...)
				case "malformed":
					data = data[:len(data)-1]
				}
				must(t, os.WriteFile(path, data, 0o600))
			case "mode":
				must(t, os.Chmod(path, 0o640))
			case "symlink":
				must(t, os.Rename(path, other))
				must(t, os.Symlink(other, path))
			case "hard link":
				must(t, os.Link(path, other))
			case "directory":
				must(t, os.Remove(path))
				must(t, os.Mkdir(path, 0o700))
			}
			got, err := r.ReadLaunch(t.Context())
			if got != nil {
				t.Fatal(got)
			}
			refused(t, err)
			refused(t, r.WithdrawLaunch(t.Context(), launch()))
		})
	}
}

func TestReadRejectsReplacementAfterOpen(t *testing.T) {
	r := fixture(t)
	must(t, r.PublishLaunch(t.Context(), launch()))
	dir, err := durable.Hold(r.directory)
	must(t, err)
	defer dir.Close()
	file, err := dir.Open(pointer, unix.O_RDONLY, 0)
	must(t, err)
	defer file.Close()
	held, ok := privateFile(dir, pointer, file)
	if !ok {
		t.Fatal("could not open the original pointer")
	}
	must(t, r.PublishLaunch(t.Context(), launch()))
	_, err = readHeld(dir, file, held)
	refused(t, err)
}
