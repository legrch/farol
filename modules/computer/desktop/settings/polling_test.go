package settings

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/transport/desktop"
)

func TestSettingsStoreExchangeNeverCorrectsMalformedCompletion(t *testing.T) {
	for _, variant := range []string{"kind", "missing-readback", "contradictory-refusal", "crossed-profile", "large-generation", "duplicate-json"} {
		t.Run(variant, func(t *testing.T) {
			s, _, before, pending := settingsStoreExchangeFixture(t)
			done := startSettingsSave(s, context.Background(), delivery.Change{Expected: before, Next: &pending})
			call := nextSettingsStoreCall(t, s)
			snapshot := snapshotToWire(before)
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

func TestSettingsStoreExchangeQuiescenceWakesPoll(t *testing.T) {
	s, _, _, _ := settingsStoreExchangeFixture(t)
	done := make(chan error, 1)
	go func() {
		command, err := s.next(context.Background(), uint64(time.Now().Add(10*time.Second).UnixMilli()))
		if command != nil {
			done <- errExchange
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
		"reply unrelated shape":   call(live, reply, "00000000-0000-4000-8000-000000000005", `{}`),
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

// The crossed body is valid for the kind it claims, so only the comparison with
// the sent command refuses it.
func TestSettingsStoreExchangeRefusesReplyOfAnotherKind(t *testing.T) {
	s, _, _, _ := settingsStoreExchangeFixture(t)
	done := make(chan error, 1)
	go func() { _, err := s.Load(context.Background()); done <- err }()
	call := nextSettingsStoreCall(t, s)
	crossed := wire.SettingsStoreReply{CommandId: call.CommandId, Kind: "replace", Body: json.RawMessage(`{"status":"not_written"}`)}
	if s.complete(crossed) == nil {
		t.Fatal("reply of another kind accepted")
	}
	if err := <-done; err == nil || !s.queue.State().Fenced {
		t.Fatal("crossed reply left the exchange open", err)
	}
}

// A reply that names the delivered command but cannot be read as its answer
// spends it and fences the exchange, so no corrected reply can settle the write.
func TestSettingsStoreExchangeUnreadableReplyConsumesTheCommandItNames(t *testing.T) {
	for _, variant := range []string{"empty", "extra-field", "duplicate-key", "crossed-command", "broken-json"} {
		t.Run(variant, func(t *testing.T) {
			s, _, before, pending := settingsStoreExchangeFixture(t)
			reply := s.Methods()["computer.settings.store.reply"]
			done := startSettingsSave(s, context.Background(), delivery.Change{Expected: before, Next: &pending})
			command := nextSettingsStoreCall(t, s)
			id := command.CommandId
			corrected := `{"commandId":"` + id + `","kind":"replace","body":{"status":"not_written"}}`
			unusable := map[string]string{
				"empty":           `{}`,
				"extra-field":     strings.TrimSuffix(corrected, "}") + `,"extra":true}`,
				"duplicate-key":   strings.TrimSuffix(corrected, "}") + `,"kind":"replace"}`,
				"crossed-command": strings.Replace(corrected, id, "00000000-0000-4000-8000-000000000009", 1),
				"broken-json":     `{`,
			}[variant]
			for _, body := range []string{unusable, corrected} {
				out, err := reply.Handle(context.Background(), desktop.Request{OperationID: id, Body: json.RawMessage(body)})
				if err != nil || out.Status != "refused" || out.Code != "settings_store_reply_refused" {
					t.Fatalf("outcome = %+v %v for %s", out, err, body)
				}
			}
			if out := awaitSettingsSave(t, done); out.err == nil || out.value.Publication != delivery.PublicationUnknown {
				t.Fatal("write became known", out)
			}
			if !s.queue.State().Fenced {
				t.Fatal("unreadable reply left the exchange open")
			}
		})
	}
}

// The fence does not wait for the call's owner: nothing else may take the slot
// between the spent reply and that owner observing it. No owner waits here.
func TestSettingsStoreExchangeUnreadableReplyFencesAtOnce(t *testing.T) {
	s, _, _, _ := settingsStoreExchangeFixture(t)
	call, err := s.queue.Submit(context.Background(), time.Now().Add(time.Minute), exchange.Command{ID: "command", Kind: "read"})
	if err != nil {
		t.Fatal(err)
	}
	defer call.Release()
	nextSettingsStoreCall(t, s)
	out, err := s.Methods()["computer.settings.store.reply"].Handle(context.Background(), desktop.Request{OperationID: "command", Body: json.RawMessage(`{}`)})
	if err != nil || out.Code != "settings_store_reply_refused" || !s.queue.State().Fenced {
		t.Fatal("exchange stayed open", out, err)
	}
}

// Only the operation ID of a delivered command spends or fences anything.
func TestSettingsStoreExchangeUnreadableReplyOfAQueuedCommandConsumesNothing(t *testing.T) {
	s, _, before, pending := settingsStoreExchangeFixture(t)
	done := startSettingsSave(s, context.Background(), delivery.Change{Expected: before, Next: &pending})
	for len(s.queue.State().Waiting) == 0 {
		time.Sleep(time.Millisecond)
	}
	out, err := s.Methods()["computer.settings.store.reply"].Handle(context.Background(), desktop.Request{OperationID: s.queue.State().Waiting[0].ID, Body: json.RawMessage(`{}`)})
	if err != nil || out.Code != "invalid_ingress_request" || s.queue.State().Fenced {
		t.Fatal("undelivered command spent", out, err)
	}
	if err := finishSettingsStoreCall(t, s, nextSettingsStoreCall(t, s), wire.SettingsStoreReplaceResult{Status: "not_written"}); err != nil {
		t.Fatal(err)
	}
	if result := awaitSettingsSave(t, done); result.err != nil || result.value.Publication != delivery.NotWritten {
		t.Fatal("original result lost", result)
	}
}
