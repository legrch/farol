package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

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
	raw, _ := json.Marshal(wire.BrowserSent{
		Binding:        send.Binding,
		VerificationId: send.Verification.EvidenceId,
		Status:         "submitted",
		Code:           "",
	})
	reply := wire.BrowserReply{
		CommandId: call.ID,
		Kind:      "send",
		Body:      raw,
	}
	if err := complete(b, reply); err != nil {
		t.Fatal(err)
	}
	result := awaitBrowserCall(t, done)
	if result.err != nil {
		t.Fatal(result.err)
	}
	sent, ok := result.reply.(browser.SentReply)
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
	if complete(b, wire.BrowserReply{
		CommandId: call.ID,
		Kind:      "send",
		Body:      json.RawMessage(`{}`),
	}) == nil {
		t.Fatal("late reply admitted")
	}
	if len(b.queue.State().Waiting) != 0 {
		t.Fatal("unknown send requeued")
	}
}

// A send reply that lands past its deadline, or whose decoding outlasts it, is
// refused and the dispatched send stays unknown.
func TestBrowserExchangeKeepsAnExpiredSendUnknown(t *testing.T) {
	for name, reads := range map[string]int64{
		"before-decoding": 0,
		"while-decoding":  1,
	} {
		t.Run(name, func(t *testing.T) {
			b, _, command := exchangeFixture(t)
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx := &browserDeadline{
				Context: base,
				at:      time.Now().Add(5 * time.Second),
			}
			ctx.left.Store(1 << 30)
			done := beginBrowserCall(b, ctx, command)
			call := nextBrowserCall(t, b)
			var send wire.BrowserSend
			if json.Unmarshal(call.Body, &send) != nil {
				t.Fatal("bad command")
			}
			raw, _ := json.Marshal(wire.BrowserSent{
				Binding:        send.Binding,
				VerificationId: send.Verification.EvidenceId,
				Status:         "submitted",
				Code:           "",
			})
			reply := wire.BrowserReply{
				CommandId: call.ID,
				Kind:      "send",
				Body:      raw,
			}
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
	command.Binding.Reservation.BackendGeneration = "other"
	if _, err := b.Exchange(context.Background(), command); err == nil {
		t.Fatal("crossed scope")
	}
	command.Binding.Reservation.BackendGeneration = "backend"
	command.DeadlineMillis = 1
	if _, err := b.Exchange(context.Background(), command); err == nil {
		t.Fatal("expired command")
	}
	if b.queue.State().Issued != 0 || len(b.queue.State().Waiting) != 0 {
		t.Fatal("refused input became pending work")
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
	crossed.Binding.Reservation.Identity.ProfileID = "other"
	_, err = b.Exchange(context.Background(), crossed)
	browserError(t, err, "browser_exchange_identity")
	for _, deadline := range []time.Duration{-time.Second, 16 * time.Second} {
		late := command
		late.DeadlineMillis = uint64(time.Now().Add(deadline).UnixMilli())
		_, err = b.Exchange(context.Background(), late)
		browserError(t, err, "browser_deadline_invalid")
		_, err = b.FindNext(context.Background(), late.DeadlineMillis)
		browserError(t, err, "browser_deadline_invalid")
	}
	browserError(t, complete(b, wire.BrowserReply{
		CommandId: "absent",
		Kind:      "send",
		Body:      json.RawMessage(`{}`),
	}), "browser_reply_not_current")
	done := beginBrowserCall(b, context.Background(), command)
	call := nextBrowserCall(t, b)
	browserError(t, b.QuiescePolling(), "browser_exchange_not_quiescent")
	browserError(t, complete(b, wire.BrowserReply{
		CommandId: call.ID,
		Kind:      "observe",
		Body:      json.RawMessage(`{}`),
	}), "browser_reply_kind_mismatch")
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
	for name, refused := range map[string]browser.Command{
		"no command":      nil,
		"oversized":       oversized,
		"misshapen":       misshapen,
		"observe nothing": browser.ObserveCommand{Binding: command.Binding, DeadlineMillis: command.DeadlineMillis},
		"observe too much": browser.ObserveCommand{
			Binding:        command.Binding,
			Limit:          129,
			DeadlineMillis: command.DeadlineMillis,
		},
		"no deadline": browser.ObserveCommand{Binding: command.Binding, Limit: 1},
	} {
		if reply, err := b.Exchange(context.Background(), refused); reply != nil || !errors.Is(err, clientport.ErrNotHandedOut) {
			t.Error(name, reply, err)
		}
	}
	if b.State().Issued != 0 {
		t.Fatal("a refused command was queued")
	}
}

func TestWithoutAPeerACommandIsRefusedAsNeverHandedOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _, command := exchangeFixture(t)
		began := time.Now()
		reply, err := b.Exchange(context.Background(), command)
		if reply != nil || !errors.Is(err, clientport.ErrNotHandedOut) || time.Since(began) != attachWindow {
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
		raw, _ := json.Marshal(wire.BrowserSent{
			Binding:        bindingOf(t, call),
			VerificationId: "evidence",
			Status:         "submitted",
		})
		if err := complete(b, wire.BrowserReply{
			CommandId: call.ID,
			Kind:      "send",
			Body:      raw,
		}); err != nil {
			t.Fatal(err)
		}
		if result := awaitBrowserCall(t, done); result.err != nil {
			t.Fatal(result.err)
		}
	})
}
