package delivery

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
)

type localImportHost struct{ *machine }

func (h localImportHost) BringLocal(_ context.Context, folder, path string, archive download.Archive) (string, error) {
	if folder != at || path != "/archive" || archive.Size != 100 || archive.SHA256 != sixtyFour {
		return "", errDisk
	}
	if h.during != nil {
		h.during()
	}
	return at + "/handle", h.step("local")
}

func (h localImportHost) OfferNew(root string, value delivery.Ready) (string, error) {
	if h.ready != nil {
		return "", errDisk
	}
	return h.Offer(root, value)
}

func localImportMachine() (*machine, *Service, SettleCommand) {
	m := newMachine()
	m.update.slot = before
	s := m.service()
	h := localImportHost{m}
	s.Local, s.Fresh = h, h
	return m, s, starting(before, &Source{Digest: before.Digest, Image: delivery.Image{Slot: userSlot}})
}

func TestLocalImportStagesAndOffers(t *testing.T) {
	m, s, start := localImportMachine()
	got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
	if err != nil || got == nil || got.Record != "the offer" {
		t.Fatalf("result %+v, error %v", got, err)
	}
	m.took(t, "begin downloading", "make", "begin downloading made", "local", "begin verifying made", "select", "open /download-"+name, "offer", "remove package", "settle")
	if m.ready == nil || m.ready.Handle != at+"/handle" || m.pending != nil {
		t.Fatalf("ready %+v pending %+v", m.ready, m.pending)
	}
}

func TestLocalImportRejectsBeforeBringing(t *testing.T) {
	for label, change := range map[string]func(*machine, *SettleCommand, *[]byte){
		"invalid manifest": func(_ *machine, _ *SettleCommand, b *[]byte) { *b = []byte("{}") },
		"older build": func(_ *machine, _ *SettleCommand, b *[]byte) {
			*b = []byte(strings.Replace(readyManifest, `"version":"0.5.35"`, `"version":"0.5.33"`, 1))
		},
		"pending":           func(m *machine, _ *SettleCommand, _ *[]byte) { m.pending = &delivery.Intent{} },
		"existing ready":    func(m *machine, _ *SettleCommand, _ *[]byte) { m.ready = &delivery.Ready{} },
		"mismatched source": func(_ *machine, c *SettleCommand, _ *[]byte) { c.Source.Digest = "other" },
	} {
		t.Run(label, func(t *testing.T) {
			m, s, start := localImportMachine()
			manifest := []byte(readyManifest)
			change(m, &start, &manifest)
			got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: manifest})
			if err == nil || got != nil || slices.Contains(m.steps, "local") || slices.Contains(m.steps, "offer") {
				t.Fatalf("result %+v error %v steps %v", got, err, m.steps)
			}
		})
	}
}

func TestLocalImportUnknownKeepsPending(t *testing.T) {
	m, s, start := localImportMachine()
	m.fails["local"] = download.Uncertain(download.ReasonCleanup)
	got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
	if err == nil || got != nil || m.pending == nil || slices.Contains(m.steps, "offer") {
		t.Fatalf("result %+v error %v pending %+v steps %v", got, err, m.pending, m.steps)
	}
}

func TestLocalImportDoesNotOverwriteAnOfferAppearingDuringImport(t *testing.T) {
	m, s, start := localImportMachine()
	other := &delivery.Ready{Handle: "/other"}
	m.during = func() { m.ready = other }
	got, err := s.Import(t.Context(), ImportCommand{Start: start, Path: "/archive", Manifest: []byte(readyManifest)})
	if err == nil || got != nil || m.ready != other || slices.Contains(m.steps, "offer") {
		t.Fatalf("result %+v error %v ready %+v steps %v", got, err, m.ready, m.steps)
	}
}
