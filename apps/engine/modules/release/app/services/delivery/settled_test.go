package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/repo"
	farol "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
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
	ready   *settled.Kept
	receipt *settled.Receipt
	record  settled.Record
	// refused is whether a refusal is on the disk.
	refused bool
	booted  int64
	slot    farol.Build
	journal *farol.Journal
	entries []string
	// measured runs after the slot was measured.
	measured func(calls int)
	calls    int
	// shared is the place the binding of the restart names.
	shared bool
	// cut runs at a step, before anything of it is on the disk.
	cut func(step string) error
}

func (s *settling) step(name string) error {
	s.steps = append(s.steps, name)
	if s.cut != nil {
		return s.cut(name)
	}
	return nil
}

func (s *settling) Marker(string) (*settled.Marker, error)   { return nil, nil }
func (s *settling) Restore(string) (*settled.Restore, error) { return nil, nil }
func (s *settling) Receipt(string) (*settled.Receipt, []byte, error) {
	return s.receipt, nil, nil
}
func (s *settling) Ready(string) (*settled.Kept, settled.Record, error) {
	if s.ready == nil {
		return nil, settled.Record{}, nil
	}
	is := *s.ready
	return &is, s.record, nil
}
func (s *settling) Journal(string, farol.Operation) (*farol.Journal, error) { return s.journal, nil }
func (s *settling) Allocate(context.Context, string, farol.Operation, bool, func() bool) (*delivery.Identity, error) {
	panic("a start allocated a new operation")
}
func (s *settling) MatchingRefusal(string, farol.Operation, string) bool {
	panic("unexpected live refusal")
}
func (s *settling) Staged(string, farol.Operation, bool, delivery.Identity, settled.Removal) bool {
	panic("a start tried to dispatch")
}
func (s *settling) Bound(_ string, _ farol.Operation, shared bool) bool { return shared == s.shared }
func (s *settling) Entries(string, farol.Operation) ([]string, error)   { return s.entries, nil }
func (s *settling) Keep(_ string, is settled.Kept, _ string) (string, error) {
	step := "ready"
	if is.Operation != nil {
		step += " operation"
	}
	if is.Preparation != nil {
		step += " preparation"
	}
	if err := s.step(step); err != nil {
		return "", err
	}
	s.ready, s.record.Digest = &is, step
	return step, nil
}
func (s *settling) KeepReceipt(_ string, is settled.Receipt, _ int64) error {
	return s.step("receipt " + is.Phase)
}
func (s *settling) KeepRefusal(_ string, _ farol.Operation, code string) error {
	s.refused = true
	return s.step("refusal " + code)
}
func (s *settling) Refused(_ string, target farol.Build) (bool, error) {
	return s.refused && target == after, nil
}
func (s *settling) KeepJournal(_ string, _ *farol.Journal, _ farol.Operation, phase string) error {
	return s.step("journal " + phase)
}
func (s *settling) DropCopy(string, farol.Operation, bool, settled.Removal, *delivery.Identity) error {
	return s.step("drop copy")
}
func (s *settling) DropReady(string, string, repo.DeliveryOwner) error {
	s.ready = nil
	return s.step("drop ready")
}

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
		slot: before, record: settled.Record{Digest: "restart", Written: 1}, entries: []string{settled.Binding, settled.Copy},
		ready: &settled.Kept{Handle: "/handle", Manifest: []byte(readyManifest), Operation: &restart, Named: true, Helper: helper},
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
	const minute = 60_000
	for name, row := range map[string]struct {
		helper *farol.Helper
		booted int64
		slot   string
	}{
		"its helper ended":                          {&farol.Helper{PID: 5}, 0, userSlot},
		"it named no helper, and the Mac restarted": {nil, 11 * minute, userSlot},
		"the same in the shared slot":               {nil, 11 * minute, sharedSlot},
	} {
		t.Run(name, func(t *testing.T) {
			m := restarted(row.helper)
			m.update.booted, m.update.shared = row.booted, row.slot == sharedSlot
			start := func(source *Source) SettleCommand {
				command := starting(before, source)
				command.Slot = row.slot
				return command
			}
			s := m.service()
			got, err := s.Settle(t.Context(), start(nil))
			if err != nil || got.Outcome != Asked {
				t.Fatalf("%+v %v", got, err)
			}
			m.update.wrote(t, refused...)
			got, err = s.Settle(t.Context(), start(&Source{Digest: "f"}))
			if err != nil || got.Outcome != Offered || got.BlockedBy != settled.HelperNotStarted || got.Handle != "/handle" || got.Record != "ready" {
				t.Fatalf("%+v %v", got, err)
			}
			m.update.wrote(t, refused...)
			if m.cleaned != 1 {
				t.Errorf("cleaned %d times", m.cleaned)
			}
			// The refusal outlives the process that wrote it.
			for range 2 {
				got, err = m.service().Settle(t.Context(), start(&Source{Digest: "f"}))
				if err != nil || got.Outcome != Offered || got.BlockedBy != settled.HelperNotStarted || got.Record != "ready" {
					t.Fatalf("a later start: %+v %v", got, err)
				}
			}
			m.update.wrote(t, refused...)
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
		"its helper lives":              {helper, func(m *machine) { m.alive = true }, settled.HelperUnconfirmed},
		"it named no helper":            {nil, func(m *machine) { m.update.booted = 2 }, settled.HelperUnconfirmed},
		"nobody knows of the last boot": {nil, func(*machine) {}, settled.HelperUnconfirmed},
		"something else is installed":   {helper, func(m *machine) { m.update.slot = farol.Build{} }, settled.IdentityMismatch},
		"the slot changes meanwhile": {helper, func(m *machine) {
			m.update.entries = append(m.update.entries, settled.Log)
			m.update.measured = func(int) { m.update.slot = after }
		}, settled.IdentityMismatch},
		"a journal appears meanwhile": {helper, func(m *machine) {
			m.update.entries = append(m.update.entries, settled.Log)
			m.update.measured = func(calls int) {
				if calls > 1 {
					m.update.journal = &farol.Journal{Operation: restart, Phase: "prepared"}
				}
			}
		}, settled.IdentityMismatch},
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
	if err != nil || got.Outcome != Ended || got.Phase != settled.Completed || got.Declined != "" {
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

// A receipt of the shared slot is history once a later build was installed by hand:
// it needs no journal, only that the running build is the accepted one.
func TestAReceiptBehindAHandInstalledBuildOnlyNeedsTheSource(t *testing.T) {
	later := farol.Build{Digest: "l", Version: "0.5.36", BuildID: "later"}
	m := newMachine()
	m.update.receipt = &settled.Receipt{
		Kept: settled.Kept{Handle: "/handle", Manifest: []byte(readyManifest), Operation: &restart}, Phase: settled.Completed, Running: after.BuildID,
	}
	s := m.service()
	settle := func(source *Source) (*SettleResult, error) {
		command := starting(later, source)
		command.Slot = sharedSlot
		return s.Settle(t.Context(), command)
	}
	if got, err := settle(nil); err != nil || got.Outcome != Asked {
		t.Fatalf("%+v %v", got, err)
	}
	_, err := settle(&Source{})
	fails(t, err, settled.AcceptedUnconfirmed, true)
	if got, err := settle(&Source{Digest: "l"}); err != nil || got.Outcome != Idle {
		t.Fatalf("%+v %v", got, err)
	}
	m.update.wrote(t)
}

// A restart belongs to the place that its binding names.
func TestARestartOfAnotherPlaceStays(t *testing.T) {
	for slot, shared := range map[string]bool{userSlot: false, sharedSlot: true} {
		for _, names := range []bool{false, true} {
			m := restarted(&farol.Helper{PID: 5})
			m.update.slot, m.update.shared = after, names
			m.update.journal = &farol.Journal{Operation: restart, Phase: settled.Completed}
			command := starting(after, nil)
			command.Slot = slot
			_, err := m.service().Settle(t.Context(), command)
			if names != shared {
				fails(t, err, settled.BindingUnconfirmed, true)
				m.update.wrote(t)
			} else if err != nil {
				t.Fatal(slot, err)
			}
		}
	}
}

// The copy is gone and the record still says that one was being made. The next
// start ends that from what it finds: the archive was never given up, and nothing
// here can start a helper. What it cannot tell stays.
func TestAStartEndsACopyThatWentWithoutItsRecord(t *testing.T) {
	for name, cut := range map[string]func(){
		"the disk refused the record":  func() {},
		"the engine was killed before": func() { panic("killed") },
	} {
		for from, helper := range map[string]*farol.Helper{"a copy being made": nil, "a helper that did nothing": {PID: 5}} {
			for after, row := range map[string]struct {
				change func(*machine)
				code   delivery.Code
			}{
				"nothing changed":        {func(*machine) {}, ""},
				"a journal is there":     {func(m *machine) { m.update.journal = &farol.Journal{Operation: restart, Phase: "prepared"} }, settled.PreparationUnknown},
				"another build is there": {func(m *machine) { m.update.slot = farol.Build{} }, settled.PreparationUnknown},
			} {
				t.Run(name+", "+from+", "+after, func(t *testing.T) {
					m := restarted(helper)
					if helper == nil {
						m.update.ready.Preparation, m.update.ready.Operation, m.update.ready.Named = m.update.ready.Operation, nil, false
					}
					m.update.cut = func(step string) error {
						if step != "ready" {
							return nil
						}
						cut()
						return errors.New("refused")
					}
					func() {
						defer func() { _ = recover() }()
						_, err := m.service().Settle(t.Context(), starting(before, nil))
						fails(t, err, settled.Unavailable, true)
					}()
					if n := len(m.update.steps); n < 2 || m.update.steps[n-2] != "drop copy" || m.update.ready.Preparation == nil {
						t.Fatalf("not cut there: %q %+v", m.update.steps, m.update.ready)
					}
					m.took(t)

					m.update.cut, m.update.steps = nil, nil
					row.change(m)
					s := m.service()
					got, err := s.Settle(t.Context(), starting(before, nil))
					if row.code != "" {
						fails(t, err, row.code, true)
						m.update.wrote(t)
						m.took(t)
						return
					}
					if err != nil || got.Outcome != Asked {
						t.Fatalf("%+v %v", got, err)
					}
					m.update.wrote(t, "drop copy", "ready")
					got, err = s.Settle(t.Context(), starting(before, &Source{Digest: "f"}))
					if err != nil || got.Outcome != Offered || got.Handle != "/handle" {
						t.Fatalf("%+v %v", got, err)
					}
					m.update.wrote(t, "drop copy", "ready")
				})
			}
		}
	}
}

func TestUnprepareOnlyGivesUpTheExactUndispatchedCopy(t *testing.T) {
	for label, change := range map[string]func(*settling){
		"helper log":                 func(d *settling) { d.entries = append(d.entries, settled.Log) },
		"unknown entry":              func(d *settling) { d.entries = append(d.entries, "other") },
		"changed during measurement": func(d *settling) { d.measured = func(int) { d.record.Digest = "another" } },
		"same preparation":           nil,
		"missing witness":            func(d *settling) { d.ready.Staged = nil },
		"other record":               func(d *settling) { d.record.Digest = "another" },
		"other operation":            func(d *settling) { op := restart; op.ID = "other"; d.ready.Preparation = &op },
		"no preparation":             func(d *settling) { d.ready.Preparation = nil },
		"already dispatched":         func(d *settling) { d.ready.Operation = &restart },
		"named helper":               func(d *settling) { d.ready.Named = true },
		"journal":                    func(d *settling) { d.journal = &farol.Journal{Operation: restart} },
		"other binding":              func(d *settling) { d.shared = true },
		"other slot content":         func(d *settling) { d.slot = after },
		"no archive":                 func(d *settling) { d.ready.GivenUp = true },
		"no record":                  func(d *settling) { d.ready = nil },
	} {
		t.Run(label, func(t *testing.T) {
			m := restarted(nil)
			d := &m.update
			d.ready.Operation, d.ready.Preparation, d.ready.Named = nil, &restart, false
			d.ready.Staged = &delivery.Identity{Device: "1", Inode: "2"}
			if change != nil {
				change(d)
			}
			got, err := m.service().Unprepare(t.Context(), UnprepareCommand{Root: root, Slot: userSlot, Version: before.Version, BuildID: before.BuildID, OperationID: restart.ID, Record: "restart"})
			if change != nil {
				var failure *delivery.Failure
				if got != nil || !errors.As(err, &failure) || !failure.Unknown {
					t.Fatalf("%+v %v", got, err)
				}
				d.wrote(t)
				return
			}
			if err != nil || got.Record != "ready" || d.ready.Preparation != nil || d.ready.Handle != "/handle" {
				t.Fatalf("%+v %v", got, err)
			}
			d.wrote(t, "drop copy", "ready")
		})
	}
}

func TestALostWithdrawalLeavesThePreparationForAStart(t *testing.T) {
	for _, step := range []string{"drop copy", "ready"} {
		t.Run(step, func(t *testing.T) {
			m := restarted(nil)
			d := &m.update
			d.ready.Operation, d.ready.Preparation, d.ready.Named = nil, &restart, false
			d.ready.Staged = &delivery.Identity{Device: "1", Inode: "2"}
			d.cut = func(name string) error {
				if name == step {
					return errors.New("lost")
				}
				return nil
			}
			got, err := m.service().Unprepare(t.Context(), UnprepareCommand{Root: root, Slot: userSlot, Version: before.Version, BuildID: before.BuildID, OperationID: restart.ID, Record: "restart"})
			fails(t, err, settled.Unavailable, true)
			if got != nil || d.ready.Preparation == nil {
				t.Fatalf("%+v %+v", got, d.ready)
			}
			if step == "ready" {
				d.wrote(t, "drop copy", "ready")
			} else {
				d.wrote(t, "drop copy")
			}
			d.cut, d.steps = nil, nil
			settledAgain, err := m.service().Settle(t.Context(), starting(before, nil))
			if err != nil || settledAgain.Outcome != Asked {
				t.Fatalf("%+v %v", settledAgain, err)
			}
			d.wrote(t, "drop copy", "ready")
		})
	}
}

func TestStartupChangedReadyDuringMeasurement(t *testing.T) {
	m := restarted(nil)
	d := &m.update
	d.ready.Operation, d.ready.Preparation, d.ready.Named = nil, &restart, false
	d.ready.Staged = &delivery.Identity{Device: "1", Inode: "2"}
	d.measured = func(int) {
		other := *d.ready
		other.Handle = "/another"
		d.ready = &other
		d.record.Digest = "another"
	}
	got, err := m.service().Settle(t.Context(), starting(before, nil))
	if got != nil {
		t.Fatalf("got %+v", got)
	}
	fails(t, err, settled.PreparationUnknown, true)
	d.wrote(t)
	if d.ready.Handle != "/another" || d.record.Digest != "another" {
		t.Fatalf("replacement changed: %+v %+v", d.ready, d.record)
	}
}

func TestFreshSettleAdmitsOnlyTheOriginalLegacyPair(t *testing.T) {
	for _, replace := range []bool{false, true} {
		m := restarted(nil)
		m.update.ready = &settled.Kept{Handle: "/handle", Manifest: []byte(readyManifest)}
		m.pending = &delivery.Intent{BuildID: sixtyFour, ArchiveSHA256: sixtyFour}
		if replace {
			m.replaceAt = "remove package"
		}
		got, err := m.service().Settle(t.Context(), starting(before, &Source{Digest: "f"}))
		if replace {
			if err == nil || got != nil || m.pending == nil || m.pending.BuildID != "replacement" {
				t.Fatal("lost changed pending", got, err, m.steps)
			}
		} else if err != nil || got == nil || got.Outcome != Offered || m.pending != nil {
			t.Fatal("legacy recovery", got, err, m.steps)
		}
	}
}

// dispatchRecords observes the expected durable record and staged witness.
type dispatchRecords struct {
	*handoffRecords
	expected    string
	stagedCalls int
}

func (r *dispatchRecords) Keep(root string, kept settled.Kept, expected string) (string, error) {
	r.expected = expected
	return r.handoffRecords.Keep(root, kept, expected)
}

func (r *dispatchRecords) Staged(root string, op farol.Operation, shared bool, id delivery.Identity, how settled.Removal) bool {
	r.stagedCalls++
	return id == *r.ready.Staged && r.handoffRecords.Staged(root, op, shared, id, how)
}

func TestDispatchIntentReturnsDetachedDurableWitness(t *testing.T) {
	h, m, records, _, _ := handoffFixture()
	m.update.ready.Preparation, m.update.ready.Operation = m.update.ready.Operation, nil
	witness := *m.update.ready.Staged
	r := &dispatchRecords{handoffRecords: records}
	h.Service.Updates = r
	cmd := DispatchIntentCommand{Root: root, Slot: userSlot, Version: before.Version, BuildID: before.BuildID, OperationID: restart.ID, Record: "restart"}
	got, err := h.Service.DispatchIntent(t.Context(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	if got.Record != "ready operation" || got.operation != restart || got.staged != witness || r.expected != "restart" || r.stagedCalls < 2 {
		t.Fatalf("result %+v, expected record %q, staged checks %d", got, r.expected, r.stagedCalls)
	}
	*m.update.ready.Operation = farol.Operation{}
	*m.update.ready.Staged = delivery.Identity{}
	if got.operation != restart || got.staged != witness {
		t.Fatal("result aliases durable witness")
	}
	encoded, err := json.Marshal(got)
	if err != nil || string(encoded) != `{"Record":"ready operation"}` {
		t.Fatalf("wire representation: %s, %v", encoded, err)
	}
}

func TestDispatchIntentRejectsStaleDigestAndStaged(t *testing.T) {
	for _, stale := range []string{"record", "staged"} {
		t.Run(stale, func(t *testing.T) {
			h, m, records, _, _ := handoffFixture()
			m.update.ready.Preparation, m.update.ready.Operation = m.update.ready.Operation, nil
			r := &dispatchRecords{handoffRecords: records}
			h.Service.Updates = r
			cmd := DispatchIntentCommand{Root: root, Slot: userSlot, Version: before.Version, BuildID: before.BuildID, OperationID: restart.ID, Record: "restart"}
			if stale == "record" {
				cmd.Record = "stale"
			} else {
				r.valid = false
			}
			if got, err := h.Service.DispatchIntent(t.Context(), cmd); err == nil || got != nil || r.expected != "" || m.update.ready.Operation != nil {
				t.Fatalf("accepted stale %s: %+v, %v", stale, got, err)
			}
		})
	}
}
