package download

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

// host is the source, its body, the stage and its file, with one step to fail.
type host struct {
	steps  []string
	chunks []string
	data   []byte
	ended  error
	fail   map[string]error
}

func (h *host) step(name string) error {
	h.steps = append(h.steps, name)
	return h.fail[name]
}

func (h *host) Open(context.Context, string, int64) (client.ArchiveBody, error) {
	return h, h.step("open")
}

func (h *host) Read(p []byte) (int, bool, error) {
	if len(h.chunks) == 0 {
		return 0, h.ended == nil, h.ended
	}
	count := copy(p, h.chunks[0])
	h.chunks = h.chunks[1:]
	return count, false, nil
}
func (h *host) Close() error                              { return h.step("close") }
func (h *host) Create(string) (client.ArchiveFile, error) { return file{h}, h.step("create") }
func (h *host) Reclaim(string, string, download.Archive) error {
	return h.step("reclaim")
}

type file struct{ *host }

func (f file) Write(p []byte) (int, error) {
	f.data = append(f.data, p...)
	return len(p), f.step("write")
}
func (f file) Got() download.Archive { return archiveOf(string(f.data)) }
func (f file) Sync() error           { return f.step("sync") }
func (f file) Keep() (string, error) { return "kept", f.step("keep") }
func (f file) Empty() error          { return f.step("empty") }

func archiveOf(text string) download.Archive {
	sum := sha256.Sum256([]byte(text))
	return download.Archive{Size: int64(len(text)), SHA256: hex.EncodeToString(sum[:])}
}

func TestDownloadEndsEveryFileItMakesOnce(t *testing.T) {
	full := download.Refuse(selection.DiskFull, download.ReasonDisk)
	cut := download.Refuse(selection.Interrupted, download.ReasonStream)
	unknown := download.Uncertain(download.ReasonCleanup)
	for name, row := range map[string]struct {
		got   []string
		ended error
		fail  map[string]error
		want  error
		steps []string
	}{
		"whole":         {[]string{"ar", "chive"}, nil, nil, nil, []string{"open", "create", "write", "write", "sync", "keep", "close"}},
		"not opened":    {nil, nil, map[string]error{"open": cut}, cut, []string{"open"}},
		"no folder":     {nil, nil, map[string]error{"create": full}, full, []string{"open", "create", "close"}},
		"no room":       {[]string{"ar"}, nil, map[string]error{"write": full}, full, []string{"open", "create", "write", "empty", "close"}},
		"cut":           {[]string{"ar"}, cut, nil, cut, []string{"open", "create", "write", "empty", "close"}},
		"not durable":   {[]string{"archive"}, nil, map[string]error{"sync": full}, full, []string{"open", "create", "write", "sync", "empty", "close"}},
		"replaced":      {[]string{"archive"}, nil, map[string]error{"keep": unknown}, unknown, []string{"open", "create", "write", "sync", "keep", "close"}},
		"not emptied":   {[]string{"ar"}, cut, map[string]error{"empty": unknown}, unknown, []string{"open", "create", "write", "empty", "close"}},
		"close ignored": {[]string{"archive"}, nil, map[string]error{"close": cut}, nil, []string{"open", "create", "write", "sync", "keep", "close"}},
	} {
		h := &host{chunks: row.got, ended: row.ended, fail: row.fail}
		result, err := New(h, h).Download(context.Background(), DownloadCommand{Archive: archiveOf("archive")})
		if !errors.Is(err, row.want) || (err == nil) != (result != nil) || !slices.Equal(h.steps, row.steps) {
			t.Errorf("%s: %v %v after %v", name, result, err, h.steps)
		}
	}
}

func TestDownloadRefusesOtherBytesAndReportsProgress(t *testing.T) {
	for text, want := range map[string]selection.Refusal{"arch": selection.ReleaseMismatch, "ARCHIVE": selection.ChecksumMismatch} {
		h := &host{chunks: []string{text[:2], text[2:]}}
		var progress []int64
		_, err := New(h, h).Download(context.Background(), DownloadCommand{
			Archive: archiveOf("archive"), Progress: func(received int64) { progress = append(progress, received) },
		})
		var failure *download.Failure
		if !errors.As(err, &failure) || failure.Refusal != want || failure.Unknown || !slices.Contains(h.steps, "empty") || slices.Contains(h.steps, "sync") {
			t.Errorf("%s: %v after %v", text, err, h.steps)
		}
		if !slices.Equal(progress, []int64{2, int64(len(text))}) {
			t.Errorf("%s: progress %v", text, progress)
		}
	}
}

func TestDownloadCancelledAtItsEndIsNotKept(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	h := &host{chunks: []string{"archive"}}
	_, err := New(h, h).Download(ctx, DownloadCommand{Archive: archiveOf("archive"), Progress: func(int64) { cancel() }})
	var failure *download.Failure
	if !errors.As(err, &failure) || failure.Refusal != selection.Interrupted || slices.Contains(h.steps, "keep") || !slices.Contains(h.steps, "empty") {
		t.Fatalf("%v after %v", err, h.steps)
	}
}

func TestNothingIsAskedOrChangedForAnImpossibleArchive(t *testing.T) {
	h := &host{}
	service := New(h, h)
	if _, err := service.Download(context.Background(), DownloadCommand{}); err == nil {
		t.Error("downloaded")
	}
	if _, err := service.Reclaim(context.Background(), ReclaimCommand{}); err == nil {
		t.Error("reclaimed")
	}
	if len(h.steps) != 0 {
		t.Errorf("steps %v", h.steps)
	}
}

func TestReclaimCarriesWhatTheStageSays(t *testing.T) {
	unknown := download.Uncertain(download.ReasonCleanup)
	for _, want := range []error{nil, unknown} {
		h := &host{fail: map[string]error{"reclaim": want}}
		result, err := New(h, h).Reclaim(context.Background(), ReclaimCommand{Archive: archiveOf("archive")})
		if !errors.Is(err, want) || (err == nil) != (result != nil) {
			t.Errorf("reclaim = %v %v, want %v", result, err, want)
		}
	}
}
