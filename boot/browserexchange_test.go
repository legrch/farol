package boot

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	browser "github.com/legrch/farol/modules/chat/infra/browser"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

func exchangeFixture(t *testing.T) (*BrowserExchange, context.CancelFunc, browser.SendCommand) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	b, err := NewBrowserExchange(ctx, wire.Context{ProfileId: "profile", BackendGeneration: "backend"})
	if err != nil {
		t.Fatal(err)
	}
	binding := browser.Binding{ProviderState: "bound", Lease: browser.Lease{Identity: browser.Identity{ProfileID: "profile", OwnerID: "owner", SessionID: "session", TaskID: "task", TurnID: "turn", OperationID: "operation", TurnGeneration: 9007199254740993}, BackendGeneration: "backend", SlotOrdinal: 4, SlotGeneration: 9007199254740995}, ViewID: "view", ViewGeneration: 2, DocumentGeneration: 3, ConversationID: "conversation"}
	command := browser.SendCommand{Binding: binding, Verification: browser.Verification{Binding: binding, Pinned: browser.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "model", Effort: "high", Mode: "instant", ConnectorID: "connector", ConnectorGrantID: "grant"}, Required: browser.RequiredControls{Model: true}, Observed: browser.SelectionFacts{Model: browser.ControlFact{Source: "public-control", Value: "model", Literal: "model"}, Effort: browser.ControlFact{Source: "unknown"}, Mode: browser.ControlFact{Source: "unknown"}, Connector: browser.ControlFact{Source: "unknown"}, ObservedAtMillis: 1}, IntentDigest: strings.Repeat("a", 64), EvidenceID: "evidence"}, IntentDigest: strings.Repeat("a", 64), Prompt: "Useful text 🪔", DeadlineMillis: uint64(time.Now().Add(10 * time.Second).UnixMilli())}
	return b, cancel, command
}
func beginBrowserCall(b *BrowserExchange, ctx context.Context, c browser.Command) <-chan browserReplyResult {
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
func nextBrowserCall(t *testing.T, b *BrowserExchange) *wire.BrowserCommand {
	t.Helper()
	call, err := b.next(context.Background(), uint64(time.Now().Add(time.Second).UnixMilli()))
	if err != nil || call == nil {
		t.Fatalf("missing command: %v", err)
	}
	return call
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
	reply := wire.BrowserReply{CommandId: call.CommandId, Kind: "send", Body: raw}
	if err := b.complete(reply); err != nil {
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
	if b.complete(reply) == nil {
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
			reply := wire.BrowserReply{CommandId: call.CommandId, Kind: "send", Body: json.RawMessage(`{}`)}
			if kind == "crossed-kind" {
				reply.Kind = "observe"
			}
			if b.complete(reply) == nil {
				t.Fatal("invalid reply accepted")
			}
			if awaitBrowserCall(t, done).err == nil {
				t.Fatal("invalid reply became known success")
			}
			if b.complete(reply) == nil || len(b.queue.State().Waiting) != 0 {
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
	if b.complete(wire.BrowserReply{CommandId: call.CommandId, Kind: "send", Body: json.RawMessage(`{}`)}) == nil {
		t.Fatal("late reply admitted")
	}
	if len(b.queue.State().Waiting) != 0 {
		t.Fatal("unknown send requeued")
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
		value, err := b.next(context.Background(), uint64(time.Now().Add(14*time.Second).UnixMilli()))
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

// Exercises both mailbox directions using the shared external snapshot bytes.
// No pipe, browser, provider or admission is involved at this pure layer.
func TestBrowserExchangeAccountSnapshotRoundTrip(t *testing.T) {
	raw, err := os.ReadFile("../api/desktop/v1/fixtures/browser-account-observation.json")
	if err != nil {
		t.Fatal(err)
	}
	var account wire.BrowserAccountObservation
	if err := json.Unmarshal(raw, &account); err != nil {
		t.Fatal(err)
	}
	for _, present := range []bool{true, false} {
		t.Run(map[bool]string{true: "observed", false: "unqualified"}[present], func(t *testing.T) {
			b, _, command := exchangeFixture(t)
			verify := browser.VerifySendCommand{Binding: command.Binding, Requested: command.Verification.Pinned, Required: command.Verification.Required, IntentDigest: command.IntentDigest, DeadlineMillis: command.DeadlineMillis}
			done := beginBrowserCall(b, context.Background(), verify)
			call := nextBrowserCall(t, b)
			if call.Kind != "verify-send" {
				t.Fatal("wrong command")
			}
			proof := toBrowserVerification(command.Verification)
			if present {
				copy := account
				proof.Account = &copy
			}
			encoded, err := json.Marshal(wire.BrowserVerified{Verification: proof})
			if err != nil {
				t.Fatal(err)
			}
			if err := b.complete(wire.BrowserReply{CommandId: call.CommandId, Kind: call.Kind, Body: encoded}); err != nil {
				t.Fatal(err)
			}
			result := awaitBrowserCall(t, done)
			if result.err != nil {
				t.Fatal(result.err)
			}
			returned, ok := result.reply.(browser.VerifiedReply)
			if !ok {
				t.Fatal("wrong reply")
			}
			want := browser.AccountObservation{}
			if present {
				want = browser.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: 1000, ExpiresAtMillis: 60000}
			}
			if returned.Verification.Account != want {
				t.Fatal("inbound account lost or fabricated from pinned account")
			}
			command.Verification = returned.Verification
			done = beginBrowserCall(b, context.Background(), command)
			call = nextBrowserCall(t, b)
			var sent wire.BrowserSend
			if err := json.Unmarshal(call.Body, &sent); err != nil {
				t.Fatal(err)
			}
			if present {
				if sent.Verification.Account == nil || *sent.Verification.Account != account {
					t.Fatal("outbound account changed")
				}
			} else if sent.Verification.Account != nil {
				t.Fatal("omitted account fabricated")
			}
			encoded, err = json.Marshal(wire.BrowserSent{Binding: sent.Binding, VerificationId: sent.Verification.EvidenceId, Status: "submitted", Code: ""})
			if err != nil {
				t.Fatal(err)
			}
			if err := b.complete(wire.BrowserReply{CommandId: call.CommandId, Kind: call.Kind, Body: encoded}); err != nil {
				t.Fatal(err)
			}
			if result := awaitBrowserCall(t, done); result.err != nil {
				t.Fatal(result.err)
			}
		})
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
		dispose := browser.DisposeCommand{Lease: held.Binding.Lease, DeadlineMillis: uint64(time.Now().Add(10 * time.Second).UnixMilli())}
		done := beginBrowserCall(b, context.Background(), dispose)
		call := nextBrowserCall(t, b)
		var body wire.BrowserDispose
		if call.Kind != "dispose" || json.Unmarshal(call.Body, &body) != nil {
			t.Fatal("wrong canonical command")
		}
		raw, _ := json.Marshal(wire.BrowserDisposed{Lease: body.Lease, Confirmed: true, Code: ""})
		reply := wire.BrowserReply{CommandId: call.CommandId, Kind: "dispose", Body: raw}
		if i == 0 {
			first = reply
		}
		if err := b.complete(reply); err != nil {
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
	if b.complete(first) == nil {
		t.Fatal("settled reply was accepted again")
	}
	var send wire.BrowserSend
	if json.Unmarshal(heldCall.Body, &send) != nil {
		t.Fatal("invalid send body")
	}
	raw, _ := json.Marshal(wire.BrowserSent{Binding: send.Binding, VerificationId: send.Verification.EvidenceId, Status: "submitted", Code: ""})
	if err := b.complete(wire.BrowserReply{CommandId: heldCall.CommandId, Kind: "send", Body: raw}); err != nil {
		t.Fatal("in-flight call lost its reply slot:", err)
	}
	if result := awaitBrowserCall(t, heldDone); result.err != nil {
		t.Fatal(result.err)
	}
	if len(b.queue.State().Waiting) != 0 {
		t.Fatal("command redispatched")
	}
}

// Every field holds its own value, so a crossed or dropped field changes bytes.
func pinnedSelection(prefix string) browser.Selection {
	return browser.Selection{Provider: prefix + "-provider", Alias: prefix + "-alias", AccountID: prefix + "-account", ModelID: prefix + "-model", Effort: prefix + "-effort", Mode: prefix + "-mode", ToolsEnabled: true, ConnectorID: prefix + "-connector", ConnectorGrantID: prefix + "-grant"}
}
func pinnedLease() browser.Lease {
	return browser.Lease{Identity: browser.Identity{ProfileID: "profile", OwnerID: "owner", SessionID: "session", TaskID: "task", TurnID: "turn", OperationID: "operation", TurnGeneration: 11}, BackendGeneration: "backend", SlotOrdinal: 3, SlotGeneration: 12}
}
func pinnedBinding() browser.Binding {
	return browser.Binding{ProviderState: "bound", Lease: pinnedLease(), ViewID: "view", ViewGeneration: 13, DocumentGeneration: 14, ConversationID: "conversation"}
}
func pinnedVerification() browser.Verification {
	return browser.Verification{Account: browser.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: 15, ExpiresAtMillis: 16}, Pinned: pinnedSelection("pinned"), Required: browser.RequiredControls{Model: true, Mode: true}, Binding: pinnedBinding(), Observed: browser.SelectionFacts{Model: browser.ControlFact{Source: "public-control", Value: "model-value", Literal: "model-literal"}, Effort: browser.ControlFact{Value: "effort-value", Literal: "effort-literal"}, Mode: browser.ControlFact{Source: "unknown", Value: "mode-value", Literal: "mode-literal"}, Connector: browser.ControlFact{Source: "public-control", Value: "connector-value", Literal: "connector-literal"}, ObservedAtMillis: 17}, PreviousUserTurnID: "previous-user", PreviousReplyID: "previous-reply", IntentDigest: strings.Repeat("a", 64), EvidenceID: "evidence"}
}
func pinnedCommands() []browser.Command {
	return []browser.Command{
		browser.PrepareCommand{Target: browser.Target{Required: browser.RequiredControls{Effort: true, Connector: true}, Mode: "owned-saved", ConversationID: "conversation", PreviousUserTurnID: "previous-user", PreviousReplyID: "previous-reply", Selection: pinnedSelection("target"), Resolution: browser.Resolution{RequestedAlias: "requested-alias", RequestedExecutor: "requested-executor", RequestedEffort: "requested-effort", RequestedMode: "requested-mode", Resolved: pinnedSelection("resolved"), ConfigSHA256: "config", TranslationID: "translation"}}, Lease: pinnedLease(), DeadlineMillis: 101},
		browser.VerifySendCommand{Required: browser.RequiredControls{Model: true}, Binding: pinnedBinding(), Requested: pinnedSelection("requested"), PreviousUserTurnID: "previous-user", PreviousReplyID: "previous-reply", IntentDigest: strings.Repeat("b", 64), DeadlineMillis: 102},
		browser.SendCommand{Binding: pinnedBinding(), Verification: pinnedVerification(), IntentDigest: strings.Repeat("a", 64), Prompt: "Useful text", DeadlineMillis: 103},
		browser.ObserveCommand{Binding: pinnedBinding(), AfterSequence: 9007199254740993, Limit: 128, DeadlineMillis: 104},
		browser.CancelCommand{Binding: pinnedBinding(), DeadlineMillis: 105},
		browser.DisposeCommand{Lease: pinnedLease(), DeadlineMillis: 106},
	}
}

func TestBrowserExchangeCommandBytes(t *testing.T) {
	for i, command := range pinnedCommands() {
		want := pinnedCommandBytes[i]
		kind, body, deadline, err := encodeBrowserCommand(command)
		if err != nil || kind != want.kind || deadline != uint64(101+i) || string(body) != want.body {
			t.Fatalf("%s: %v %d\n%s", kind, err, deadline, body)
		}
		if lease, ok := browserLease(command); !ok || lease != pinnedLease() {
			t.Fatalf("%s: lease %v", kind, lease)
		}
	}
	for _, limit := range []int{0, 129} {
		if _, _, _, err := encodeBrowserCommand(browser.ObserveCommand{Binding: pinnedBinding(), Limit: limit}); err == nil || err.Error() != "browser_command_invalid" {
			t.Fatal("observe limit", limit, err)
		}
	}
	if _, _, _, err := encodeBrowserCommand(browser.ObserveCommand{Binding: pinnedBinding(), Limit: 1}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := encodeBrowserCommand(nil); err == nil || err.Error() != "browser_command_invalid" {
		t.Fatal("nil command", err)
	}
	if _, _, _, err := encodeBrowserCommand(browser.SendCommand{Binding: pinnedBinding(), Verification: pinnedVerification()}); err == nil {
		t.Fatal("command outside the wire schema encoded")
	}
}

func TestBrowserExchangeReplyValues(t *testing.T) {
	binding, verification := pinnedBinding(), pinnedVerification()
	verification.Observed.Effort.Source = "unknown"
	replies := []struct {
		kind string
		want browser.Reply
	}{
		{"prepare", browser.PreparedReply{Saved: true, Readiness: "ready", Binding: binding, Code: "PREPARED"}},
		{"verify-send", browser.VerifiedReply{Verification: verification}},
		{"send", browser.SentReply{Binding: binding, VerificationID: "evidence", Status: "not-sent", Code: "NOT_SENT"}},
		{"observe", browser.ObservedReply{Events: []browser.Observation{{ProviderConversationID: "provider", Binding: binding, Sequence: 18, ObservedAtMillis: 19, Kind: "accepted", Text: "text", Code: "CODE", UserTurnID: "user", ReplyID: "reply", SegmentID: "segment"}}, Gap: true}},
		{"cancel", browser.CancelledReply{Binding: binding, Status: "requested", Code: "REQUESTED"}},
		{"dispose", browser.DisposedReply{Lease: binding.Lease, Confirmed: true, Code: "DISPOSED"}},
	}
	for i, reply := range replies {
		body := pinnedReplyBytes[i]
		got, err := decodeBrowserReply(reply.kind, json.RawMessage(body))
		if err != nil || !reflect.DeepEqual(got, reply.want) {
			t.Fatalf("%s: %v\n%#v", reply.kind, err, got)
		}
		padded := json.RawMessage(body + strings.Repeat(" ", ipc.MaxFrameBytes/2))
		if _, err := decodeBrowserReply(reply.kind, padded); err == nil || err.Error() != "browser_reply_invalid" {
			t.Fatal(reply.kind, "oversized reply", err)
		}
		if _, err := decodeBrowserReply(reply.kind, json.RawMessage(`{}`)); err == nil {
			t.Fatal(reply.kind, "empty reply decoded")
		}
	}
	duplicate := strings.Replace(pinnedReplyBytes[5], `"confirmed":true`, `"confirmed":false,"confirmed":true`, 1)
	if _, err := decodeBrowserReply("dispose", json.RawMessage(duplicate)); err == nil || err.Error() != "browser_reply_invalid" {
		t.Fatal("duplicate key", err)
	}
	if _, err := decodeBrowserReply("other", json.RawMessage(`{}`)); err == nil || err.Error() != "browser_reply_invalid" {
		t.Fatal("unknown kind", err)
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
	for _, c := range []struct {
		ctx  context.Context
		peer wire.Context
	}{
		{nil, wire.Context{ProfileId: "profile", BackendGeneration: "backend"}},
		{canceled, wire.Context{ProfileId: "profile", BackendGeneration: "backend"}},
		{context.Background(), wire.Context{BackendGeneration: "backend"}},
		{context.Background(), wire.Context{ProfileId: "profile"}},
	} {
		if b, err := NewBrowserExchange(c.ctx, c.peer); b != nil {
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
		_, err = b.next(context.Background(), late.DeadlineMillis)
		browserError(t, err, "browser_deadline_invalid")
	}
	browserError(t, b.complete(wire.BrowserReply{CommandId: "absent", Kind: "send", Body: json.RawMessage(`{}`)}), "browser_reply_not_current")
	done := beginBrowserCall(b, context.Background(), command)
	call := nextBrowserCall(t, b)
	browserError(t, b.QuiescePolling(), "browser_exchange_not_quiescent")
	browserError(t, b.complete(wire.BrowserReply{CommandId: call.CommandId, Kind: "observe", Body: json.RawMessage(`{}`)}), "browser_reply_kind_mismatch")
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

func TestBrowserExchangeMethods(t *testing.T) {
	b, _, command := exchangeFixture(t)
	methods := b.Methods()
	next, reply := methods["chat.browser.next"], methods["chat.browser.reply"]
	if len(methods) != 2 || !next.Concurrent || reply.Concurrent || next.AfterReply != nil || reply.AfterReply != nil {
		t.Fatal("method table changed")
	}
	call := func(method desktop.Method, ctx context.Context, operation, body, status, code, data string) {
		t.Helper()
		out, err := method.Handle(ctx, desktop.Request{OperationID: operation, Body: json.RawMessage(body)})
		if err != nil || out.Status != status || out.Code != code || string(out.Data) != data {
			t.Fatalf("outcome = %+v %v, want %s %s %s", out, err, status, code, data)
		}
	}
	invalid := func(method desktop.Method, ctx context.Context, operation, body string) {
		t.Helper()
		call(method, ctx, operation, body, "refused", "invalid_ingress_request", "")
	}
	soon := func() string {
		return `{"deadlineMillis":"` + desktop.Decimal(uint64(time.Now().Add(20*time.Millisecond).UnixMilli())) + `"}`
	}
	live := context.Background()
	invalid(next, live, "operation", soon())
	invalid(next, live, "", `{`)
	invalid(next, live, "", `{}`)
	invalid(next, live, "", `{"deadlineMillis":"1","deadlineMillis":"1"}`)
	call(next, live, "", `{"deadlineMillis":"1"}`, "unavailable", "browser_exchange_unavailable", "")
	call(next, live, "", soon(), "ok", "", `{}`)

	done := beginBrowserCall(b, live, browser.DisposeCommand{Lease: command.Binding.Lease, DeadlineMillis: command.DeadlineMillis})
	out, err := next.Handle(live, desktop.Request{Body: json.RawMessage(`{"deadlineMillis":"` + desktop.Decimal(uint64(time.Now().Add(time.Second).UnixMilli())) + `"}`)})
	if err != nil || out.Status != "ok" {
		t.Fatal(out, err)
	}
	var result wire.BrowserNextResult
	if err := json.Unmarshal(out.Data, &result); err != nil || result.Command == nil || result.Command.Kind != "dispose" {
		t.Fatal("command not delivered", err)
	}
	var disposed wire.BrowserDispose
	if err := json.Unmarshal(result.Command.Body, &disposed); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(wire.BrowserDisposed{Lease: disposed.Lease, Confirmed: true})
	id := result.Command.CommandId
	encoded, _ := json.Marshal(wire.BrowserReply{CommandId: id, Kind: "dispose", Body: raw})
	canceled, cancel := context.WithCancel(live)
	cancel()
	invalid(reply, live, "", string(encoded))
	invalid(reply, live, "other", string(encoded))
	invalid(reply, canceled, id, string(encoded))
	invalid(reply, live, id, `{}`)
	call(reply, live, id, string(encoded), "ok", "", `{}`)
	if result := awaitBrowserCall(t, done); result.err != nil {
		t.Fatal(result.err)
	}
	call(reply, live, id, string(encoded), "refused", "browser_reply_refused", "")
}

// The bytes below were captured from the exchange before it left boot.
const pinnedLeaseJSON = `{"identity":{"profileId":"profile","ownerId":"owner","sessionId":"session","taskId":"task","turnId":"turn","operationId":"operation","turnGeneration":"11"},"backendGeneration":"backend","slotOrdinal":3,"slotGeneration":"12"}`
const pinnedBindingJSON = `{"lease":` + pinnedLeaseJSON + `,"viewId":"view","viewGeneration":"13","documentGeneration":"14","conversationId":"conversation","providerState":"bound"}`
const pinnedVerificationJSON = `{"binding":` + pinnedBindingJSON + `,"observed":{"model":{"source":"public-control","value":"model-value","literal":"model-literal"},"effort":{"source":"unknown","value":"effort-value","literal":"effort-literal"},"mode":{"source":"unknown","value":"mode-value","literal":"mode-literal"},"connector":{"source":"public-control","value":"connector-value","literal":"connector-literal"},"observedAtMillis":"17"},"previousUserTurnId":"previous-user","previousReplyId":"previous-reply","intentDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","evidenceId":"evidence","required":{"model":true,"effort":false,"mode":true,"connector":false},"pinned":{"provider":"pinned-provider","alias":"pinned-alias","accountId":"pinned-account","modelId":"pinned-model","effort":"pinned-effort","mode":"pinned-mode","connectorId":"pinned-connector","connectorGrantId":"pinned-grant","toolsEnabled":true},"account":{"state":"observed","source":"provider-session-v1","principalKey":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","observedAtMillis":"15","expiresAtMillis":"16"}}`

var pinnedCommandBytes = []struct{ kind, body string }{
	{"prepare", `{"target":{"mode":"owned-saved","conversationId":"conversation","previousUserTurnId":"previous-user","previousReplyId":"previous-reply","selection":{"provider":"target-provider","alias":"target-alias","accountId":"target-account","modelId":"target-model","effort":"target-effort","mode":"target-mode","connectorId":"target-connector","connectorGrantId":"target-grant","toolsEnabled":true},"resolution":{"requestedAlias":"requested-alias","requestedExecutor":"requested-executor","requestedEffort":"requested-effort","requestedMode":"requested-mode","configSHA256":"config","translationId":"translation","resolved":{"provider":"resolved-provider","alias":"resolved-alias","accountId":"resolved-account","modelId":"resolved-model","effort":"resolved-effort","mode":"resolved-mode","connectorId":"resolved-connector","connectorGrantId":"resolved-grant","toolsEnabled":true}},"required":{"model":false,"effort":true,"mode":false,"connector":true}},"lease":` + pinnedLeaseJSON + `,"deadlineMillis":"101"}`},
	{"verify-send", `{"binding":` + pinnedBindingJSON + `,"requested":{"provider":"requested-provider","alias":"requested-alias","accountId":"requested-account","modelId":"requested-model","effort":"requested-effort","mode":"requested-mode","connectorId":"requested-connector","connectorGrantId":"requested-grant","toolsEnabled":true},"previousUserTurnId":"previous-user","previousReplyId":"previous-reply","intentDigest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","deadlineMillis":"102","required":{"model":true,"effort":false,"mode":false,"connector":false}}`},
	{"send", `{"binding":` + pinnedBindingJSON + `,"verification":` + pinnedVerificationJSON + `,"intentDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","prompt":"Useful text","deadlineMillis":"103"}`},
	{"observe", `{"binding":` + pinnedBindingJSON + `,"afterSequence":"9007199254740993","limit":128,"deadlineMillis":"104"}`},
	{"cancel", `{"binding":` + pinnedBindingJSON + `,"deadlineMillis":"105"}`},
	{"dispose", `{"lease":` + pinnedLeaseJSON + `,"deadlineMillis":"106"}`},
}

var pinnedReplyBytes = []string{
	`{"saved":true,"readiness":"ready","binding":` + pinnedBindingJSON + `,"code":"PREPARED"}`,
	`{"verification":` + pinnedVerificationJSON + `}`,
	`{"binding":` + pinnedBindingJSON + `,"verificationId":"evidence","status":"not-sent","code":"NOT_SENT"}`,
	`{"events":[{"binding":` + pinnedBindingJSON + `,"sequence":"18","observedAtMillis":"19","kind":"accepted","text":"text","code":"CODE","userTurnId":"user","replyId":"reply","segmentId":"segment","providerConversationId":"provider"}],"gap":true}`,
	`{"binding":` + pinnedBindingJSON + `,"status":"requested","code":"REQUESTED"}`,
	`{"lease":` + pinnedLeaseJSON + `,"confirmed":true,"code":"DISPOSED"}`,
}
