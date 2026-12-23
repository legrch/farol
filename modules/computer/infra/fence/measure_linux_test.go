package fence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSurveyMeasuresFixedRootOwnedPaths(t *testing.T) {
	// An inherited PATH decides nothing.
	directory := t.TempDir()
	put(t, filepath.Join(directory, "bash"), "#!/bin/sh\n", 0o755)
	t.Setenv("PATH", directory)
	s, err := Survey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.Tools[0].Path != Shell || len(s.Engine.SHA256) != 64 || !filepath.IsAbs(s.Engine.Path) || !s.Covers(Shell) {
		t.Fatalf("%+v", s)
	}
	for _, tool := range s.Tools {
		if !strings.HasPrefix(tool.Path, "/usr/") || len(tool.SHA256) != 64 {
			t.Error(tool)
		}
	}
	if !slices.Contains(s.Path, "/usr/bin") || slices.Contains(s.Path, directory) {
		t.Fatal(s.Path)
	}
	again, err := Tools(context.Background())
	if err != nil || !slices.Equal(again, s.Tools) {
		t.Fatal(again, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Tools(ctx); err == nil {
		t.Fatal("a cancelled measurement answered")
	}
}

func TestOwnedRefusesAnotherUsersDirectory(t *testing.T) {
	if owned("/usr") != nil || !errors.Is(owned("/not-there"), os.ErrNotExist) {
		t.Fatal(owned("/usr"), owned("/not-there"))
	}
	link := filepath.Join(t.TempDir(), "usr")
	if err := os.Symlink("/usr", link); err != nil {
		t.Fatal(err)
	}
	if owned(link) == nil || owned("/tmp") == nil {
		t.Fatal("a link or a shared directory was trusted")
	}
	if os.Geteuid() != 0 && owned(filepath.Dir(link)) == nil {
		t.Fatal("this user's directory was trusted")
	}
}
