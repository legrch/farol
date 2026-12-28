package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	browserrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/browser"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

type browserReplyResult struct {
	reply bridge.Reply
	err   error
}

// configured is the exchange of one backend with the codec it has in the engine, so
// these cases run over the bytes of the page.
func configured() Config {
	return Config{ProfileID: "profile", BackendGeneration: "backend", ValidID: envelope.ValidID, Encode: browserrpc.Encode, Decode: browserrpc.Decode, NewID: envelope.NewID}
}

func exchangeFixture(t *testing.T) (*Exchange, context.CancelFunc, bridge.SendCommand) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b, err := New(ctx, configured())
	if err != nil {
		t.Fatal(err)
	}
	binding := bridge.Binding{ProviderState: "bound", Lease: bridge.Lease{Identity: bridge.Identity{ProfileID: "profile", OwnerID: "owner", SessionID: "session", TaskID: "task", TurnID: "turn", OperationID: "operation", TurnGeneration: 9007199254740993}, BackendGeneration: "backend", SlotOrdinal: 4, SlotGeneration: 9007199254740995}, ViewID: "view", ViewGeneration: 2, DocumentGeneration: 3, ConversationID: "conversation"}
	command := bridge.SendCommand{Binding: binding, Verification: bridge.Verification{Binding: binding, Pinned: bridge.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "high", Mode: "instant", ConnectorID: "connector", ConnectorGrantID: "grant"}, Required: bridge.RequiredControls{Model: true}, Observed: bridge.SelectionFacts{Model: bridge.ControlFact{Source: "public-control", Value: "model", Literal: "model"}, Effort: bridge.ControlFact{Source: "unknown"}, Mode: bridge.ControlFact{Source: "unknown"}, Connector: bridge.ControlFact{Source: "unknown"}, ObservedAtMillis: 1}, IntentDigest: strings.Repeat("a", 64), EvidenceID: "evidence"}, IntentDigest: strings.Repeat("a", 64), Prompt: "Useful text 🪔", DeadlineMillis: uint64(time.Now().Add(10 * time.Second).UnixMilli())}
	return b, cancel, command
}

func beginBrowserCall(b *Exchange, ctx context.Context, c bridge.Command) <-chan browserReplyResult {
	done := make(chan browserReplyResult, 1)
	go func() { v, err := b.Exchange(ctx, c); done <- browserReplyResult{reply: v, err: err} }()
	return done
}

func awaitBrowserCall(t *testing.T, done <-chan browserReplyResult) browserReplyResult {
	t.Helper()
	select {
	case result := <-done:
		return result
	case <-time.After(time.Second):
		t.Fatal("browser exchange retained completed call")
		return browserReplyResult{}
	}
}

func nextBrowserCall(t *testing.T, b *Exchange) *client.Handout {
	t.Helper()
	call, err := b.Next(context.Background(), uint64(time.Now().Add(time.Second).UnixMilli()))
	if err != nil || call == nil {
		t.Fatalf("missing command: %v", err)
	}
	return call
}

func complete(b *Exchange, reply wire.BrowserReply) error {
	return b.Complete(reply.CommandId, reply.Kind, reply.Body)
}

func TestBrowserExchangeRoundTripBindsExactCallWithoutSecondDispatch(t *testing.T) {
	b, _, command := exchangeFixture(t)
	done := beginBrowserCall(b, context.Background(), command)
	call := nextBrowserCall(t, b)
	if call.Kind != "send" || wire.Validate("BrowserSend", call.Body) != nil {
		t.Fatal("wrong canonical command")
	}
	var send wire.BrowserSend
	if json.Unmarshal(call.Body, &send) != nil || send.Prompt != command.Prompt || send.Binding.Lease.SlotGeneration != "9007199254740995" {
		t.Fatal("lossy mapping")
	}
	raw, _ := json.Marshal(wire.BrowserSent{Binding: send.Binding, VerificationId: send.Verification.EvidenceId, Status: "submitted", Code: ""})
	reply := wire.BrowserReply{CommandId: call.ID, Kind: "send", Body: raw}
	if err := complete(b, reply); err != nil {
		t.Fatal(err)
	}
	result := awaitBrowserCall(t, done)
	if result.err != nil {
		t.Fatal(result.err)
	}
	sent, ok := result.reply.(bridge.SentReply)
	if !ok || sent.Binding != command.Binding || sent.VerificationID != "evidence" {
		t.Fatal("reply lost identity")
	}
	if complete(b, reply) == nil {
		t.Fatal("duplicate completion accepted")
	}
	if len(b.queue.State().Waiting) != 0 {
		t.Fatal("command redispatched")
	}
}

func TestBrowserExchangeConsumesMalformedReplyWithoutCorrection(t *testing.T) {
	for _, kind := range []string{"crossed-kind", "invalid-body"} {
		t.Run(kind, func(t *testing.T) {
			b, _, command := exchangeFixture(t)
			done := beginBrowserCall(b, context.Background(), command)
			call := nextBrowserCall(t, b)
			reply := wire.BrowserReply{CommandId: call.ID, Kind: "send", Body: json.RawMessage(`{}`)}
			if kind == "crossed-kind" {
				reply.Kind = "observe"
			}
			if complete(b, reply) == nil {
				t.Fatal("invalid reply accepted")
			}
			if awaitBrowserCall(t, done).err == nil {
				t.Fatal("invalid reply became known success")
			}
			if complete(b, reply) == nil || len(b.queue.State().Waiting) != 0 {
				t.Fatal("invalid completion retried")
			}
		})
	}
}

func TestBrowserExchangeCancellationAfterDeliveryDoesNotRequeue(t *testing.T) {
	b, _, command := exchangeFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := beginBrowserCall(b, ctx, command)
	call := nextBrowserCall(t, b)
	cancel()
	if awaitBrowserCall(t, done).err == nil {
		t.Fatal("cancelled delivery reported known")
	}
	if complete(b, wire.BrowserReply{CommandId: call.ID, Kind: "send", Body: json.RawMessage(`{}`)}) == nil {
		t.Fatal("late reply admitted")
	}
	if len(b.queue.State().Waiting) != 0 {
		t.Fatal("unknown send requeued")
	}
}

// browserDeadline passes after a set number of reads while no timer fires. The
// first read sits a little later, so a consumer that copies it as its own bound
// still leaves this context the earlier of the two.
type browserDeadline struct {
	context.Context
	at          time.Time
	reads, left atomic.Int64
}

func (c *browserDeadline) Deadline() (time.Time, bool) {
	if c.reads.Add(1) == 1 {
		return c.at.Add(time.Millisecond), true
	}
	if c.left.Add(-1) < 0 {
		return time.Unix(0, 0), true
	}
	return c.at, true
}

// A send reply that lands past its deadline, or whose decoding outlasts it, is
// refused and the dispatched send stays unknown.
func TestBrowserExchangeKeepsAnExpiredSendUnknown(t *testing.T) {
	for name, reads := range map[string]int64{"before-decoding": 0, "while-decoding": 1} {
		t.Run(name, func(t *testing.T) {
			b, _, command := exchangeFixture(t)
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx := &browserDeadline{Context: base, at: time.Now().Add(5 * time.Second)}
			ctx.left.Store(1 << 30)
			done := beginBrowserCall(b, ctx, command)
			call := nextBrowserCall(t, b)
			var send wire.BrowserSend
			if json.Unmarshal(call.Body, &send) != nil {
				t.Fatal("bad command")
			}
			raw, _ := json.Marshal(wire.BrowserSent{Binding: send.Binding, VerificationId: send.Verification.EvidenceId, Status: "submitted", Code: ""})
			reply := wire.BrowserReply{CommandId: call.ID, Kind: "send", Body: raw}
			ctx.left.Store(reads)
			if complete(b, reply) == nil {
				t.Fatal("expired reply accepted")
			}
			// An undecoded reply queues nothing, so only the caller's end wakes it.
			if reads == 0 {
				cancel()
			}
			if out := awaitBrowserCall(t, done); out.err == nil || out.reply != nil {
				t.Fatal("expired send became known", out)
			}
			if complete(b, reply) == nil || len(b.queue.State().Waiting) != 0 {
				t.Fatal("expired send answered or queued again")
			}
		})
	}
}

func TestBrowserExchangeRefusesStaleScopeAndDeadlineBeforeEnqueue(t *testing.T) {
	b, _, command := exchangeFixture(t)
	command.Binding.Lease.BackendGeneration = "other"
	if _, err := b.Exchange(context.Background(), command); err == nil {
		t.Fatal("crossed scope")
	}
	command.Binding.Lease.BackendGeneration = "backend"
	command.DeadlineMillis = 1
	if _, err := b.Exchange(context.Background(), command); err == nil {
		t.Fatal("expired command")
	}
	if b.queue.State().Issued != 0 || len(b.queue.State().Waiting) != 0 {
		t.Fatal("refused input became pending work")
	}
}

func TestBrowserExchangeRootClosureSettlesAllWaiters(t *testing.T) {
	b, cancel, command := exchangeFixture(t)
	done := beginBrowserCall(b, context.Background(), command)
	nextBrowserCall(t, b)
	cancel()
	if awaitBrowserCall(t, done).err == nil {
		t.Fatal("closed root reported known provider result")
	}
}

func TestBrowserExchangeQuiescenceWakesIdlePollWithoutClosingTransport(t *testing.T) {
	b, _, command := exchangeFixture(t)
	done := make(chan error, 1)
	go func() {
		value, err := b.Next(context.Background(), uint64(time.Now().Add(14*time.Second).UnixMilli()))
		if value != nil {
			done <- context.Canceled
			return
		}
		done <- err
	}()
	if err := b.QuiescePolling(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("idle poll must finish normally: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("idle poll did not wake for retirement ACK")
	}
	if b.ctx.Err() != nil {
		t.Fatal("transport lifetime was closed")
	}
	if err := b.QuiescePolling(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Exchange(context.Background(), command); err == nil {
		t.Fatal("quiesced exchange admitted new effect")
	}
	if b.queue.State().Issued != 0 || len(b.queue.State().Waiting) != 0 {
		t.Fatal("shutdown command escaped")
	}
}

func TestBrowserExchangeQuiescenceRefusesOutstandingEffect(t *testing.T) {
	b, _, command := exchangeFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := beginBrowserCall(b, ctx, command)
	nextBrowserCall(t, b)
	if b.QuiescePolling() == nil {
		t.Fatal("pending effect reported quiescent")
	}
	if b.queue.State().Quiesced {
		t.Fatal("refused quiescence stopped cleanup delivery")
	}
	cancel()
	if awaitBrowserCall(t, done).err == nil {
		t.Fatal("cancel became known provider result")
	}
	if err := b.QuiescePolling(); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserExchangeClosedLifetimeCannotProveQuiescence(t *testing.T) {
	b, cancel, _ := exchangeFixture(t)
	cancel()
	if b.QuiescePolling() == nil {
		t.Fatal("closed lifetime became quiescence")
	}
}

// The owner requires work to be bounded by live calls, not by lifetime history.
// Drive more settled calls than the former 4096-command lifetime budget while
// one delivered Send stays in flight, then prove that call still settles from
// its own reply and that an old reply is still refused (never re-delivered).
func TestBrowserExchangeOutlivesFormerLifetimeCommandBudget(t *testing.T) {
	// Keep the held Send's real deadline contract, but let the 4100 exchanges
	// consume CPU without charging host scheduling delays to that deadline.
	synctest.Test(t, exerciseBrowserExchangeLifetimeBudget)
}

func exerciseBrowserExchangeLifetimeBudget(t *testing.T) {
	b, _, held := exchangeFixture(t)
	held.DeadlineMillis = uint64(time.Now().Add(14 * time.Second).UnixMilli())
	heldDone := beginBrowserCall(b, context.Background(), held)
	heldCall := nextBrowserCall(t, b)
	var first wire.BrowserReply
	for i := 0; i < 4100; i++ {
		dispose := bridge.DisposeCommand{Lease: held.Binding.Lease, DeadlineMillis: uint64(time.Now().Add(10 * time.Second).UnixMilli())}
		done := beginBrowserCall(b, context.Background(), dispose)
		call := nextBrowserCall(t, b)
		var body wire.BrowserDispose
		if call.Kind != "dispose" || json.Unmarshal(call.Body, &body) != nil {
			t.Fatal("wrong canonical command")
		}
		raw, _ := json.Marshal(wire.BrowserDisposed{Lease: body.Lease, Confirmed: true, Code: ""})
		reply := wire.BrowserReply{CommandId: call.ID, Kind: "dispose", Body: raw}
		if i == 0 {
			first = reply
		}
		if err := complete(b, reply); err != nil {
			t.Fatalf("settled call %d refused: %v", i, err)
		}
		if result := awaitBrowserCall(t, done); result.err != nil {
			t.Fatalf("settled call %d failed: %v", i, result.err)
		}
	}
	live := b.queue.State().Live
	if live != 1 {
		t.Fatalf("retained %d calls; only the in-flight call is live", live)
	}
	if complete(b, first) == nil {
		t.Fatal("settled reply was accepted again")
	}
	var send wire.BrowserSend
	if json.Unmarshal(heldCall.Body, &send) != nil {
		t.Fatal("invalid send body")
	}
	raw, _ := json.Marshal(wire.BrowserSent{Binding: send.Binding, VerificationId: send.Verification.EvidenceId, Status: "submitted", Code: ""})
	if err := complete(b, wire.BrowserReply{CommandId: heldCall.ID, Kind: "send", Body: raw}); err != nil {
		t.Fatal("in-flight call lost its reply slot:", err)
	}
	if result := awaitBrowserCall(t, heldDone); result.err != nil {
		t.Fatal(result.err)
	}
	if len(b.queue.State().Waiting) != 0 {
		t.Fatal("command redispatched")
	}
}

func browserError(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || err.Error() != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
}

func TestBrowserExchangeClassifiesRefusals(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	without := func(change func(*Config)) Config {
		config := configured()
		change(&config)
		return config
	}
	for _, c := range []struct {
		ctx    context.Context
		config Config
	}{
		{nil, configured()},
		{canceled, configured()},
		{context.Background(), without(func(c *Config) { c.ProfileID = "" })},
		{context.Background(), without(func(c *Config) { c.BackendGeneration = "" })},
		// Names that the page's wire cannot spell.
		{context.Background(), without(func(c *Config) { c.ProfileID = "profile@other" })},
		{context.Background(), without(func(c *Config) { c.ProfileID = "-profile" })},
		{context.Background(), without(func(c *Config) { c.BackendGeneration = "généré" })},
		{context.Background(), without(func(c *Config) { c.ValidID = nil })},
		{context.Background(), without(func(c *Config) { c.Encode = nil })},
		{context.Background(), without(func(c *Config) { c.Decode = nil })},
		{context.Background(), without(func(c *Config) { c.NewID = nil })},
	} {
		if b, err := New(c.ctx, c.config); b != nil {
			t.Fatal("invalid exchange built")
		} else {
			browserError(t, err, "browser_exchange_invalid")
		}
	}
	b, stop, command := exchangeFixture(t)
	_, err := b.Exchange(nil, command)
	browserError(t, err, "browser_exchange_unavailable")
	_, err = b.Exchange(canceled, command)
	browserError(t, err, "browser_exchange_unavailable")
	_, err = b.Exchange(context.Background(), nil)
	browserError(t, err, "browser_exchange_identity")
	crossed := command
	crossed.Binding.Lease.Identity.ProfileID = "other"
	_, err = b.Exchange(context.Background(), crossed)
	browserError(t, err, "browser_exchange_identity")
	for _, deadline := range []time.Duration{-time.Second, 16 * time.Second} {
		late := command
		late.DeadlineMillis = uint64(time.Now().Add(deadline).UnixMilli())
		_, err = b.Exchange(context.Background(), late)
		browserError(t, err, "browser_deadline_invalid")
		_, err = b.Next(context.Background(), late.DeadlineMillis)
		browserError(t, err, "browser_deadline_invalid")
	}
	browserError(t, complete(b, wire.BrowserReply{CommandId: "absent", Kind: "send", Body: json.RawMessage(`{}`)}), "browser_reply_not_current")
	done := beginBrowserCall(b, context.Background(), command)
	call := nextBrowserCall(t, b)
	browserError(t, b.QuiescePolling(), "browser_exchange_not_quiescent")
	browserError(t, complete(b, wire.BrowserReply{CommandId: call.ID, Kind: "observe", Body: json.RawMessage(`{}`)}), "browser_reply_kind_mismatch")
	browserError(t, awaitBrowserCall(t, done).err, "browser_reply_kind_mismatch")
	if err := b.QuiescePolling(); err != nil {
		t.Fatal(err)
	}
	_, err = b.Exchange(context.Background(), command)
	browserError(t, err, "browser_exchange_quiesced")
	stop()
	_, err = b.Exchange(context.Background(), command)
	browserError(t, err, "browser_exchange_unavailable")
}

func TestBrowserExchangeHoldsAtMostEightLiveCalls(t *testing.T) {
	b, _, command := exchangeFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var done []<-chan browserReplyResult
	for i := 0; i < 8; i++ {
		done = append(done, beginBrowserCall(b, ctx, command))
		nextBrowserCall(t, b)
	}
	_, err := b.Exchange(ctx, command)
	browserError(t, err, "browser_exchange_saturated")
	cancel()
	for _, call := range done {
		if awaitBrowserCall(t, call).err == nil {
			t.Fatal("cancelled call reported known")
		}
	}
	again, stop := context.WithCancel(context.Background())
	defer stop()
	last := beginBrowserCall(b, again, command)
	nextBrowserCall(t, b)
	stop()
	awaitBrowserCall(t, last)
}

// What the codec does not take is refused before the queue, which proves that the
// command had no effect.
func TestACommandThatCannotBeSpelledIsNeverHandedOut(t *testing.T) {
	b, _, command := exchangeFixture(t)
	oversized := command
	oversized.Prompt = strings.Repeat("x", 1<<19)
	misshapen := command
	misshapen.IntentDigest = ""
	for name, refused := range map[string]bridge.Command{
		"no command": nil, "oversized": oversized, "misshapen": misshapen,
		"observe nothing":  bridge.ObserveCommand{Binding: command.Binding, DeadlineMillis: command.DeadlineMillis},
		"observe too much": bridge.ObserveCommand{Binding: command.Binding, Limit: 129, DeadlineMillis: command.DeadlineMillis},
		"no deadline":      bridge.DisposeCommand{Lease: command.Binding.Lease},
	} {
		if reply, err := b.Exchange(context.Background(), refused); reply != nil || !errors.Is(err, client.ErrNotHandedOut) {
			t.Error(name, reply, err)
		}
	}
	if b.State().Issued != 0 {
		t.Fatal("a refused command was queued")
	}
}

// A reply that nobody can read spends the command it names and no other.
func TestADiscardedCommandTakesNoReply(t *testing.T) {
	b, _, command := exchangeFixture(t)
	done := beginBrowserCall(b, context.Background(), command)
	call := nextBrowserCall(t, b)
	if b.Discard("other") || !b.Discard(call.ID) || b.Discard(call.ID) {
		t.Fatal("wrong command spent")
	}
	browserError(t, awaitBrowserCall(t, done).err, "browser_reply_invalid")
}

// The end of the desktop's pipe ends a wait at once, for a command the desktop
// took and for one it never did, and nothing is queued after it. Each deadline
// here is ten seconds away.
func TestBrowserExchangeEndsItsWaitsWithThePipe(t *testing.T) {
	for name, delivered := range map[string]bool{"delivered": true, "queued": false} {
		t.Run(name, func(t *testing.T) {
			b, _, command := exchangeFixture(t)
			done := beginBrowserCall(b, context.Background(), command)
			var call *client.Handout
			if delivered {
				call = nextBrowserCall(t, b)
			} else {
				for b.State().Live == 0 {
					runtime.Gosched()
				}
			}
			b.Disconnect()
			if result := awaitBrowserCall(t, done); !errors.Is(result.err, client.ErrPageGone) || result.reply != nil {
				t.Fatal(result.reply, result.err)
			}
			if call != nil && complete(b, wire.BrowserReply{CommandId: call.ID, Kind: "send", Body: json.RawMessage(`{}`)}) == nil {
				t.Fatal("late reply admitted")
			}
			if reply, err := b.Exchange(context.Background(), command); !errors.Is(err, client.ErrPageGone) || reply != nil || b.State().Live != 0 {
				t.Fatal("queued after the pipe ended:", reply, err)
			}
		})
	}
}

// A command whose name was still being made when the pipe ended is not queued.
func TestNoCommandIsQueuedAfterThePipeEnded(t *testing.T) {
	asked, named := make(chan struct{}), make(chan struct{})
	config := configured()
	config.NewID = func() (string, error) { close(asked); <-named; return envelope.NewID() }
	_, _, command := exchangeFixture(t)
	b, err := New(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	done := beginBrowserCall(b, context.Background(), command)
	<-asked
	b.Disconnect()
	close(named)
	if result := awaitBrowserCall(t, done); !errors.Is(result.err, client.ErrPageGone) || !errors.Is(result.err, client.ErrNotHandedOut) {
		t.Fatal(result.reply, result.err)
	}
	if issued := b.State().Issued; issued != 0 {
		t.Fatal("queued after the pipe ended:", issued)
	}
}

// Whatever the codec says of a reply, the command it answers was handed out.
func TestACodecProvesNothingAboutTheDelivery(t *testing.T) {
	config := configured()
	config.Decode = func(string, []byte) (bridge.Reply, error) {
		return nil, fmt.Errorf("codec: %w", client.ErrNotHandedOut)
	}
	_, _, command := exchangeFixture(t)
	b, err := New(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	done := beginBrowserCall(b, context.Background(), command)
	call := nextBrowserCall(t, b)
	browserError(t, complete(b, wire.BrowserReply{CommandId: call.ID, Kind: "send", Body: json.RawMessage(`{}`)}), "browser_reply_invalid")
	browserError(t, awaitBrowserCall(t, done).err, "browser_reply_invalid")
}

// A runtime that closes is not a pipe that ended.
func TestBrowserExchangeOfAClosedRuntimeIsNotAGonePage(t *testing.T) {
	b, cancel, command := exchangeFixture(t)
	done := beginBrowserCall(b, context.Background(), command)
	nextBrowserCall(t, b)
	cancel()
	if result := awaitBrowserCall(t, done); result.err == nil || errors.Is(result.err, client.ErrPageGone) {
		t.Fatal(result.err)
	}
}

// attach is the first poll of a desktop, which finds nothing.
func attach(t *testing.T, b *Exchange) {
	t.Helper()
	if call, err := b.Next(context.Background(), uint64(time.Now().Add(100*time.Millisecond).UnixMilli())); call != nil || err != nil {
		t.Fatal(call, err)
	}
}

func TestWithoutAPeerACommandIsRefusedAsNeverHandedOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _, command := exchangeFixture(t)
		began := time.Now()
		reply, err := b.Exchange(context.Background(), command)
		if reply != nil || !errors.Is(err, client.ErrNotHandedOut) || time.Since(began) != attachWindow {
			t.Fatal(reply, err, time.Since(began))
		}
		// A desktop that attaches afterwards is not given it.
		attach(t, b)
	})
}

func TestAPeerThatAttachesWithinTheWindowIsGivenTheCommand(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _, command := exchangeFixture(t)
		done := beginBrowserCall(b, context.Background(), command)
		time.Sleep(attachWindow - time.Millisecond)
		call := nextBrowserCall(t, b)
		// From here its own deadline holds and no longer the window.
		time.Sleep(attachWindow)
		raw, _ := json.Marshal(wire.BrowserSent{Binding: bindingOf(t, call), VerificationId: "evidence", Status: "submitted"})
		if err := complete(b, wire.BrowserReply{CommandId: call.ID, Kind: "send", Body: raw}); err != nil {
			t.Fatal(err)
		}
		if result := awaitBrowserCall(t, done); result.err != nil {
			t.Fatal(result.err)
		}
	})
}

func bindingOf(t *testing.T, call *client.Handout) wire.BrowserBinding {
	t.Helper()
	var send wire.BrowserSend
	if err := json.Unmarshal(call.Body, &send); err != nil {
		t.Fatal(err)
	}
	return send.Binding
}

// What decides is whether a poll was given the command, not how the wait ended.
func TestOnlyAnUndeliveredCommandIsProvenNotHandedOut(t *testing.T) {
	for name, end := range map[string]func(*Exchange, context.CancelFunc){
		"deadline":  func(*Exchange, context.CancelFunc) {},
		"pipe":      func(b *Exchange, _ context.CancelFunc) { b.Disconnect() },
		"cancelled": func(_ *Exchange, cancel context.CancelFunc) { cancel() },
	} {
		for _, delivered := range []bool{false, true} {
			synctest.Test(t, func(t *testing.T) {
				b, _, command := exchangeFixture(t)
				attach(t, b)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				began := time.Now()
				done := beginBrowserCall(b, ctx, command)
				synctest.Wait()
				if delivered {
					nextBrowserCall(t, b)
				}
				end(b, cancel)
				result := <-done
				if result.err == nil || errors.Is(result.err, client.ErrNotHandedOut) == delivered {
					t.Error(name, delivered, result.err)
				}
				if name == "pipe" && !errors.Is(result.err, client.ErrPageGone) {
					t.Error("the end of the pipe is not told", result.err)
				}
				// A peer that attached once has the command's whole time.
				if took := time.Since(began); name == "deadline" && took <= attachWindow {
					t.Error("the window ended the wait for an attached peer", took)
				}
			})
		}
	}
}

func TestHandOutRacingTheDeadlineIsOneOrTheOther(t *testing.T) {
	b, _, command := exchangeFixture(t)
	attach(t, b)
	for i := range 300 {
		until := time.Now().Add(3 * time.Millisecond)
		command.DeadlineMillis = uint64(until.UnixMilli())
		given := make(chan bool, 1)
		go func() {
			time.Sleep(time.Until(time.UnixMilli(until.UnixMilli())) + time.Duration(i%21-10)*20*time.Microsecond)
			call, _ := b.Next(context.Background(), uint64(time.Now().Add(20*time.Millisecond).UnixMilli()))
			given <- call != nil
		}()
		_, err := b.Exchange(context.Background(), command)
		if err == nil || errors.Is(err, client.ErrNotHandedOut) == <-given {
			t.Fatal("the answer contradicts the hand-out", err)
		}
	}
}
