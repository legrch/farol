package download

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
)

type localHost struct{ *host }

type localBody struct{ *host }

func (h *localHost) OpenLocal(_ context.Context, _ string, _ int64) (client.ArchiveBody, error) {
	if err := h.step("openLocal"); err != nil {
		return nil, err
	}
	return localBody{h.host}, nil
}

func (b localBody) Read(p []byte) (int, bool, error) {
	if err := b.step("read"); err != nil {
		return 0, false, err
	}
	return b.host.Read(p)
}

func (h *localHost) Recheck(_ context.Context, _, _ string, _ download.Archive) error {
	return h.step("recheck")
}

func TestLocalImportKeepsOnlyRecheckedBytes(t *testing.T) {
	failure := errors.New("failed")
	for name, row := range map[string]struct {
		chunks  []string
		fail    map[string]error
		steps   []string
		success bool
	}{
		"whole":         {[]string{"archive"}, nil, []string{"openLocal", "create", "read", "write", "read", "sync", "keep", "recheck", "close"}, true},
		"mismatch":      {[]string{"ARCHIVE"}, nil, []string{"openLocal", "create", "read", "write", "read", "empty", "close"}, false},
		"create fails":  {nil, map[string]error{"create": failure}, []string{"openLocal", "create", "close"}, false},
		"keep fails":    {[]string{"archive"}, map[string]error{"keep": failure}, []string{"openLocal", "create", "read", "write", "read", "sync", "keep", "close"}, false},
		"recheck fails": {[]string{"archive"}, map[string]error{"recheck": failure}, []string{"openLocal", "create", "read", "write", "read", "sync", "keep", "recheck", "close"}, false},
		"close fails":   {[]string{"archive"}, map[string]error{"close": failure}, []string{"openLocal", "create", "read", "write", "read", "sync", "keep", "recheck", "close"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			h := &localHost{&host{chunks: row.chunks, fail: row.fail}}
			got, err := NewLocal(h).Import(t.Context(), ImportCommand{Root: "/root", Path: "/source", Archive: archiveOf("archive")})
			if (err == nil) != row.success || (got != nil) != row.success {
				t.Fatalf("result %+v, error %v", got, err)
			}
			if got != nil && got.Handle != "kept" {
				t.Fatalf("handle %q", got.Handle)
			}
			if !slices.Equal(h.steps, row.steps) {
				t.Fatalf("steps %v, want %v", h.steps, row.steps)
			}
		})
	}
}

func TestLocalImportRejectsInvalidArchiveBeforeOpening(t *testing.T) {
	h := &localHost{&host{}}
	got, err := NewLocal(h).Import(t.Context(), ImportCommand{Root: "/root", Path: "/source"})
	if err == nil || got != nil || len(h.steps) != 0 {
		t.Fatalf("result %+v, error %v, steps %v", got, err, h.steps)
	}
}
