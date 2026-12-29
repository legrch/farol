package operation_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/lease"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
)

const (
	one   = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	other = "7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a"
)

var (
	background = context.Background()
	shared     = operation.Journal{}
	deep       = operation.Journal{Attempt: one}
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
	history func() (operation.History, error)
	// read, if given, runs once, after the next record is read.
	read  func()
	calls []string
}

func (s *store) Load(ctx context.Context, journal operation.Journal) (operation.Record, bool, error) {
	s.calls = append(s.calls, "load")
	if s.loaded != nil {
		if err := s.loaded(); err != nil {
			return operation.Record{}, false, err
		}
	}
	record, found, err := s.Operations.Load(ctx, journal)
	if run := s.read; run != nil {
		s.read = nil
		run()
	}
	return record, found, err
}

func (s *store) Save(ctx context.Context, journal operation.Journal, next operation.Record, hold repo.OperationHold) error {
	s.calls = append(s.calls, "save")
	write := func() error { return s.Operations.Save(ctx, journal, next, hold) }
	if s.saved != nil {
		return s.saved(write, hold)
	}
	return write()
}

func (s *store) Persist(ctx context.Context, journal operation.Journal) error {
	s.calls = append(s.calls, "persist")
	if s.persist != nil {
		if err := s.persist(); err != nil {
			return err
		}
	}
	return s.Operations.Persist(ctx, journal)
}

func (s *store) History(ctx context.Context) (operation.History, error) {
	s.calls = append(s.calls, "history")
	if s.history != nil {
		return s.history()
	}
	return s.Operations.History(ctx)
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
func (d *disk) process() (*service.Service, *store) {
	d.t.Helper()
	records, err := operationrepo.New(d.state)
	must(d.t, err)
	admission, err := lease.NewAdmission(d.state, "test-build")
	must(d.t, err)
	kept := &store{Operations: records}
	s, err := service.New(service.Dependencies{SaveObservation: d.save, Gate: gate.New(), Records: kept, Lease: admission, Clock: d.clock, Log: d.log})
	must(d.t, err)
	return s, kept
}

// opened is a process that has recovered both kinds of journal.
func (d *disk) opened() (*service.Service, *store) {
	d.t.Helper()
	s, kept := d.process()
	_, err := s.Recover(background, service.RecoverCommand{})
	must(d.t, err)
	_, err = s.RecoverDeep(background, service.RecoverDeepCommand{})
	must(d.t, err)
	kept.calls = nil
	return s, kept
}

func (d *disk) path(journal operation.Journal) string {
	if journal.Deep() {
		return filepath.Join(d.state, "deep-test-"+journal.Attempt+".json")
	}
	return filepath.Join(d.state, "chatgpt-task-journal", "chatgpt-task-journal.json")
}

// file is the stored text of a journal, "" for none.
func (d *disk) file(journal operation.Journal) string {
	d.t.Helper()
	data, err := os.ReadFile(d.path(journal))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	must(d.t, err)
	return string(data)
}

func prepare(s *service.Service, journal operation.Journal, id string) error {
	_, err := s.Prepare(background, service.PrepareCommand{Journal: journal, ID: id, Kind: operation.Readonly})
	return err
}

func intent(s *service.Service, journal operation.Journal, id string) error {
	_, err := s.Intent(background, service.IntentCommand{Journal: journal, ID: id})
	return err
}

func retain(s *service.Service, journal operation.Journal, id string) error {
	_, err := s.Retain(background, service.RetainCommand{Journal: journal, ID: id, Result: operation.Result{State: operation.Completed}})
	return err
}

func acknowledge(s *service.Service, journal operation.Journal, id string) error {
	_, err := s.Acknowledge(background, service.AcknowledgeCommand{Journal: journal, ID: id})
	return err
}

func discard(s *service.Service, journal operation.Journal, id string) error {
	_, err := s.Discard(background, service.DiscardCommand{Journal: journal, ID: id})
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

func perform(s *service.Service, journal operation.Journal, c step) error {
	var result operation.Result
	if c.Result != nil {
		result = c.Result.result()
	}
	switch c.Do {
	case "prepare":
		_, err := s.Prepare(background, service.PrepareCommand{Journal: journal, ID: c.ID, Kind: operation.Kind(c.Kind)})
		return err
	case "intent":
		return intent(s, journal, c.ID)
	case "retain", "refuse":
		_, err := s.Retain(background, service.RetainCommand{Journal: journal, ID: c.ID, Result: result, BeforeDispatch: c.Do == "refuse"})
		return err
	case "acknowledge":
		return acknowledge(s, journal, c.ID)
	case "discard":
		return discard(s, journal, c.ID)
	}
	return fmt.Errorf("unknown step %s", c.Do)
}

// recovered restarts and answers the phase of what waits for delivery.
func recovered(t *testing.T, s *service.Service, journal operation.Journal) string {
	t.Helper()
	if !journal.Deep() {
		result, err := s.Recover(background, service.RecoverCommand{})
		must(t, err)
		if result.Outstanding != (result.Record.ID != "") {
			t.Fatal("a record without its flag", result)
		}
		return string(result.Record.Phase)
	}
	result, err := s.RecoverDeep(background, service.RecoverDeepCommand{})
	must(t, err)
	if len(result.Outstanding) == 0 {
		return ""
	}
	return string(result.Outstanding[0].Phase)
}

// The table states the steps of the builds before this one: under the same clocks
// the same steps are refused alike and leave the same bytes.
func TestTheSharedSequences(t *testing.T) {
	for _, c := range table(t) {
		t.Run(c.Name, func(t *testing.T) {
			d := profile(t)
			journal := shared
			if c.Journal == "deep" {
				journal = operation.Journal{Attempt: c.Attempt}
			}
			s, _ := d.opened()
			file := ""
			if c.Seed != nil {
				file = *c.Seed
				must(t, os.MkdirAll(filepath.Dir(d.path(journal)), 0o700))
				must(t, os.WriteFile(d.path(journal), []byte(file), 0o600))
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
					if got := recovered(t, s, journal); got != want {
						t.Fatal(label, "outstanding", got)
					}
				} else {
					err = perform(s, journal, next)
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
				if got := d.file(journal); got != file {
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
	full := service.Dependencies{SaveObservation: savedObservation, Gate: gate.New(), Records: &store{}, Lease: admission, Clock: d.clock, Log: d.log}
	for i, parts := range []service.Dependencies{full, full, full, full, full, full} {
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
		if s, err := service.New(parts); s != nil || !errors.Is(err, service.ErrDependencies) {
			t.Error(i, err)
		}
	}
	if _, err := service.New(full); err != nil {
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
		"no operation": {func() error { return prepare(s, shared, "x") }, operation.ErrValue},
		"no journal":   {func() error { return intent(s, operation.Journal{Attempt: "../x"}, one) }, operation.ErrValue},
		"a caller that gave up": {func() error {
			_, err := s.Intent(gone, service.IntentCommand{ID: one})
			return err
		}, service.ErrUnavailable},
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
		}, service.ErrUnavailable, failure.Refused},
		"the lease was lost": {func(func() error, repo.OperationHold) error {
			return errors.Join(repo.ErrOperationUnsaved, client.ErrLeaseLost)
		}, service.ErrExcluded, failure.Refused},
		"may be saved": {landsUnknown, service.ErrUnconfirmed, failure.Unknown},
		"both": {func(func() error, repo.OperationHold) error {
			return errors.Join(repo.ErrOperationUnsaved, repo.ErrOperationUnknown)
		}, service.ErrUnconfirmed, failure.Unknown},
		"neither": {func(func() error, repo.OperationHold) error { return broken }, service.ErrUnconfirmed, failure.Unknown},
	} {
		d := profile(t)
		s, kept := d.opened()
		kept.saved = c.save
		result, err := s.Prepare(background, service.PrepareCommand{ID: one, Kind: operation.Readonly})
		if result != nil || !errors.Is(err, c.want) || failure.Of(err) != c.kind {
			t.Error(name, result, err)
		}
	}
}

// A done answer over a record that was only read syncs it first.
func TestARepeatIsDoneOnlyWhenItIsDurable(t *testing.T) {
	for name, c := range map[string]struct {
		journal operation.Journal
		steps   []func(*service.Service, operation.Journal, string) error
	}{
		"prepare":     {shared, []func(*service.Service, operation.Journal, string) error{prepare}},
		"intent":      {shared, []func(*service.Service, operation.Journal, string) error{prepare, intent}},
		"retain":      {shared, []func(*service.Service, operation.Journal, string) error{prepare, intent, retain}},
		"acknowledge": {deep, []func(*service.Service, operation.Journal, string) error{prepare, intent, retain, acknowledge}},
		"discard":     {shared, []func(*service.Service, operation.Journal, string) error{prepare, discard}},
	} {
		d := profile(t)
		s, kept := d.opened()
		for _, run := range c.steps {
			must(t, run(s, c.journal, one))
		}
		last := c.steps[len(c.steps)-1]
		before := d.file(c.journal)
		kept.calls = nil
		must(t, last(s, c.journal, one))
		if !slices.Equal(kept.calls, []string{"load", "persist"}) {
			t.Error(name, kept.calls)
		}
		kept.persist = func() error { return repo.ErrOperationUnknown }
		if err := last(s, c.journal, one); !errors.Is(err, service.ErrUnconfirmed) || failure.Of(err) != failure.Unknown {
			t.Error(name, err)
		}
		if d.file(c.journal) != before {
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
	must(t, prepare(s, shared, one))
	must(t, prepare(s, deep, one))
	must(t, intent(s, deep, one))
	must(t, retain(s, deep, one))
	hold := promotion(t, d)
	before := d.file(shared)
	for name, run := range map[string]func() error{
		"intent":                 func() error { return intent(s, shared, one) },
		"prepare an attempt":     func() error { return prepare(s, operation.Journal{Attempt: other}, other) },
		"acknowledge an attempt": func() error { return acknowledge(s, deep, one) },
	} {
		if err := run(); !errors.Is(err, service.ErrExcluded) || failure.Of(err) != failure.Refused {
			t.Error(name, err)
		}
	}
	if d.file(shared) != before || d.file(operation.Journal{Attempt: other}) != "" {
		t.Fatal("wrote while excluded")
	}
	must(t, discard(s, shared, one))
	if err := prepare(s, shared, other); !errors.Is(err, service.ErrExcluded) {
		t.Fatal(err)
	}
	must(t, hold.Release())
	must(t, prepare(s, shared, other))
	must(t, intent(s, shared, other))
	promotion(t, d)
	must(t, retain(s, shared, other))
	must(t, acknowledge(s, shared, other))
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
		"cannot be used":  {&lending{err: client.ErrLeaseUnavailable}, service.ErrExcluded, false},
		"busy":            {&lending{busy: true}, service.ErrExcluded, false},
		"lost on arrival": {&lending{verify: client.ErrLeaseLost}, service.ErrExcluded, false},
		"unverifiable":    {&lending{verify: broken}, service.ErrExcluded, false},
		"not released":    {&lending{release: broken}, nil, true},
	} {
		d := profile(t)
		records, err := operationrepo.New(d.state)
		must(t, err)
		kept := &store{Operations: records}
		s, err := service.New(service.Dependencies{SaveObservation: savedObservation, Gate: gate.New(), Records: kept, Lease: c.lease, Clock: d.clock, Log: d.log})
		must(t, err)
		_, err = s.Recover(background, service.RecoverCommand{})
		must(t, err)
		if err := prepare(s, shared, one); !errors.Is(err, c.want) {
			t.Error(name, err)
		}
		if (d.file(shared) != "") != c.saves {
			t.Error(name, "saved", d.file(shared))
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
	for i, s := range []*service.Service{first, second} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			results[i] = prepare(s, shared, ids[i])
		}()
	}
	wait.Wait()
	winners := 0
	for i, err := range results {
		switch {
		case err == nil:
			winners++
			if !strings.Contains(d.file(shared), ids[i]) {
				t.Error("the winner is not stored")
			}
		case !errors.Is(err, operation.ErrActive) && !errors.Is(err, service.ErrExcluded):
			t.Error(err)
		}
	}
	if winners != 1 {
		t.Fatal(results)
	}

	d = profile(t)
	s, kept := d.opened()
	must(t, prepare(s, shared, one))
	kept.calls = nil
	errs, granted := make([]error, 16), make([]bool, 16)
	for i := range errs {
		wait.Add(1)
		go func() {
			defer wait.Done()
			result, err := s.Intent(background, service.IntentCommand{ID: one})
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
