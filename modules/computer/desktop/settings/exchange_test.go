package settings

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	"github.com/legrch/farol/transport/desktop"
)

// In-memory reciprocal transport and canonical mapping only. Host storage,
// process termination and native application activation have separate witnesses.
func settingsStoreExchangeFixture(t *testing.T) (*Exchange, context.CancelFunc, delivery.Snapshot, delivery.Pending) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s, err := NewExchange(ctx, wire.Context{ProfileId: "00000000-0000-4000-8000-000000000001", BackendGeneration: "backend"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := delivery.Snapshot{Revision: 12, Current: delivery.Identity{ProfileID: s.peer.ProfileId, OwnerID: "owner", ComputerID: "00000000-0000-4000-8000-000000000002", Generation: 10}}
	pending := delivery.Pending{Backend: "go-owner-v2", OperationID: "00000000-0000-4000-8000-000000000003", ProfileID: s.peer.ProfileId, WorkspaceID: "00000000-0000-4000-8000-000000000004", RelativePath: "note.txt", ComputerGeneration: 7, BeforeSHA256: strings.Repeat("a", 64), SubmittedAt: "2026-10-04T22:00:00.123456789Z"}
	return s, cancel, snapshot, pending
}

func nextSettingsStoreCall(t *testing.T, s *Exchange) *wire.SettingsStoreCommand {
	t.Helper()
	c, err := s.next(context.Background(), uint64(time.Now().Add(3*time.Second).UnixMilli()))
	if err != nil || c == nil {
		t.Fatalf("missing command: %v", err)
	}
	return c
}

func finishSettingsStoreCall(t *testing.T, s *Exchange, c *wire.SettingsStoreCommand, value any) error {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return s.complete(wire.SettingsStoreReply{CommandId: c.CommandId, Kind: c.Kind, Body: raw})
}

type settingsSaveOutcome struct {
	value delivery.SaveResult
	err   error
}

func startSettingsSave(s *Exchange, ctx context.Context, change delivery.Change) <-chan settingsSaveOutcome {
	done := make(chan settingsSaveOutcome, 1)
	go func() { v, err := s.CompareAndSet(ctx, change); done <- settingsSaveOutcome{v, err} }()
	return done
}

func awaitSettingsSave(t *testing.T, done <-chan settingsSaveOutcome) settingsSaveOutcome {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(3 * time.Second):
		t.Fatal("call retained after terminal outcome")
		return settingsSaveOutcome{}
	}
}

func TestSettingsStoreExchangeExactConditionalRoundTrip(t *testing.T) {
	s, _, before, pending := settingsStoreExchangeFixture(t)
	before.Pending = &pending
	done := startSettingsSave(s, context.Background(), delivery.Change{Expected: before, Next: nil, InvalidateVerification: true})
	call := nextSettingsStoreCall(t, s)
	var command wire.SettingsStoreReplace
	if call.Kind != "replace" || wire.Validate("SettingsStoreReplace", call.Body) != nil || json.Unmarshal(call.Body, &command) != nil {
		t.Fatal("bad canonical command")
	}
	if command.Change.Expected.Pending.ComputerGeneration != "7" || command.Change.Expected.Current.Generation != "10" || command.Change.Next != nil || !command.Change.InvalidateVerification {
		t.Fatal("lost original pending or one-way request")
	}
	after := before
	after.Revision++
	after.Pending = nil
	after.VerificationInvalidated = true
	snapshot := snapshotToWire(after)
	if err := finishSettingsStoreCall(t, s, call, wire.SettingsStoreReplaceResult{Status: "committed", Snapshot: &snapshot}); err != nil {
		t.Fatal(err)
	}
	result := awaitSettingsSave(t, done)
	if result.err != nil || result.value.Publication != delivery.Committed || !reflect.DeepEqual(result.value.Readback, &after) {
		t.Fatalf("bad exact readback: %+v", result)
	}
	if finishSettingsStoreCall(t, s, call, wire.SettingsStoreReplaceResult{Status: "committed", Snapshot: &snapshot}) == nil || len(s.queue.State().Waiting) != 0 {
		t.Fatal("completion replayed")
	}
	if err := s.QuiescePolling(); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsStoreExchangeRefusalAndUnknownRemainDistinct(t *testing.T) {
	for _, status := range []string{"not_written", "unknown"} {
		t.Run(status, func(t *testing.T) {
			s, _, before, pending := settingsStoreExchangeFixture(t)
			done := startSettingsSave(s, context.Background(), delivery.Change{Expected: before, Next: &pending})
			call := nextSettingsStoreCall(t, s)
			if err := finishSettingsStoreCall(t, s, call, wire.SettingsStoreReplaceResult{Status: status}); err != nil {
				t.Fatal(err)
			}
			result := awaitSettingsSave(t, done)
			wanted := delivery.NotWritten
			if status == "unknown" {
				wanted = delivery.PublicationUnknown
			}
			if result.err != nil || result.value.Publication != wanted || result.value.Readback != nil {
				t.Fatal("wrong publication classification")
			}
			if (s.QuiescePolling() != nil) != (status == "unknown") {
				t.Fatal("unknown permitted retirement or refusal poisoned transport")
			}
		})
	}
}

func TestSettingsStoreExchangeLostReplyFencesLateReadback(t *testing.T) {
	for _, terminate := range []string{"caller", "root"} {
		t.Run(terminate, func(t *testing.T) {
			s, closeRoot, before, pending := settingsStoreExchangeFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := startSettingsSave(s, ctx, delivery.Change{Expected: before, Next: &pending})
			call := nextSettingsStoreCall(t, s)
			if s.QuiescePolling() == nil {
				t.Fatal("retired pending store call")
			}
			if terminate == "caller" {
				cancel()
			} else {
				closeRoot()
			}
			if out := awaitSettingsSave(t, done); out.err == nil || out.value.Publication != delivery.PublicationUnknown {
				t.Fatal("lost reply not unknown")
			}
			snapshot := snapshotToWire(before)
			if finishSettingsStoreCall(t, s, call, wire.SettingsStoreReplaceResult{Status: "committed", Snapshot: &snapshot}) == nil {
				t.Fatal("late visible bytes upgraded unknown")
			}
			if _, err := s.Load(context.Background()); err == nil || len(s.queue.State().Waiting) != 0 {
				t.Fatal("retry after lost reply")
			}
		})
	}
}

// settingsDeadline passes after a set number of reads while no timer fires. The
// first read sits a little later, so a consumer that copies it as its own bound
// still leaves this context the earlier of the two.
type settingsDeadline struct {
	context.Context
	at          time.Time
	reads, left atomic.Int64
}

func (c *settingsDeadline) Deadline() (time.Time, bool) {
	if c.reads.Add(1) == 1 {
		return c.at.Add(time.Millisecond), true
	}
	if c.left.Add(-1) < 0 {
		return time.Unix(0, 0), true
	}
	return c.at, true
}

// A committed reply that lands past its deadline, or whose validation outlasts
// it, leaves the publication unknown and fences the exchange for good.
func TestSettingsStoreExchangeFencesAnExpiredPublication(t *testing.T) {
	for name, reads := range map[string]int64{"before-validation": 0, "while-validating": 1} {
		t.Run(name, func(t *testing.T) {
			s, _, before, pending := settingsStoreExchangeFixture(t)
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx := &settingsDeadline{Context: base, at: time.Now().Add(5 * time.Second)}
			ctx.left.Store(1 << 30)
			done := startSettingsSave(s, ctx, delivery.Change{Expected: before, Next: &pending})
			call := nextSettingsStoreCall(t, s)
			snapshot := snapshotToWire(before)
			committed := wire.SettingsStoreReplaceResult{Status: "committed", Snapshot: &snapshot}
			ctx.left.Store(reads)
			if finishSettingsStoreCall(t, s, call, committed) == nil {
				t.Fatal("expired reply accepted")
			}
			// An unvalidated reply queues nothing, so only the caller's end wakes it.
			if reads == 0 {
				cancel()
			}
			if out := awaitSettingsSave(t, done); out.err == nil || out.value.Publication != delivery.PublicationUnknown || out.value.Readback != nil {
				t.Fatal("expired publication became known", out)
			}
			if !s.queue.State().Fenced || s.QuiescePolling() == nil || finishSettingsStoreCall(t, s, call, committed) == nil {
				t.Fatal("expired publication left the exchange open")
			}
		})
	}
}

func TestSettingsStoreExchangeBoundsAndOriginalDeadline(t *testing.T) {
	s, _, before, pending := settingsStoreExchangeFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	done := startSettingsSave(s, ctx, delivery.Change{Expected: before, Next: &pending})
	call := nextSettingsStoreCall(t, s)
	var body wire.SettingsStoreReplace
	_ = json.Unmarshal(call.Body, &body)
	if desktop.Uint(body.DeadlineMillis) != uint64(deadline.UnixMilli()) {
		t.Fatal("extended original deadline")
	}
	if _, err := s.Load(context.Background()); err == nil {
		t.Fatal("admitted concurrent call")
	}
	if err := finishSettingsStoreCall(t, s, call, wire.SettingsStoreReplaceResult{Status: "not_written"}); err != nil {
		t.Fatal(err)
	}
	if out := awaitSettingsSave(t, done); out.err != nil {
		t.Fatal(out.err)
	}
	for _, deadline := range []uint64{0, ^uint64(0), uint64(time.Now().Add(time.Minute).UnixMilli())} {
		if _, err := s.next(context.Background(), deadline); err == nil {
			t.Fatal("unbounded poll deadline")
		}
	}
}

// More settled calls than the former 4096-call lifetime budget stay admissible:
// memory is the one live call. An old reply is still refused, the one-call
// bound still holds while a call is in flight, and an unknown answer still
// fences the exchange permanently.
func TestSettingsStoreExchangeOutlivesFormerLifetimeCallBudget(t *testing.T) {
	s, _, before, _ := settingsStoreExchangeFixture(t)
	snapshot := snapshotToWire(before)
	type read struct {
		value delivery.Snapshot
		err   error
	}
	load := func() <-chan read {
		done := make(chan read, 1)
		go func() { value, err := s.Load(context.Background()); done <- read{value, err} }()
		return done
	}
	await := func(done <-chan read) read {
		select {
		case got := <-done:
			return got
		case <-time.After(3 * time.Second):
			t.Fatal("read did not finish")
			return read{}
		}
	}
	var first *wire.SettingsStoreCommand
	for i := 0; i < 4100; i++ {
		done := load()
		call := nextSettingsStoreCall(t, s)
		if i == 0 {
			first = call
		}
		if err := finishSettingsStoreCall(t, s, call, wire.SettingsStoreReadResult{Status: "ok", Snapshot: &snapshot}); err != nil {
			t.Fatalf("settled call %d refused: %v", i, err)
		}
		if got := await(done); got.err != nil || !reflect.DeepEqual(got.value, before) {
			t.Fatalf("settled call %d lost its answer: %+v", i, got)
		}
	}
	if finishSettingsStoreCall(t, s, first, wire.SettingsStoreReadResult{Status: "ok", Snapshot: &snapshot}) == nil {
		t.Fatal("settled reply was accepted again")
	}
	held := load()
	call := nextSettingsStoreCall(t, s)
	if _, err := s.Load(context.Background()); err == nil {
		t.Fatal("admitted a second live call")
	}
	if err := finishSettingsStoreCall(t, s, call, wire.SettingsStoreReadResult{Status: "ok", Snapshot: &snapshot}); err != nil {
		t.Fatal("in-flight call lost its reply slot:", err)
	}
	if got := await(held); got.err != nil {
		t.Fatal(got.err)
	}
	unknown := load()
	call = nextSettingsStoreCall(t, s)
	if finishSettingsStoreCall(t, s, call, wire.SettingsStoreReplaceResult{Status: "committed"}) == nil {
		t.Fatal("crossed answer accepted")
	}
	if got := await(unknown); got.err == nil {
		t.Fatal("unknown answer became known")
	}
	if _, err := s.Load(context.Background()); err == nil || len(s.queue.State().Waiting) != 0 {
		t.Fatal("unknown answer stopped fencing the exchange")
	}
}

func TestSettingsStoreExchangeRefusesInvalidConstruction(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	id := "00000000-0000-4000-8000-000000000001"
	for name, attempt := range map[string]struct {
		ctx  context.Context
		peer wire.Context
	}{
		"nil-context":   {nil, wire.Context{ProfileId: id, BackendGeneration: "backend"}},
		"ended-context": {ended, wire.Context{ProfileId: id, BackendGeneration: "backend"}},
		"profile":       {context.Background(), wire.Context{BackendGeneration: "backend"}},
		"backend":       {context.Background(), wire.Context{ProfileId: id}},
	} {
		if s, err := NewExchange(attempt.ctx, attempt.peer); s != nil || err == nil || err.Error() != "settings_store_exchange_unavailable" {
			t.Fatalf("%s: %v %v", name, s, err)
		}
	}
}

// A replace that is refused before it is queued still reports an unknown
// publication, and it leaves the exchange usable.
func TestSettingsStoreExchangeUnsentReplaceStaysUnknownWithoutFence(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	for _, variant := range []string{"crossed-profile", "ended-caller", "nil-caller"} {
		t.Run(variant, func(t *testing.T) {
			s, _, before, pending := settingsStoreExchangeFixture(t)
			ctx := context.Context(context.Background())
			switch variant {
			case "crossed-profile":
				before.Current.ProfileID = "00000000-0000-4000-8000-000000000009"
			case "ended-caller":
				ctx = ended
			case "nil-caller":
				ctx = nil
			}
			result, err := s.CompareAndSet(ctx, delivery.Change{Expected: before, Next: &pending})
			if err == nil || result.Publication != delivery.PublicationUnknown || result.Readback != nil {
				t.Fatalf("unsent replace: %+v %v", result, err)
			}
			if state := s.queue.State(); state.Issued != 0 || state.Fenced {
				t.Fatalf("unsent replace reached the queue: %+v", state)
			}
		})
	}
}

func TestSettingsStoreExchangeBoundsEveryCallByFourteenSeconds(t *testing.T) {
	for _, variant := range []string{"no-deadline", "later-deadline"} {
		t.Run(variant, func(t *testing.T) {
			s, _, before, pending := settingsStoreExchangeFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			if variant == "later-deadline" {
				ctx, cancel = context.WithTimeout(context.Background(), time.Hour)
			}
			defer cancel()
			started := time.Now()
			done := startSettingsSave(s, ctx, delivery.Change{Expected: before, Next: &pending})
			call := nextSettingsStoreCall(t, s)
			var body wire.SettingsStoreReplace
			if json.Unmarshal(call.Body, &body) != nil {
				t.Fatal("bad command")
			}
			got := desktop.Uint(body.DeadlineMillis)
			if got < uint64(started.Add(14*time.Second).UnixMilli()) || got > uint64(time.Now().Add(14*time.Second).UnixMilli()) {
				t.Fatalf("deadline %d is not 14s after admission", got)
			}
			if err := finishSettingsStoreCall(t, s, call, wire.SettingsStoreReplaceResult{Status: "not_written"}); err != nil {
				t.Fatal(err)
			}
			awaitSettingsSave(t, done)
		})
	}
}

// A read the host answered without a snapshot is a known answer: it fails the
// load and leaves the exchange open.
func TestSettingsStoreExchangeUnavailableReadDoesNotFence(t *testing.T) {
	for _, status := range []string{"unavailable", "unsupported"} {
		t.Run(status, func(t *testing.T) {
			s, _, _, _ := settingsStoreExchangeFixture(t)
			done := make(chan error, 1)
			go func() { _, err := s.Load(context.Background()); done <- err }()
			call := nextSettingsStoreCall(t, s)
			if err := finishSettingsStoreCall(t, s, call, wire.SettingsStoreReadResult{Status: status}); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err == nil {
				t.Fatal("answer without a snapshot loaded")
			}
			if err := s.QuiescePolling(); err != nil {
				t.Fatal("known answer fenced the exchange", err)
			}
		})
	}
}

// The lost answer itself fences: nothing else has to fail first.
func TestSettingsStoreExchangeLostAnswerFencesBeforeAnyLaterCall(t *testing.T) {
	s, _, before, pending := settingsStoreExchangeFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startSettingsSave(s, ctx, delivery.Change{Expected: before, Next: &pending})
	nextSettingsStoreCall(t, s)
	cancel()
	awaitSettingsSave(t, done)
	if state := s.queue.State(); !state.Fenced || state.Live != 0 {
		t.Fatalf("lost answer left the exchange open: %+v", state)
	}
}

// The call ends at the whole millisecond its command advertises.
func TestSettingsStoreExchangeEndsAtTheAdvertisedDeadline(t *testing.T) {
	until, deadline := advertised(time.UnixMilli(1_700_000_000_123).Add(999 * time.Microsecond))
	if deadline != "1700000000123" || !until.Equal(time.UnixMilli(1_700_000_000_123)) {
		t.Fatal("the call outlives its advertised deadline", until, deadline)
	}
}
