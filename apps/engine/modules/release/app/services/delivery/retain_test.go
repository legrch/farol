package delivery

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/lease"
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

// A different pending record must not be settled when unpacked cleanup returns.
func TestRetainDoesNotSettleAReplacedPending(t *testing.T) {
	for _, offerFails := range []bool{false, true} {
		t.Run(map[bool]string{false: "offered", true: "offer refused"}[offerFails], func(t *testing.T) {
			m := newMachine()
			s := m.downloaded(t)
			m.replaceAt = "remove package"
			if offerFails {
				m.fails["offer"] = errDisk
			}
			_, err := s.Retain(t.Context(), kept)
			fails(t, err, delivery.StagingUnknown, true)
			if m.pending == nil || m.pending.BuildID != "replacement" {
				t.Errorf("replacement pending was settled: %+v", m.pending)
			}
			if len(m.folders) != 1 {
				t.Errorf("archive was removed: %v", m.folders)
			}
		})
	}
}

func TestCancelledRetainDoesNotMutateTheDownload(t *testing.T) {
	m := newMachine()
	s := m.downloaded(t)
	pending := m.pending
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := s.Retain(ctx, kept)
	fails(t, err, delivery.Cancelled, false)
	m.took(t)
	if m.pending != pending || m.ready != nil || len(m.folders) != 1 {
		t.Errorf("cancelled retain changed download: pending=%+v ready=%+v folders=%v", m.pending, m.ready, m.folders)
	}
}

type stalledRemoval struct {
	unpacked
	during func()
}

func (u stalledRemoval) Remove() error {
	u.during()
	return u.unpacked.Remove()
}

type exclusiveProfile struct {
	*machine
	active bool
}

func (p *exclusiveProfile) Claim(string) (repo.DeliveryOwner, error) {
	if p.active {
		return nil, errDisk
	}
	p.active = true
	return p, nil
}
func (p *exclusiveProfile) Whole() bool { return true }
func (p *exclusiveProfile) Release()    { p.active = false }

func TestRetainKeepsClaimThroughCancelledDiscard(t *testing.T) {
	m := newMachine()
	s := m.downloaded(t)
	profile := &exclusiveProfile{machine: m}
	s.Folders = profile
	next := m.service()
	next.Folders = profile
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.opened.extraction = stalledRemoval{unpacked{machine: m}, func() {
		cancel()
		if got, err := next.Settle(t.Context(), starting(before, nil)); err == nil || got != nil {
			t.Fatal("successor admitted while discarding")
		}
		m.pending = &delivery.Intent{BuildID: "new"}
		m.ready = &delivery.Ready{ID: "new"}
	}}
	got, err := s.Retain(ctx, kept)
	if got != nil || err == nil || profile.active || m.pending == nil || m.pending.BuildID != "new" || m.ready == nil || m.ready.ID != "new" || len(m.folders) != 1 {
		t.Fatal(got, err, m.steps)
	}
	m.took(t, "offer", "remove package")
}

type replacedProfile struct {
	*machine
	replaced bool
}

func (p *replacedProfile) Claim(string) (repo.DeliveryOwner, error) { return p, nil }
func (p *replacedProfile) Current(*lease.Place) bool                { return !p.replaced }

func TestRetainDoesNotFenceASuccessorProfile(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		m := newMachine()
		s := m.downloaded(t)
		profile := &replacedProfile{machine: m}
		s.Folders = profile
		if refuse {
			m.fails["offer"] = errDisk
		}
		m.fails["remove package"] = errDisk
		s.opened.extraction = stalledRemoval{unpacked{machine: m}, func() { profile.replaced = true }}
		got, err := s.Retain(t.Context(), kept)
		if got != nil || err == nil || !profile.replaced || m.pending == nil || len(m.folders) != 1 {
			t.Fatal(got, err, m.steps)
		}
		m.took(t, "offer", "remove package")
	}
}
