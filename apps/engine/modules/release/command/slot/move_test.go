package slot

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestPlacementRejectsBeforeDescriptorUse(t *testing.T) {
	build := strings.Repeat("a", 64)
	digest := strings.Repeat("b", 64)
	calls := 0
	place := func(context.Context, *os.File, string, string, []byte) error { calls++; return nil }
	for name, row := range map[string]struct {
		deps Placement
		args []string
	}{
		"missing args":    {Placement{BuildID: build, Place: place}, nil},
		"extra arg":       {Placement{BuildID: build, Place: place}, []string{"--build-id", build, "--ready-sha256", digest, "extra"}},
		"wrong flags":     {Placement{BuildID: build, Place: place}, []string{"--other", build, "--ready-sha256", digest}},
		"different build": {Placement{BuildID: build, Place: place}, []string{"--build-id", strings.Repeat("c", 64), "--ready-sha256", digest}},
		"invalid build":   {Placement{BuildID: "development", Place: place}, []string{"--build-id", "development", "--ready-sha256", digest}},
		"invalid digest":  {Placement{BuildID: build, Place: place}, []string{"--build-id", build, "--ready-sha256", strings.Repeat("B", 64)}},
		"short digest":    {Placement{BuildID: build, Place: place}, []string{"--build-id", build, "--ready-sha256", digest[:63]}},
		"nil place":       {Placement{BuildID: build}, []string{"--build-id", build, "--ready-sha256", digest}},
	} {
		t.Run(name, func(t *testing.T) {
			var flags [2]int
			var errs [2]error
			for i, fd := range []uintptr{inputDescriptor, directoryDescriptor} {
				flags[i], errs[i] = unix.FcntlInt(fd, unix.F_GETFD, 0)
			}
			command := NewPlacement(row.deps)
			if command.Name != "place-verified-update" {
				t.Fatalf("name %q", command.Name)
			}
			if code := command.Run(row.args, nil, nil, io.Discard); code != 2 {
				t.Fatalf("code %d", code)
			}
			if calls != 0 {
				t.Fatal("called Place")
			}
			for i, fd := range []uintptr{inputDescriptor, directoryDescriptor} {
				after, err := unix.FcntlInt(fd, unix.F_GETFD, 0)
				if after != flags[i] || err != errs[i] {
					t.Fatalf("fd %d changed: %d %v -> %d %v", fd, flags[i], errs[i], after, err)
				}
			}
		})
	}
}
