package delivery

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	farol "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settlement"
)

const (
	userSlot = "/Users/somebody/Applications/Farol.app"
	// readyManifest is a whole manifest, as a ready record has it.
	readyManifest = `{"schema":"farol.github-release/1","repository":"legrch/farol","channel":"stable","product":"Farol","bundleId":"io.github.legrch.farol",` +
		`"version":"0.5.35","buildVersion":"90","sourceCommit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sourceTreeDigest":"` + sixtyFour + `","buildId":"` + sixtyFour +
		`","artifactSha256":"` + sixtyFour + `","archiveSha256":"` + sixtyFour + `","archiveName":"Farol-0.5.35-darwin-arm64.zip","archiveSize":100,"platform":"darwin",` +
		`"arch":"arm64","signing":"unsigned","notarized":false,"sourceDirty":false}`
	sixtyFour = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
)

var (
	before  = farol.Build{Digest: "f", Version: "0.5.34", BuildID: "source"}
	after   = farol.Build{Digest: sixtyFour, Version: "0.5.35", BuildID: sixtyFour}
	restart = farol.Operation{ID: name, Source: before, Target: after}
)

// settling is what a start finds of a restart. The forms of the records are those
// of infra/repos/delivery, whose tests play the whole table of folders.
type settling struct {
	repo.SettlementRecords
	steps   []string
	ready   *settlement.Kept
	written int64
	booted  int64
	slot    farol.Build
	journal *farol.Journal
	entries []string
	// measured runs after the slot was measured.
	measured func(calls int)
	calls    int
}

func (s *settling) step(name string) error { s.steps = append(s.steps, name); return nil }

func (s *settling) Marker(string) (*settlement.Marker, error)           { return nil, nil }
func (s *settling) Restore(string) (*settlement.Restore, error)         { return nil, nil }
func (s *settling) Receipt(string) (*settlement.Receipt, []byte, error) { return nil, nil, nil }
func (s *settling) Ready(string) (*settlement.Kept, int64, error) {
	if s.ready == nil {
		return nil, 0, nil
	}
	is := *s.ready
	return &is, s.written, nil
}
func (s *settling) Journal(string, farol.Operation) (*farol.Journal, error) { return s.journal, nil }
func (s *settling) Bound(string, farol.Operation, bool) bool                { return true }
func (s *settling) Entries(string, farol.Operation) ([]string, error)       { return s.entries, nil }
func (s *settling) Keep(_ string, is settlement.Kept) error {
	step := "ready"
	if is.Operation != nil {
		step += " operation"
	}
	if is.Preparation != nil {
		step += " preparation"
	}
	s.ready = &is
	return s.step(step)
}
func (s *settling) KeepReceipt(_ string, is settlement.Receipt, _ int64) error {
	return s.step("receipt " + is.Phase)
}
func (s *settling) KeepRefusal(_ string, _ farol.Operation, code string) error {
	return s.step("refusal " + code)
}
func (s *settling) KeepJournal(_ string, _ *farol.Journal, _ farol.Operation, phase string) error {
	return s.step("journal " + phase)
}
func (s *settling) DropCopy(string, farol.Operation) error { return s.step("drop copy") }
func (s *settling) DropReady(string) error                 { s.ready = nil; return s.step("drop ready") }

func (s *settling) Holds(_ context.Context, _ string, build farol.Build) (bool, error) {
	held := s.slot == build
	if s.calls++; s.measured != nil {
		s.measured(s.calls)
	}
	return held, nil
}

// restarted is a start behind a restart that named this helper.
func restarted(helper *farol.Helper) *machine {
	m := newMachine()
	m.update = settling{
		slot: before, written: 1, entries: []string{settlement.Binding, settlement.Copy},
		ready: &settlement.Kept{Handle: "/handle", Manifest: []byte(readyManifest), Operation: &restart, Named: true, Helper: helper},
	}
	return m
}

func starting(running farol.Build, source *Source) SettleCommand {
	return SettleCommand{Root: root, Slot: userSlot, Source: source, Running: selection.Running{
		Installed: selection.Installed{Version: running.Version, BuildVersion: "89"}, BuildID: running.BuildID, SourceCommit: "a", SourceTreeDigest: "b", Channel: "stable",
	}}
}

func (s *settling) wrote(t *testing.T, want ...string) {
	t.Helper()
	if !slices.Equal(s.steps, want) {
		t.Errorf("steps = %q, want %q", s.steps, want)
	}
}

// refused is the order in which a restart that did not begin is given up.
var refused = []string{"refusal helper_not_started", "ready preparation", "drop copy", "ready"}

func TestARestartThatDidNotBeginIsReadyAgain(t *testing.T) {
	const day = 24 * 60 * 60 * 1000
	for name, row := range map[string]struct {
		helper *farol.Helper
		booted int64
	}{
		"its helper ended":                          {&farol.Helper{PID: 5}, 0},
		"it named no helper, and the Mac restarted": {nil, 2 * day},
	} {
		t.Run(name, func(t *testing.T) {
			m := restarted(row.helper)
			m.update.booted = row.booted
			s := m.service()
			got, err := s.Settle(t.Context(), starting(before, nil))
			if err != nil || got.Outcome != Asked {
				t.Fatalf("%+v %v", got, err)
			}
			m.update.wrote(t, refused...)
			got, err = s.Settle(t.Context(), starting(before, &Source{Digest: "f"}))
			if err != nil || got.Outcome != Offered || got.BlockedBy != settlement.HelperNotStarted || got.Handle != "/handle" {
				t.Fatalf("%+v %v", got, err)
			}
			m.update.wrote(t, refused...)
			if m.cleaned != 1 {
				t.Errorf("cleaned %d times", m.cleaned)
			}
		})
	}
}

func TestARestartThatMayHaveBegunStays(t *testing.T) {
	helper := &farol.Helper{PID: 5}
	for name, row := range map[string]struct {
		helper *farol.Helper
		change func(*machine)
		code   delivery.Code
	}{
		"its helper lives":              {helper, func(m *machine) { m.alive = true }, settlement.HelperUnconfirmed},
		"it named no helper":            {nil, func(m *machine) { m.update.booted = 2 }, settlement.HelperUnconfirmed},
		"nobody knows of the last boot": {nil, func(*machine) {}, settlement.HelperUnconfirmed},
		"something else is installed":   {helper, func(m *machine) { m.update.slot = farol.Build{} }, settlement.IdentityMismatch},
		"the slot changes meanwhile": {helper, func(m *machine) {
			m.update.entries = append(m.update.entries, settlement.Log)
			m.update.measured = func(int) { m.update.slot = after }
		}, settlement.IdentityMismatch},
		"a journal appears meanwhile": {helper, func(m *machine) {
			m.update.entries = append(m.update.entries, settlement.Log)
			m.update.measured = func(calls int) {
				if calls > 1 {
					m.update.journal = &farol.Journal{Operation: restart, Phase: "prepared"}
				}
			}
		}, settlement.IdentityMismatch},
	} {
		t.Run(name, func(t *testing.T) {
			m := restarted(row.helper)
			row.change(m)
			_, err := m.service().Settle(t.Context(), starting(before, nil))
			fails(t, err, row.code, true)
			m.update.wrote(t)
		})
	}
}

// The record that a restart began with is the last to go.
func TestAnEndedRestartIsWrittenBeforeItsRecordGoes(t *testing.T) {
	m := restarted(&farol.Helper{PID: 5})
	m.update.slot, m.update.journal = after, &farol.Journal{Operation: restart, Phase: "launch_requested"}
	got, err := m.service().Settle(t.Context(), starting(after, nil))
	if err != nil || got.Outcome != Ended || got.Phase != settlement.Completed || got.Declined != "" {
		t.Fatalf("%+v %v", got, err)
	}
	m.update.wrote(t, "journal completed", "receipt completed", "drop ready")
	m.took(t, "give up "+root+" /handle")
}

func TestAStartWithNothingToEndAsksForNothing(t *testing.T) {
	m := newMachine()
	got, err := m.service().Settle(t.Context(), starting(before, nil))
	if err != nil || got.Outcome != Idle {
		t.Fatalf("%+v %v", got, err)
	}
	m.took(t)
	m.update.wrote(t)
}
