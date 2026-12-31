package operation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
)

const (
	one   = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	other = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"
)

var (
	background = context.Background()
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type fixed struct{ at time.Time }

func (c *fixed) Now() time.Time                           { return c.at }
func (c *fixed) After(time.Duration, func()) client.Alarm { panic("the ledger arms no alarm") }

type logged []string

func (l *logged) Println(words ...any) { *l = append(*l, fmt.Sprint(words...)) }

// store is the real repository with its answers open to change.
type store struct {
	repo.Operations
	// saved, if given, replaces the save; write is the real one.
	saved   func(write func() error, hold repo.OperationHold) error
	persist func() error
	loaded  func() error
	// read, if given, runs once, after the next record is read.
	read  func()
	calls []string
}

func (s *store) Load(ctx context.Context) (operation.Record, bool, error) {
	s.calls = append(s.calls, "load")
	if s.loaded != nil {
		if err := s.loaded(); err != nil {
			return operation.Record{}, false, err
		}
	}
	record, found, err := s.Operations.Load(ctx)
	if run := s.read; run != nil {
		s.read = nil
		run()
	}
	return record, found, err
}

func (s *store) Save(ctx context.Context, next operation.Record, hold repo.OperationHold) error {
	s.calls = append(s.calls, "save")
	write := func() error { return s.Operations.Save(ctx, next, hold) }
	if s.saved != nil {
		return s.saved(write, hold)
	}
	return write()
}

func (s *store) Persist(ctx context.Context) error {
	s.calls = append(s.calls, "persist")
	if s.persist != nil {
		if err := s.persist(); err != nil {
			return err
		}
	}
	return s.Operations.Persist(ctx)
}

// landsUnknown writes and then answers that it cannot prove it, as a failed sync
// of the directory does.
func landsUnknown(write func() error, _ repo.OperationHold) error {
	return errors.Join(repo.ErrOperationUnknown, write())
}

// disk is one profile: its state directory, its clock and what it logged.
type disk struct {
	save  peer.SaveObservation
	t     *testing.T
	state string
	clock *fixed
	log   *logged
}

func profile(t *testing.T) *disk {
	t.Helper()
	return &disk{save: savedObservation,
		t: t, state: filepath.Join(t.TempDir(), "farol-state"),
		clock: &fixed{time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}, log: &logged{},
	}
}

// process is one run of the app over the profile: its own store and service.
func (d *disk) process() (*Service, *store) {
	d.t.Helper()
	records, err := operationrepo.New(d.state)
	must(d.t, err)
	admission, err := lease.NewAdmission(d.state, "test-build")
	must(d.t, err)
	kept := &store{Operations: records}
	s, err := New(Dependencies{SaveObservation: d.save, Gate: gate.New(), Records: kept, Lease: admission, Clock: d.clock, Log: d.log})
	must(d.t, err)
	return s, kept
}

// opened is a process that has recovered the journal.
func (d *disk) opened() (*Service, *store) {
	d.t.Helper()
	s, kept := d.process()
	_, err := s.Recover(background, RecoverCommand{})
	must(d.t, err)
	kept.calls = nil
	return s, kept
}

func (d *disk) path() string {
	return filepath.Join(d.state, "chatgpt-task-journal", "chatgpt-task-journal.json")
}

// file is the stored text of the journal, "" for none.
func (d *disk) file() string {
	d.t.Helper()
	data, err := os.ReadFile(d.path())
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	must(d.t, err)
	return string(data)
}

func prepare(s *Service, id string) error {
	_, err := s.Prepare(background, PrepareCommand{ID: id, Kind: operation.Readonly})
	return err
}

func intent(s *Service, id string) error {
	_, err := s.Intent(background, IntentCommand{ID: id})
	return err
}

func retain(s *Service, id string) error {
	_, err := s.Retain(background, RetainCommand{ID: id, Result: operation.Result{State: operation.Completed}})
	return err
}

func acknowledge(s *Service, id string) error {
	_, err := s.Acknowledge(background, AcknowledgeCommand{ID: id})
	return err
}

func discard(s *Service, id string) error {
	_, err := s.Discard(background, DiscardCommand{ID: id})
	return err
}

// given is a result as the shared table hands it over.
type given struct {
	State                          string
	Code, StagingCleanup           *string
	DeltaCount, ObservedCharacters int64
	AttachmentCount, TotalBytes    int64
}

func (g *given) result() operation.Result {
	text := func(value *string) string {
		if value == nil {
			return ""
		}
		return *value
	}
	return operation.Result{
		State: operation.State(g.State), Code: text(g.Code), Deltas: g.DeltaCount, Characters: g.ObservedCharacters,
		Attachments: g.AttachmentCount, Bytes: g.TotalBytes, Cleanup: operation.Cleanup(text(g.StagingCleanup)),
	}
}

type step struct {
	Do, At, ID, Kind, Expect string
	Result                   *given
	File                     json.RawMessage
	Outstanding              *string
}

type sequence struct {
	Name, Journal, Attempt string
	Seed                   *string
	Steps                  []step
}

func table(t *testing.T) []sequence {
	t.Helper()
	data, err := os.ReadFile("../../../../../../../tests/fixtures/chatgpt-task-journal.json")
	must(t, err)
	var read struct{ Sequences []sequence }
	must(t, json.Unmarshal(data, &read))
	if len(read.Sequences) < 10 {
		t.Fatal("the table lost its sequences", len(read.Sequences))
	}
	return read.Sequences
}

func perform(s *Service, c step) error {
	var result operation.Result
	if c.Result != nil {
		result = c.Result.result()
	}
	switch c.Do {
	case "prepare":
		_, err := s.Prepare(background, PrepareCommand{ID: c.ID, Kind: operation.Kind(c.Kind)})
		return err
	case "intent":
		return intent(s, c.ID)
	case "retain", "refuse":
		_, err := s.Retain(background, RetainCommand{ID: c.ID, Result: result, BeforeDispatch: c.Do == "refuse"})
		return err
	case "acknowledge":
		return acknowledge(s, c.ID)
	case "discard":
		return discard(s, c.ID)
	}
	return fmt.Errorf("unknown step %s", c.Do)
}

// recovered restarts and answers the phase of what waits for delivery.
func recovered(t *testing.T, s *Service) string {
	t.Helper()
	result, err := s.Recover(background, RecoverCommand{})
	must(t, err)
	if result.Outstanding != (result.Record.ID != "") {
		t.Fatal("a record without its flag", result)
	}
	return string(result.Record.Phase)
}

// The table states the steps of the builds before this one: under the same clocks
// the same steps are refused alike and leave the same bytes.
func TestTheSharedSequences(t *testing.T) {
	for _, c := range table(t) {
		// The deep test is gone and its journals are left unread.
		if c.Journal == "deep" {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			d := profile(t)
			s, _ := d.opened()
			file := ""
			if c.Seed != nil {
				file = *c.Seed
				must(t, os.MkdirAll(filepath.Dir(d.path()), 0o700))
				must(t, os.WriteFile(d.path(), []byte(file), 0o600))
			}
			for i, next := range c.Steps {
				label := fmt.Sprintf("step %d, %s", i+1, next.Do)
				at, err := time.Parse(time.RFC3339Nano, next.At)
				must(t, err)
				d.clock.at = at
				if next.Do == "recover" {
					// A restart is another process, which recovers before anything.
					s, _ = d.process()
					want := ""
					if next.Outstanding != nil {
						want = *next.Outstanding
					}
					if got := recovered(t, s); got != want {
						t.Fatal(label, "outstanding", got)
					}
				} else {
					err = perform(s, next)
					var failed *failure.Error
					switch {
					case next.Expect == "ok":
						if err != nil {
							t.Fatal(label, err)
						}
					case next.Expect == "invalid":
						if !errors.Is(err, operation.ErrValue) {
							t.Fatal(label, err)
						}
					case !errors.As(err, &failed) || failed.Code() != next.Expect || failure.Of(err) != failure.Refused:
						t.Fatal(label, err)
					}
				}
				if len(next.File) > 0 {
					var text *string
					must(t, json.Unmarshal(next.File, &text))
					file = ""
					if text != nil {
						file = *text
					}
				}
				if got := d.file(); got != file {
					t.Fatalf("%s: %q, want %q", label, got, file)
				}
			}
		})
	}
}

func TestEveryPortIsRequired(t *testing.T) {
	d := profile(t)
	admission, err := lease.NewAdmission(d.state, "test-build")
	must(t, err)
	full := Dependencies{SaveObservation: savedObservation, Gate: gate.New(), Records: &store{}, Lease: admission, Clock: d.clock, Log: d.log}
	for i, parts := range []Dependencies{full, full, full, full, full, full} {
		switch i {
		case 0:
			parts.Gate = nil
		case 1:
			parts.Records = nil
		case 2:
			parts.Lease = nil
		case 3:
			parts.Clock = nil
		case 4:
			parts.Log = nil
		case 5:
			parts.SaveObservation = nil
		}
		if s, err := New(parts); s != nil || !errors.Is(err, errDependencies) {
			t.Error(i, err)
		}
	}
	if _, err := New(full); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(d.state); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("construction touched the disk", err)
	}
}

func TestACommandThatNamesNothingTouchesNothing(t *testing.T) {
	d := profile(t)
	s, kept := d.opened()
	gone, cancel := context.WithCancel(background)
	cancel()
	for name, c := range map[string]struct {
		run  func() error
		want error
	}{
		"no operation": {func() error { return prepare(s, "x") }, operation.ErrValue},
		"a caller that gave up": {func() error {
			_, err := s.Intent(gone, IntentCommand{ID: one})
			return err
		}, ErrUnavailable},
	} {
		if err := c.run(); !errors.Is(err, c.want) || len(kept.calls) != 0 {
			t.Error(name, err, kept.calls)
		}
	}
}

// A change that is not stored is answered as refused only when the old record is
// certainly there.
func TestHowAFailedSaveIsAnswered(t *testing.T) {
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		save func(func() error, repo.OperationHold) error
		want error
		kind failure.Kind
	}{
		"not saved": {func(func() error, repo.OperationHold) error {
			return errors.Join(repo.ErrOperationUnsaved, broken)
		}, ErrUnavailable, failure.Refused},
		"the lease was lost": {func(func() error, repo.OperationHold) error {
			return errors.Join(repo.ErrOperationUnsaved, client.ErrLeaseLost)
		}, errExcluded, failure.Refused},
		"may be saved": {landsUnknown, errUnconfirmed, failure.Unknown},
		"both": {func(func() error, repo.OperationHold) error {
			return errors.Join(repo.ErrOperationUnsaved, repo.ErrOperationUnknown)
		}, errUnconfirmed, failure.Unknown},
		"neither": {func(func() error, repo.OperationHold) error { return broken }, errUnconfirmed, failure.Unknown},
	} {
		d := profile(t)
		s, kept := d.opened()
		kept.saved = c.save
		result, err := s.Prepare(background, PrepareCommand{ID: one, Kind: operation.Readonly})
		if result != nil || !errors.Is(err, c.want) || failure.Of(err) != c.kind {
			t.Error(name, result, err)
		}
	}
}

// A done answer over a record that was only read syncs it first.
func TestARepeatIsDoneOnlyWhenItIsDurable(t *testing.T) {
	for name, c := range map[string]struct {
		steps []func(*Service, string) error
		calls []string
	}{
		"prepare":     {[]func(*Service, string) error{prepare}, []string{"load", "persist"}},
		"intent":      {[]func(*Service, string) error{prepare, intent}, []string{"load", "persist"}},
		"retain":      {[]func(*Service, string) error{prepare, intent, retain}, []string{"load", "persist"}},
		"acknowledge": {[]func(*Service, string) error{prepare, intent, retain, acknowledge}, []string{"load", "load", "persist"}},
		"discard":     {[]func(*Service, string) error{prepare, discard}, []string{"load", "persist"}},
	} {
		d := profile(t)
		s, kept := d.opened()
		for _, run := range c.steps {
			must(t, run(s, one))
		}
		last := c.steps[len(c.steps)-1]
		before := d.file()
		kept.calls = nil
		must(t, last(s, one))
		if !slices.Equal(kept.calls, c.calls) {
			t.Error(name, kept.calls)
		}
		kept.persist = func() error { return repo.ErrOperationUnknown }
		if err := last(s, one); !errors.Is(err, errUnconfirmed) || failure.Of(err) != failure.Unknown {
			t.Error(name, err)
		}
		if d.file() != before {
			t.Error(name, "a repeat wrote")
		}
	}
}

// promotion holds the lease of the profile.
func promotion(t *testing.T, d *disk) client.Hold {
	t.Helper()
	admission, err := lease.NewAdmission(d.state, "next-build")
	must(t, err)
	hold, busy, err := admission.Acquire(background)
	if busy || err != nil {
		t.Fatal(busy, err)
	}
	t.Cleanup(func() { hold.Release() })
	return hold
}

// Admission protects a new intent. Settling an existing intent can still proceed.
func TestWhichStepsRequireAdmission(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	must(t, prepare(s, one))
	hold := promotion(t, d)
	before := d.file()
	for name, run := range map[string]func() error{
		"intent": func() error { return intent(s, one) },
	} {
		if err := run(); !errors.Is(err, errExcluded) || failure.Of(err) != failure.Refused {
			t.Error(name, err)
		}
	}
	if d.file() != before {
		t.Fatal("wrote while excluded")
	}
	must(t, discard(s, one))
	if err := prepare(s, other); !errors.Is(err, errExcluded) {
		t.Fatal(err)
	}
	must(t, hold.Release())
	must(t, prepare(s, other))
	must(t, intent(s, other))
	promotion(t, d)
	must(t, retain(s, other))
	must(t, acknowledge(s, other))
}

// lending is a lease whose holder, release and every answer are open to change.
type lending struct {
	busy            bool
	err, verify     error
	release         error
	released, asked int
}

func (l *lending) Acquire(context.Context) (client.Hold, bool, error) {
	l.asked++
	if l.busy || l.err != nil {
		return nil, l.busy, l.err
	}
	return l, false, nil
}

func (l *lending) Verify() error { return l.verify }

func (l *lending) Release() error {
	l.released++
	return l.release
}

func TestTheLeaseAroundAStep(t *testing.T) {
	broken := errors.New("broken")
	for name, c := range map[string]struct {
		lease *lending
		want  error
		saves bool
	}{
		"cannot be used":  {&lending{err: client.ErrLeaseUnavailable}, errExcluded, false},
		"busy":            {&lending{busy: true}, errExcluded, false},
		"lost on arrival": {&lending{verify: client.ErrLeaseLost}, errExcluded, false},
		"unverifiable":    {&lending{verify: broken}, errExcluded, false},
		"not released":    {&lending{release: broken}, nil, true},
	} {
		d := profile(t)
		records, err := operationrepo.New(d.state)
		must(t, err)
		kept := &store{Operations: records}
		s, err := New(Dependencies{SaveObservation: savedObservation, Gate: gate.New(), Records: kept, Lease: c.lease, Clock: d.clock, Log: d.log})
		must(t, err)
		_, err = s.Recover(background, RecoverCommand{})
		must(t, err)
		if err := prepare(s, one); !errors.Is(err, c.want) {
			t.Error(name, err)
		}
		if (d.file() != "") != c.saves {
			t.Error(name, "saved", d.file())
		}
		held := c.lease.err == nil && !c.lease.busy
		if held != (c.lease.released == 1) || c.saves != (len(*d.log) == 1) {
			t.Error(name, c.lease.released, *d.log)
		}
	}
}

// Two processes over one profile, and two callers of one: one record, one
// winner.
func TestTwoWriters(t *testing.T) {
	d := profile(t)
	first, _ := d.opened()
	second, _ := d.opened()
	ids := []string{one, other}
	results := make([]error, 2)
	var wait sync.WaitGroup
	for i, s := range []*Service{first, second} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			results[i] = prepare(s, ids[i])
		}()
	}
	wait.Wait()
	winners := 0
	for i, err := range results {
		switch {
		case err == nil:
			winners++
			if !strings.Contains(d.file(), ids[i]) {
				t.Error("the winner is not stored")
			}
		case !errors.Is(err, operation.ErrActive) && !errors.Is(err, errExcluded):
			t.Error(err)
		}
	}
	if winners != 1 {
		t.Fatal(results)
	}

	d = profile(t)
	s, kept := d.opened()
	must(t, prepare(s, one))
	kept.calls = nil
	errs, granted := make([]error, 16), make([]bool, 16)
	for i := range errs {
		wait.Add(1)
		go func() {
			defer wait.Done()
			result, err := s.Intent(background, IntentCommand{ID: one})
			errs[i], granted[i] = err, err == nil && result.Granted
		}()
	}
	wait.Wait()
	grants := 0
	for i, err := range errs {
		must(t, err)
		if granted[i] {
			grants++
		}
	}
	if grants != 1 {
		t.Fatal("grants", grants)
	}
	saves := 0
	for _, call := range kept.calls {
		if call == "save" {
			saves++
		}
	}
	if saves != 1 {
		t.Fatal(kept.calls)
	}
}

func savedObservation(context.Context, peer.Observation) error { return nil }

func TestAFailureSaysWhatMayBeStored(t *testing.T) {
	for _, refused := range []error{ErrUnavailable, errUnsafe, errCorrupt, errExcluded} {
		if failure.Of(refused) != failure.Refused {
			t.Error(refused)
		}
	}
	if failure.Of(errUnconfirmed) != failure.Unknown {
		t.Fatal("an unconfirmed change reads as refused")
	}
	// The adapters answer these words.
	for refused, code := range map[error]string{
		errExcluded: "CHATGPT_TASK_PROMOTION_PENDING", errUnconfirmed: "CHATGPT_TASK_JOURNAL_FAILED",
	} {
		if refused.Error() != code {
			t.Error(refused, code)
		}
	}
	for cause, want := range map[error]error{
		repo.ErrOperationUnsafe: errUnsafe, repo.ErrOperationCorrupt: errCorrupt,
		repo.ErrOperationUnreadable: ErrUnavailable, errors.New("x"): ErrUnavailable,
	} {
		if got := unread(cause); got != want {
			t.Error(cause, got)
		}
	}
	if unsaved(errors.Join(repo.ErrOperationUnsaved, client.ErrLeaseLost)) != errExcluded || unsaved(repo.ErrOperationUnsaved) != ErrUnavailable {
		t.Fatal("unsaved")
	}
}

func retainedTask(t *testing.T) *disk {
	t.Helper()
	d := profile(t)
	s, _ := d.opened()
	must(t, prepare(s, one))
	must(t, intent(s, one))
	must(t, retain(s, one))
	return d
}

func TestLegacyAnswerKeepsItsTimeThroughRecoveryAndAcknowledgement(t *testing.T) {
	d := profile(t)
	answered := d.clock.at.Add(time.Minute)
	signedOut := peer.Observation{State: "not_authenticated", Updated: answered.Add(time.Minute)}
	latest := signedOut
	calls := 0
	d.save = func(_ context.Context, seen peer.Observation) error {
		calls++
		if seen.Updated.After(latest.Updated) {
			latest = seen
		}
		if seen.State != "completed" || !seen.Updated.Equal(answered) {
			t.Errorf("changed answer evidence: %+v", seen)
		}
		return nil
	}
	s, kept := d.process()
	legacy := operation.Record{
		ID: one, Kind: operation.Readonly, Phase: operation.Intended, Created: d.clock.at, Updated: answered,
		HasResult: true, Result: operation.Result{State: operation.Completed},
	}
	must(t, kept.Save(background, legacy, nil))
	d.clock.at = signedOut.Updated.Add(time.Minute)
	got, err := s.Recover(background, RecoverCommand{})
	must(t, err)
	if !got.Outstanding || got.Record.Phase != operation.Retained || calls != 1 || latest != signedOut {
		t.Fatal(got, calls, latest)
	}
	must(t, acknowledge(s, one))
	if calls != 2 || latest != signedOut {
		t.Fatal(calls, latest)
	}
}

func TestRecoveryKeepsDeliveryAndAckWaitsForProof(t *testing.T) {
	for _, test := range []struct {
		name  string
		err   error
		kind  failure.Kind
		code  string
		calls int
	}{
		{"refused", failure.New(failure.Refused, "SETTINGS_NOT_SAVED"), failure.Refused, "SETTINGS_NOT_SAVED", 2},
		{"lost", errors.New("lost"), failure.Unknown, "SETTINGS_WRITE_FAILED", 1},
		{"unknown", failure.New(failure.Unknown, "SETTINGS_WRITE_FAILED"), failure.Unknown, "SETTINGS_WRITE_FAILED", 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := retainedTask(t)
			var s *Service
			calls := 0
			d.save = func(ctx context.Context, seen peer.Observation) error {
				calls++
				// Reentry would deadlock under the ledger gate.
				held, err := s.Read(ctx, ReadQuery{})
				must(t, err)
				if held.Record.Phase != operation.Retained || seen.State != "completed" || seen.Partition != "partition" || !seen.Updated.Equal(held.Record.Updated) {
					t.Fatal(held, seen)
				}
				return test.err
			}
			s, _ = d.process()
			got, err := s.Recover(background, RecoverCommand{Partition: "partition"})
			must(t, err)
			if got.ObservationUnknown != (test.kind == failure.Unknown) || !got.Outstanding || got.Record.ID != one || calls != 1 {
				t.Fatal(got, calls)
			}
			err = acknowledge(s, one)
			var f *failure.Error
			if !errors.As(err, &f) || f.Kind() != test.kind || f.Code() != test.code || calls != test.calls {
				t.Fatal(err, calls)
			}
			held, err := s.Read(background, ReadQuery{})
			must(t, err)
			if held.Record != got.Record {
				t.Fatal(held)
			}
		})
	}
}

func TestInterruptedIntentDoesNotRetryAnUnknownSave(t *testing.T) {
	d := profile(t)
	first, _ := d.opened()
	must(t, prepare(first, one))
	must(t, intent(first, one))
	d.clock.at = d.clock.at.Add(1234567 * time.Nanosecond).In(time.FixedZone("local", 3600))
	lost := failure.New(failure.Unknown, "SETTINGS_WRITE_FAILED")
	calls := 0
	d.save = func(context.Context, peer.Observation) error {
		calls++
		if calls == 1 {
			return lost
		}
		return nil
	}
	s, _ := d.process()
	got, err := s.Recover(background, RecoverCommand{})
	must(t, err)
	if !got.Outstanding || !got.ObservationUnknown || got.Record.Result.State != operation.OutcomeUnknown {
		t.Fatal(got)
	}
	before := d.file()
	if err := acknowledge(s, one); err != lost || calls != 1 || d.file() != before {
		t.Fatal(err, calls, d.file())
	}
}

func TestRecoveryWithoutAResultLeavesSetupAlone(t *testing.T) {
	data, err := os.ReadFile("../../../../../../../tests/fixtures/chatgpt-task-journal.json")
	must(t, err)
	var cases struct {
		Reading []struct{ Name, Content string }
	}
	must(t, json.Unmarshal(data, &cases))
	for _, c := range cases.Reading {
		if c.Name != "a retained phase with no result" {
			continue
		}
		d := retainedTask(t)
		must(t, os.WriteFile(d.path(), []byte(c.Content), 0o600))
		d.save = func(context.Context, peer.Observation) error {
			t.Fatal("no page evidence to save")
			return nil
		}
		s, _ := d.process()
		got, err := s.Recover(background, RecoverCommand{})
		must(t, err)
		if !got.Outstanding || got.Record.HasResult || got.Record.ID != one || d.file() != c.Content {
			t.Fatal(got)
		}
		return
	}
	t.Fatal("missing retained journal fixture")
}

func TestRecoveryRechecksDeliveryAfterTheSave(t *testing.T) {
	for _, replace := range []bool{false, true} {
		d := retainedTask(t)
		var s *Service
		d.save = func(ctx context.Context, _ peer.Observation) error {
			_, err := s.Dismiss(ctx, DismissCommand{})
			must(t, err)
			if replace {
				must(t, prepare(s, other))
				must(t, intent(s, other))
				must(t, retain(s, other))
				return failure.New(failure.Unknown, "SETTINGS_WRITE_FAILED")
			}
			return nil
		}
		s, _ = d.process()
		got, err := s.Recover(background, RecoverCommand{})
		must(t, err)
		if got.Outstanding || got.Record != (operation.Record{}) || got.ObservationUnknown != replace {
			t.Error(replace, got)
		}
	}
}

func TestRecoveryClosesTheJournalWhenItCannotRecheckTheResult(t *testing.T) {
	d := retainedTask(t)
	var kept *store
	d.save = func(context.Context, peer.Observation) error {
		kept.loaded = func() error { return repo.ErrOperationUnreadable }
		return nil
	}
	s, kept := d.process()
	got, err := s.Recover(background, RecoverCommand{})
	if got != nil || !errors.Is(err, errUnconfirmed) {
		t.Fatal(got, err)
	}
	kept.loaded = nil
	if err := acknowledge(s, one); !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestCrashBetweenSaveAndDelivery(t *testing.T) {
	d := retainedTask(t)
	var seen []peer.Observation
	d.save = func(_ context.Context, value peer.Observation) error { seen = append(seen, value); return nil }
	s, kept := d.opened()
	kept.saved = func(func() error, repo.OperationHold) error { return repo.ErrOperationUnsaved }
	if acknowledge(s, one) == nil {
		t.Fatal("journal write succeeded")
	}
	s, _ = d.opened()
	must(t, acknowledge(s, one))
	must(t, acknowledge(s, one))
	if len(seen) != 4 {
		t.Fatal(seen)
	}
	for _, v := range seen {
		if v != seen[0] {
			t.Fatal(seen)
		}
	}
}

func TestAWrongKeyDoesNotPublish(t *testing.T) {
	d := profile(t)
	d.save = func(context.Context, peer.Observation) error { t.Fatal("unexpected observation"); return nil }
	s, _ := d.opened()
	must(t, prepare(s, other))
	must(t, intent(s, other))
	must(t, retain(s, other))
	if !errors.Is(acknowledge(s, one), operation.ErrNotFound) {
		t.Fatal("another id")
	}
}

func TestAReplacementDuringTheSaveIsNotDelivered(t *testing.T) {
	d := retainedTask(t)
	var s *Service
	replace := false
	d.save = func(ctx context.Context, _ peer.Observation) error {
		if replace {
			_, err := s.Dismiss(ctx, DismissCommand{})
			must(t, err)
			must(t, prepare(s, other))
			must(t, intent(s, other))
			must(t, retain(s, other))
		}
		return nil
	}
	s, _ = d.opened()
	replace = true
	if err := acknowledge(s, one); !errors.Is(err, operation.ErrNotFound) {
		t.Fatal(err)
	}
	held, err := s.Read(background, ReadQuery{})
	must(t, err)
	if held.Record.ID != other || held.Record.Phase != operation.Retained {
		t.Fatal(held)
	}
}

func TestRefusalAtStartupCanBeSettledByDelivery(t *testing.T) {
	d := retainedTask(t)
	calls := 0
	d.save = func(context.Context, peer.Observation) error {
		calls++
		if calls == 1 {
			return failure.New(failure.Refused, "SETTINGS_NOT_SAVED")
		}
		return nil
	}
	s, _ := d.opened()
	must(t, acknowledge(s, one))
	if calls != 2 {
		t.Fatal(calls)
	}
	got, err := s.Read(background, ReadQuery{})
	must(t, err)
	if got.Record.Phase != operation.Acknowledged {
		t.Fatal(got.Record)
	}
}
