package boot

import (
	"context"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	"github.com/legrch/farol/transport/desktop"
)

// In-memory reciprocal transport and canonical mapping only. Host storage,
// process termination and native application activation have separate witnesses.
func settingsStoreExchangeFixture(t *testing.T) (*SettingsStoreExchange, context.CancelFunc, delivery.Snapshot, delivery.Pending) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s, err := NewSettingsStoreExchange(ctx, wire.Context{ProfileId: "00000000-0000-4000-8000-000000000001", BackendGeneration: "backend"})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := delivery.Snapshot{Revision: 12, Current: delivery.Identity{ProfileID: s.peer.ProfileId, OwnerID: "owner", ComputerID: "00000000-0000-4000-8000-000000000002", Generation: 10}}
	pending := delivery.Pending{Backend: "go-owner-v2", OperationID: "00000000-0000-4000-8000-000000000003", ProfileID: s.peer.ProfileId, WorkspaceID: "00000000-0000-4000-8000-000000000004", RelativePath: "note.txt", ComputerGeneration: 7, BeforeSHA256: strings.Repeat("a", 64), SubmittedAt: "2026-10-04T22:00:00.123456789Z"}
	return s, cancel, snapshot, pending
}
func nextSettingsStoreCall(t *testing.T, s *SettingsStoreExchange) *wire.SettingsStoreCommand {
	t.Helper()
	c, err := s.next(context.Background(), uint64(time.Now().Add(3*time.Second).UnixMilli()))
	if err != nil || c == nil {
		t.Fatalf("missing command: %v", err)
	}
	return c
}
func finishSettingsStoreCall(t *testing.T, s *SettingsStoreExchange, c *wire.SettingsStoreCommand, value any) error {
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

func startSettingsSave(s *SettingsStoreExchange, ctx context.Context, change delivery.Change) <-chan settingsSaveOutcome {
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
	snapshot := settingsSnapshotToWire(after)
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

func TestSettingsStoreExchangeReadKeepsPendingAndExactNanoseconds(t *testing.T) {
	s, _, before, pending := settingsStoreExchangeFixture(t)
	before.Pending = &pending
	type read struct {
		value delivery.Snapshot
		err   error
	}
	done := make(chan read, 1)
	go func() { value, err := s.Load(context.Background()); done <- read{value, err} }()
	call := nextSettingsStoreCall(t, s)
	snapshot := settingsSnapshotToWire(before)
	if call.Kind != "read" || wire.Validate("SettingsStoreRead", call.Body) != nil {
		t.Fatal("wrong read command")
	}
	if err := finishSettingsStoreCall(t, s, call, wire.SettingsStoreReadResult{Status: "ok", Snapshot: &snapshot}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.err != nil || !reflect.DeepEqual(got.value, before) {
			t.Fatalf("lossy read: %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("read did not finish")
	}
}

func TestSettingsStoreExchangeNeverCorrectsMalformedCompletion(t *testing.T) {
	for _, variant := range []string{"kind", "missing-readback", "contradictory-refusal", "crossed-profile", "large-generation", "duplicate-json"} {
		t.Run(variant, func(t *testing.T) {
			s, _, before, pending := settingsStoreExchangeFixture(t)
			done := startSettingsSave(s, context.Background(), delivery.Change{Expected: before, Next: &pending})
			call := nextSettingsStoreCall(t, s)
			snapshot := settingsSnapshotToWire(before)
			result := wire.SettingsStoreReplaceResult{Status: "committed", Snapshot: &snapshot}
			switch variant {
			case "missing-readback":
				result.Snapshot = nil
			case "contradictory-refusal":
				result.Status = "not_written"
			case "crossed-profile":
				snapshot.Current.ProfileId = "foreign"
			case "large-generation":
				snapshot.Current.Generation = "9007199254740992"
			}
			raw, _ := json.Marshal(result)
			reply := wire.SettingsStoreReply{CommandId: call.CommandId, Kind: call.Kind, Body: raw}
			if variant == "kind" {
				reply.Kind = "read"
			}
			if variant == "duplicate-json" {
				reply.Body = json.RawMessage(`{"status":"not_written","status":"unknown"}`)
			}
			if s.complete(reply) == nil {
				t.Fatal("invalid reply accepted")
			}
			out := awaitSettingsSave(t, done)
			if out.err == nil || out.value.Publication != delivery.PublicationUnknown {
				t.Fatal("invalid reply became known")
			}
			if finishSettingsStoreCall(t, s, call, wire.SettingsStoreReplaceResult{Status: "not_written"}) == nil {
				t.Fatal("corrected same completion")
			}
			if _, err := s.Load(context.Background()); err == nil || s.QuiescePolling() == nil || len(s.queue.State().Waiting) != 0 {
				t.Fatal("unknown lifetime reused")
			}
		})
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
			snapshot := settingsSnapshotToWire(before)
			if finishSettingsStoreCall(t, s, call, wire.SettingsStoreReplaceResult{Status: "committed", Snapshot: &snapshot}) == nil {
				t.Fatal("late visible bytes upgraded unknown")
			}
			if _, err := s.Load(context.Background()); err == nil || len(s.queue.State().Waiting) != 0 {
				t.Fatal("retry after lost reply")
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
	if wireUint(body.DeadlineMillis) != uint64(deadline.UnixMilli()) {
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

func TestSettingsStoreExchangeQuiescenceWakesPoll(t *testing.T) {
	s, _, _, _ := settingsStoreExchangeFixture(t)
	done := make(chan error, 1)
	go func() {
		command, err := s.next(context.Background(), uint64(time.Now().Add(10*time.Second).UnixMilli()))
		if command != nil {
			done <- errSettingsStoreExchange
		} else {
			done <- err
		}
	}()
	if err := s.QuiescePolling(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("poll retained after quiescence")
	}
	if _, err := s.Load(context.Background()); err == nil {
		t.Fatal("reopened quiesced transport")
	}
}

// Observing Done synchronizes with context.WithDeadline before next takes the
// exchange lock; holding the first Done until release orders the poll's expiry
// before that locked check. It changes no cancellation/deadline semantics.
type settingsPollContext struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
	release chan struct{}
}

func (c *settingsPollContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting); <-c.release })
	return c.Context.Done()
}

func TestSettingsStoreExchangeExpiredPollKeepsOriginalCommand(t *testing.T) {
	for _, variant := range []string{"deadline", "cancelled"} {
		t.Run(variant, func(t *testing.T) {
			// Repeat the competing-ready-channel case: the old select could
			// choose a command even when the poll was already cancelled.
			attempts := 32
			if variant == "deadline" {
				attempts = 4
			}
			for n := 0; n < attempts; n++ {
				s, _, before, pending := settingsStoreExchangeFixture(t)
				callCtx, cancelCall := context.WithTimeout(context.Background(), 3*time.Second)
				t.Cleanup(cancelCall)
				done := startSettingsSave(s, callCtx, delivery.Change{Expected: before, Next: &pending})
				for len(s.queue.State().Waiting) == 0 {
					select {
					case <-callCtx.Done():
						t.Fatal("original command was not queued")
					case <-time.After(time.Millisecond):
					}
				}
				original := s.queue.State().Waiting[0]
				pollCtx, cancelPoll := context.WithCancel(context.Background())
				observed := &settingsPollContext{Context: pollCtx, waiting: make(chan struct{}), release: make(chan struct{})}
				until := time.Now().Add(time.Second)
				if variant == "deadline" {
					until = time.Now().Add(100 * time.Millisecond)
				}
				type pollResult struct {
					command *wire.SettingsStoreCommand
					err     error
				}
				polled := make(chan pollResult, 1)
				go func() {
					command, err := s.next(observed, uint64(until.UnixMilli()))
					polled <- pollResult{command, err}
				}()
				select {
				case <-observed.waiting:
				case result := <-polled:
					cancelPoll()
					t.Fatalf("poll did not reach exchange lock: %+v", result)
				case <-time.After(time.Second):
					close(observed.release)
					cancelPoll()
					t.Fatal("poll did not start")
				}
				if variant == "deadline" {
					time.Sleep(time.Until(until) + time.Millisecond)
				} else {
					cancelPoll()
				}
				close(observed.release)
				result := <-polled
				cancelPoll()
				if result.command != nil || (variant == "deadline" && result.err != nil) || (variant == "cancelled" && result.err == nil) {
					cancelCall()
					t.Fatalf("expired poll consumed original command: %+v", result)
				}
				// Only the subsequent valid poll may deliver this same original
				// command, with the original command ID, bytes and deadline.
				command := nextSettingsStoreCall(t, s)
				if command.CommandId != original.ID || string(command.Body) != string(original.Body) || s.queue.State().Issued != 1 {
					t.Fatal("expired poll replaced or renewed original command")
				}
				if err := finishSettingsStoreCall(t, s, command, wire.SettingsStoreReplaceResult{Status: "not_written"}); err != nil {
					t.Fatal(err)
				}
				if out := awaitSettingsSave(t, done); out.err != nil || out.value.Publication != delivery.NotWritten {
					t.Fatal("original result lost", out)
				}
				cancelCall()
				if err := s.QuiescePolling(); err != nil {
					t.Fatal("empty poll fenced exchange", err)
				}
			}
		})
	}
}

func TestSettingsStoreExchangeConcurrentPollsDeliverOnce(t *testing.T) {
	s, _, before, pending := settingsStoreExchangeFixture(t)
	type pollResult struct {
		command *wire.SettingsStoreCommand
		err     error
	}
	polled := make(chan pollResult, 8)
	for n := 0; n < cap(polled); n++ {
		go func() {
			command, err := s.next(context.Background(), uint64(time.Now().Add(3*time.Second).UnixMilli()))
			polled <- pollResult{command, err}
		}()
	}
	done := startSettingsSave(s, context.Background(), delivery.Change{Expected: before, Next: &pending})
	first := <-polled
	if first.err != nil || first.command == nil {
		t.Fatal("original command not delivered", first)
	}
	if err := finishSettingsStoreCall(t, s, first.command, wire.SettingsStoreReplaceResult{Status: "not_written"}); err != nil {
		t.Fatal(err)
	}
	if out := awaitSettingsSave(t, done); out.err != nil || out.value.Publication != delivery.NotWritten {
		t.Fatal("original result lost", out)
	}
	if err := s.QuiescePolling(); err != nil {
		t.Fatal(err)
	}
	for n := 1; n < cap(polled); n++ {
		select {
		case result := <-polled:
			if result.err != nil || result.command != nil {
				t.Fatal("original command delivered again", result)
			}
		case <-time.After(time.Second):
			t.Fatal("poll retained after quiescence")
		}
	}
}

// More settled calls than the former 4096-call lifetime budget stay admissible:
// memory is the one live call. An old reply is still refused, the one-call
// bound still holds while a call is in flight, and an unknown answer still
// fences the exchange permanently.
func TestSettingsStoreExchangeOutlivesFormerLifetimeCallBudget(t *testing.T) {
	s, _, before, _ := settingsStoreExchangeFixture(t)
	snapshot := settingsSnapshotToWire(before)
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
		if s, err := NewSettingsStoreExchange(attempt.ctx, attempt.peer); s != nil || err == nil || err.Error() != "settings_store_exchange_unavailable" {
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
			got := wireUint(body.DeadlineMillis)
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

func TestSettingsStoreExchangeRefusesUnboundedReadbackNumbers(t *testing.T) {
	for _, variant := range []string{"revision", "generation", "pending-generation", "pending-profile"} {
		t.Run(variant, func(t *testing.T) {
			s, _, before, pending := settingsStoreExchangeFixture(t)
			before.Pending = &pending
			done := make(chan error, 1)
			go func() { _, err := s.Load(context.Background()); done <- err }()
			call := nextSettingsStoreCall(t, s)
			snapshot := settingsSnapshotToWire(before)
			switch variant {
			case "revision":
				snapshot.Revision = "0"
			case "generation":
				snapshot.Current.Generation = "0"
			case "pending-generation":
				snapshot.Pending.ComputerGeneration = "9007199254740992"
			case "pending-profile":
				snapshot.Pending.ProfileId = "00000000-0000-4000-8000-000000000009"
			}
			if finishSettingsStoreCall(t, s, call, wire.SettingsStoreReadResult{Status: "ok", Snapshot: &snapshot}) == nil {
				t.Fatal("unbounded readback accepted")
			}
			if err := <-done; err == nil {
				t.Fatal("unbounded readback loaded")
			}
			if !s.queue.State().Fenced {
				t.Fatal("invalid reply left the exchange open")
			}
		})
	}
}

func TestSettingsStoreExchangeMethodsKeepStatusesAndCodes(t *testing.T) {
	s, _, _, _ := settingsStoreExchangeFixture(t)
	methods := s.Methods()
	if len(methods) != 2 || !methods["computer.settings.store.next"].Concurrent || !methods["computer.settings.store.reply"].Concurrent {
		t.Fatalf("methods %+v", methods)
	}
	call := func(ctx context.Context, method, operation, body string) string {
		t.Helper()
		out, err := methods[method].Handle(ctx, desktop.Request{OperationID: operation, Body: json.RawMessage(body)})
		if err != nil {
			t.Fatal(err)
		}
		return out.Status + " " + out.Code + " " + string(out.Data)
	}
	const next, reply = "computer.settings.store.next", "computer.settings.store.reply"
	const invalid = "refused invalid_ingress_request "
	poll := func(after time.Duration) string {
		return `{"deadlineMillis":"` + strconv.FormatInt(time.Now().Add(after).UnixMilli(), 10) + `"}`
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	live := context.Background()
	for name, got := range map[string]string{
		"next with operation": call(live, next, "00000000-0000-4000-8000-000000000005", poll(time.Second)),
		"next shape":          call(live, next, "", `{}`),
		"next duplicate key":  call(live, next, "", `{"deadlineMillis":"1","deadlineMillis":"2"}`),
	} {
		if got != invalid {
			t.Fatalf("%s: %q", name, got)
		}
	}
	for name, got := range map[string]string{
		"expired poll": call(live, next, "", `{"deadlineMillis":"1"}`),
		"ended poll":   call(ended, next, "", poll(time.Second)),
	} {
		if got != "unavailable settings_store_exchange_unavailable " {
			t.Fatalf("%s: %q", name, got)
		}
	}
	if got := call(live, next, "", poll(20*time.Millisecond)); got != "ok  {}" {
		t.Fatalf("empty poll: %q", got)
	}
	done := make(chan error, 1)
	go func() { _, err := s.Load(context.Background()); done <- err }()
	var polled wire.SettingsStoreNextResult
	out, err := methods[next].Handle(live, desktop.Request{Body: json.RawMessage(poll(3 * time.Second))})
	if err != nil || out.Status != "ok" || json.Unmarshal(out.Data, &polled) != nil || polled.Command == nil || polled.Command.Kind != "read" {
		t.Fatalf("command poll %+v %v", out, err)
	}
	id := polled.Command.CommandId
	answer := `{"commandId":"` + id + `","kind":"read","body":{"status":"unavailable"}}`
	for name, got := range map[string]string{
		"reply without operation": call(live, reply, "", answer),
		"reply crossed operation": call(live, reply, "00000000-0000-4000-8000-000000000005", answer),
		"reply ended caller":      call(ended, reply, id, answer),
		"reply shape":             call(live, reply, id, `{}`),
	} {
		if got != invalid {
			t.Fatalf("%s: %q", name, got)
		}
	}
	if got := call(live, reply, id, answer); got != "ok  {}" {
		t.Fatalf("reply: %q", got)
	}
	if err := <-done; err == nil {
		t.Fatal("unavailable read loaded")
	}
	if got := call(live, reply, id, answer); got != "refused settings_store_reply_refused " {
		t.Fatalf("repeated reply: %q", got)
	}
}
