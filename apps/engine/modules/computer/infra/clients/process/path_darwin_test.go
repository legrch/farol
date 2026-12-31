//go:build darwin

package process

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDescriptorPathReportsThePhysicalNameNotTheOpenedSpelling(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target, alias := filepath.Join(root, "target"), filepath.Join(root, "alias")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, alias); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(alias)
	if err != nil {
		t.Fatal(err)
	}
	got, err := platformDescriptorPath(file.Fd())
	if err != nil || got != target {
		t.Fatal(got, err)
	}
	fd := file.Fd()
	file.Close()
	if got, err := platformDescriptorPath(fd); err == nil || got != "" {
		t.Fatal("closed descriptor named a path", got)
	}
}
