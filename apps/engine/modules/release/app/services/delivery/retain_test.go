package delivery

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

func (m *machine) downloaded(t *testing.T) *Service {
	t.Helper()
	s := m.found(t)
	if _, err := s.Download(t.Context(), DownloadCommand{Root: root, BuildID: "build"}); err != nil {
		t.Fatal(err)
	}
	m.steps = nil
	return s
}

var kept = RetainCommand{Root: root, Handle: at + "/handle"}

func TestRetainOffersBeforeItLetsAnythingGo(t *testing.T) {
	m := newMachine()
	s := m.downloaded(t)
	if got, err := s.Retain(t.Context(), kept); err != nil || got.Record != "the offer" {
		t.Fatal(err)
	}
	m.took(t, "offer", "remove package", "settle")
	if *m.ready != (delivery.Ready{Handle: at + "/handle", ID: name, Manifest: newer, Notes: "notes"}) || len(m.folders) != 1 {
		t.Errorf("%+v, %v", m.ready, m.folders)
	}
	// It is offered once.
	_, err := s.Retain(t.Context(), kept)
	fails(t, err, delivery.StagingUnknown, true)
}

func TestAnOfferThatIsNotThereLeavesNothing(t *testing.T) {
	for cause, code := range map[error]delivery.Code{errDisk: delivery.ReadyFailed, errFull: delivery.NoRoom} {
		m := newMachine()
		s := m.downloaded(t)
		m.fails["offer"] = cause
		_, err := s.Retain(t.Context(), kept)
		fails(t, err, code, false)
		m.clean(t)
		m.took(t, "offer", "remove package", "retire", "settle")
	}
}

func TestAnOfferThatMayBeThereKeepsItsArchive(t *testing.T) {
	m := newMachine()
	s := m.downloaded(t)
	m.fails["offer"] = errDisk
	m.ready = &delivery.Ready{}
	_, err := s.Retain(t.Context(), kept)
	fails(t, err, delivery.ReadyUnknown, true)
	m.took(t, "offer")
}

func TestAPackageThatStaysFencesTheUpdates(t *testing.T) {
	m := newMachine()
	s := m.downloaded(t)
	m.fails["remove package"] = errDisk
	_, err := s.Retain(t.Context(), kept)
	fails(t, err, delivery.StagingUnknown, true)
	m.took(t, "offer", "remove package", "fence")
	if m.pending == nil {
		t.Error("the download is settled")
	}
}

func TestDiscardIsForTheUnpackedPackageOnly(t *testing.T) {
	m := newMachine()
	s := m.downloaded(t)
	for _, handle := range []string{"another", kept.Handle, kept.Handle} {
		if _, err := s.Discard(t.Context(), DiscardCommand{Handle: handle}); err != nil {
			t.Fatal(err)
		}
	}
	m.took(t, "remove package")
}
