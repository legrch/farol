//go:build darwin || linux

package conversation_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	domainbrowser "github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	handoffrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/handoff"
	"golang.org/x/sys/unix"
)

// Facade wiring fixture: actual lifecycle retirement, handoff and private reader
// witness, with disposable handoff files. Journal/result durability, browser,
// host drain and terminal are fixtures, not boot/restart/provider qualification.
type retainedJournal struct {
	journal
	root        domainjournal.Root
	afterCommit func()
}

func (j *retainedJournal) OpenFresh(_ context.Context, s domainjournal.Scope) (*repo.JournalHead, error) {
	return &repo.JournalHead{Scope: s, Root: j.root}, nil
}
func (j *retainedJournal) Commit(ctx context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	r, err := j.journal.Commit(ctx, w)
	if err == nil && j.afterCommit != nil {
		j.afterCommit()
	}
	return r, err
}
func (j *retainedJournal) Retire(_ context.Context, w domainjournal.RetirementWrite) (*domainjournal.RetirementReceipt, error) {
	if w.PreviousRevision != j.revision {
		return nil, errors.New("fixture retirement revision")
	}
	return &domainjournal.RetirementReceipt{Write: domainjournal.CopyRetirement(w), PublicationDigest: [32]byte{7}}, nil
}

type retainedResults struct {
	root          domainjournal.Root
	value         store.RetainRequest
	publication   domainjournal.ResultPublication
	readErr       error
	reads, writes int
}

func (r *retainedResults) Retain(_ context.Context, v store.RetainRequest) (*store.RetainReceipt, error) {
	r.writes++
	v.Payload = append([]byte(nil), v.Payload...)
	r.value = v
	r.publication = domainjournal.ResultPublication{Version: 1, Root: r.root, StorageRoot: domainjournal.Root{Device: r.root.Device, Inode: r.root.Inode + 1, OwnerUID: r.root.OwnerUID}, Digest: [32]byte{1}, EncodedBytes: 1024}
	return &store.RetainReceipt{Binding: v.Binding, Result: v.Result, Bytes: len(v.Payload), Conversation: v.Conversation, Publication: r.publication}, nil
}
func (r *retainedResults) Read(_ context.Context, q store.ResultRead) (*store.RetainRequest, error) {
	r.reads++
	if r.readErr != nil {
		return nil, r.readErr
	}
	if q.Binding != r.value.Binding || q.Result != r.value.Result || q.Publication != r.publication {
		return nil, handoff.Refused
	}
	v := r.value
	v.Payload = append([]byte(nil), v.Payload...)
	return &v, nil
}
func (*retainedResults) Fence(context.Context) error { panic("unexpected result fence") }

type retainedBrowser struct {
	browser
	prepares     int
	target       domainconversation.Target
	verification domainbrowser.VerifySendRequest
	sent         client.SendRequest
}

func (b *retainedBrowser) Prepare(r client.PrepareRequest) (*client.PrepareResponse, error) {
	b.prepares++
	b.target = r.Target
	v, err := b.browser.Prepare(r)
	if r.Target.Mode == domainconversation.OwnedSaved {
		v.Saved = true
		v.Binding.ProviderState = domainbrowser.ProviderBound
		v.Binding.ConversationID = r.Target.ConversationID
	}
	return v, err
}
func (b *retainedBrowser) VerifySend(r domainbrowser.VerifySendRequest) (*domainbrowser.SendVerification, error) {
	b.verification = r
	v, err := b.browser.VerifySend(r)
	v.PreviousUserTurnID, v.PreviousReplyID = r.PreviousUserTurnID, r.PreviousReplyID
	return v, err
}
func (b *retainedBrowser) Send(r client.SendRequest) (*client.SendResponse, error) {
	b.sent = r
	return b.browser.Send(r)
}

// Tests are synchronous. Revision pins the original activation so renewed
// authority cannot resurrect the original witness captured by an admitted turn.
type retainedAuthority struct {
	scope    capability.HistoryReadScope
	revision uint64
}
type retainedLease struct {
	owner    *retainedAuthority
	revision uint64
}

func (a *retainedAuthority) AdmitHistoryRead(context.Context) (capability.HistoryReadLease, error) {
	return &retainedLease{a, a.revision}, nil
}
func (l *retainedLease) WithCurrent(ctx context.Context, f func(capability.HistoryReadScope) error) error {
	if ctx.Err() != nil || l.revision != l.owner.revision {
		return handoff.Refused
	}
	return f(l.owner.scope)
}

type retainedFixture struct {
	facade    *conversation.Facade
	history   *conversation.History
	reader    *handoff.HistoryReader
	input     conversation.Input
	journal   *retainedJournal
	browser   *retainedBrowser
	results   *retainedResults
	authority *retainedAuthority
}

func newRetainedFixture(t *testing.T) *retainedFixture {
	t.Helper()
	return newRetainedFixtureWithResolution(t, false)
}

func newRetainedFixtureWithResolution(t *testing.T, configured bool) *retainedFixture {
	t.Helper()
	return newRetainedFixtureAfter(t, configured, nil)
}

// unlockHook runs released each time the Chat owner lets its gate go.
type unlockHook struct {
	sync.Mutex
	released func()
}

func (g *unlockHook) Unlock() {
	g.Mutex.Unlock()
	if g.released != nil {
		g.released()
	}
}

// after runs on the old owner once its turn is settled, before it retires.
type afterTurn func(*lifecycle.Service, *unlockHook, *retainedJournal, *lifecycle.Conversation, domainconversation.Input)

func newRetainedFixtureAfter(t *testing.T, configured bool, after afterTurn) *retainedFixture {
	t.Helper()
	ctx := context.Background()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	chat := filepath.Join(parent, "chat")
	if err = os.Mkdir(chat, 0700); err != nil {
		t.Fatal(err)
	}
	root := func(path string) handoffrepo.Root {
		var s unix.Stat_t
		if err := unix.Lstat(path, &s); err != nil {
			t.Fatal(err)
		}
		return handoffrepo.Root{Path: path, Identity: domainjournal.Root{Device: uint64(s.Dev), Inode: s.Ino, OwnerUID: s.Uid}}
	}
	roots := handoffrepo.Roots{ProfileID: "profile", Parent: root(parent), Chat: root(chat)}
	store, err := handoffrepo.New(ctx, roots)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	bound := domainhandoff.Binding{ProfileID: "profile", BackendGeneration: "old-backend", BuildID: "build", HostLifetimeID: "old-host", ChildLaunchID: "old-child", ParentRoot: roots.Parent.Identity, ChatRoot: roots.Chat.Identity}
	oldJournal := &retainedJournal{root: bound.ChatRoot}
	r := &retainedResults{root: bound.ChatRoot}
	deps := func(j *retainedJournal, b client.Browser) lifecycle.Dependencies {
		return lifecycle.Dependencies{Gate: &unlockHook{}, Journal: j, Browser: b, Results: r, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}}
	}
	oldDeps := deps(oldJournal, &browser{})
	old, err := lifecycle.New(ctx, domainjournal.Scope{ProfileID: "profile", BackendGeneration: "old-backend"}, oldDeps)
	if err != nil {
		t.Fatal(err)
	}
	i := domainconversation.Input{Binding: turn.TurnBinding{ProfileID: "profile", BackendGeneration: "old-backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 31, ParticipantID: "participant", OperationID: "old-operation", TurnID: "old-turn", TurnGeneration: 2}, Required: selection.RequiredControls{Model: true, Effort: true}, Selection: selection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "cheap", Effort: "low"}, Prompt: "synthetic old prompt"}
	if configured {
		i.Resolution = selection.ModelResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", Resolved: i.Selection, ConfigSHA256: strings.Repeat("a", 64), TranslationID: "original"}
	}
	c, err := createOn(old, ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = prepareOn(old, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err = c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 3; n++ {
		if err = c.Observe(ctx, 100); err != nil {
			t.Fatal(err)
		}
	}
	result, err := c.Result(ctx)
	if err != nil || !result.Complete {
		t.Fatal("missing fixture result", err)
	}
	if err = c.Acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	if err = c.Observe(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if after != nil {
		after(old, oldDeps.Gate.(*unlockHook), oldJournal, c, i)
	}
	proof, err := retired(old, ctx)
	if err != nil {
		t.Fatal(err)
	}
	h, err := handoff.New(store)
	if err != nil {
		t.Fatal(err)
	}
	p, err := captured(h, ctx, bound, "handoff", proof)
	if err != nil {
		t.Fatal(err)
	}
	ack, err := acked(h, ctx, domainhandoff.ACK{Publication: *p})
	if err != nil {
		t.Fatal(err)
	}
	zero := 0
	err = observed(store, ctx, domainhandoff.Terminal{Publication: *p, KnownACKDigest: ack, Kind: domainhandoff.NormalExit, StopMode: domainhandoff.GracefulStop, ExitCode: &zero})
	if err != nil {
		t.Fatal(err)
	}
	bound.BackendGeneration, bound.HostLifetimeID, bound.ChildLaunchID = "backend", "host", "child"
	scope := domainjournal.Scope{ProfileID: "profile", BackendGeneration: "backend"}
	// The recorder moved the head on; the successor is a new owner of the store.
	if h, err = handoff.New(store); err != nil {
		t.Fatal(err)
	}
	next, err := consumeOnce(h, ctx, domainhandoff.Consumption{PreviousHostDrainConfirmed: true, Next: scope, NextBinding: bound, AttemptID: "attempt"})
	if err != nil {
		t.Fatal(err)
	}
	a := &retainedAuthority{scope: capability.HistoryReadScope{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner"}}
	reader, err := handoff.NewHistoryReader(next.History, handoff.HistoryDependencies{Authority: a, Results: r, ResultBytesLimit: lifecycle.OutputBytesLimit})
	if err != nil {
		t.Fatal(err)
	}
	j, b := &retainedJournal{root: bound.ChatRoot}, &retainedBrowser{}
	s, err := lifecycle.New(ctx, scope, deps(j, b))
	if err != nil {
		t.Fatal(err)
	}
	input := conversation.Input{Binding: conversation.Binding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 31, ParticipantID: "participant", OperationID: "operation", TurnID: "turn", TurnGeneration: 1}, Required: conversation.RequiredControls{Model: true, Effort: true}, Selection: conversation.Selection{Provider: "farol", Alias: "chatgpt", AccountID: "account", ModelID: "cheap", Effort: "low"}, Prompt: "synthetic new prompt"}
	if configured {
		input.Resolution = conversation.ModelResolution{RequestedAlias: i.Resolution.RequestedAlias, RequestedExecutor: i.Resolution.RequestedExecutor, RequestedEffort: i.Resolution.RequestedEffort, Resolved: input.Selection, ConfigSHA256: i.Resolution.ConfigSHA256, TranslationID: i.Resolution.TranslationID}
	}
	return &retainedFixture{conversation.New(lifecycle.For(s)), conversation.NewHistory(reader), reader, input, j, b, r, a}
}

func TestContinueRetainedAuthorizedPreservesDurableResolution(t *testing.T) {
	for _, change := range []string{"configured", "hash", "translation", "requested-effort", "configured-to-zero", "zero-to-invented", "zero"} {
		t.Run(change, func(t *testing.T) {
			configured := change != "zero" && change != "zero-to-invented"
			f := newRetainedFixtureWithResolution(t, configured)
			switch change {
			case "hash":
				f.input.Resolution.ConfigSHA256 = strings.Repeat("b", 64)
			case "translation":
				f.input.Resolution.TranslationID = "replacement"
			case "requested-effort":
				f.input.Resolution.RequestedEffort = "high"
			case "configured-to-zero":
				f.input.Resolution = conversation.ModelResolution{}
			case "zero-to-invented":
				f.input.Resolution = conversation.ModelResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", Resolved: f.input.Selection, ConfigSHA256: strings.Repeat("a", 64), TranslationID: "invented"}
			}
			h, err := f.facade.ContinueRetainedAuthorized(context.Background(), f.history, "conversation", f.input, retainedGuard)
			if change != "configured" && change != "zero" {
				if h != nil {
					t.Fatal("changed durable resolution returned handle")
				}
				expectRetainedFailure(t, err, "chat-conversation", "CHAT_LIFECYCLE_MISMATCH")
				if f.journal.revision != 0 || f.browser.prepares != 0 || f.browser.sends != 0 || f.results.writes != 1 {
					t.Fatal("changed durable resolution performed work")
				}
				return
			}
			if err != nil || h == nil || f.journal.revision == 0 || f.browser.prepares != 0 || f.browser.sends != 0 {
				t.Fatal("exact durable resolution was not admitted without dispatch", err)
			}
			original := f.results.value.Conversation.Evidence
			if configured != (original.ResolutionSource == "configured") || (!configured && (original.ResolutionSource != "unknown" || original.Resolution != (selection.ModelResolution{}))) {
				t.Fatal("historical resolution provenance changed", original)
			}
		})
	}
}

func retainedGuard(ctx context.Context, c *conversation.SendCurrent) error {
	return c.WithCurrent(ctx, func(*conversation.Binding) error { return nil })
}
func expectRetainedFailure(t *testing.T, err error, source, code string) {
	t.Helper()
	var f *conversation.Failure
	if !errors.As(err, &f) || f.Source != source || f.Code != code || f.Retry != "never" {
		t.Fatalf("failure=%v, want %s/%s", err, source, code)
	}
}

func TestContinueRetainedAuthorizedMapsPromptAnchorsGuardAndReplay(t *testing.T) {
	f := newRetainedFixture(t)
	ctx := context.Background()
	calls, replacement := 0, 0
	var captured *conversation.SendCurrent
	guard := func(ctx context.Context, c *conversation.SendCurrent) error {
		calls++
		captured = c
		if f.browser.verifies != 1 || f.browser.sends != 0 {
			t.Fatal("guard not at final dispatch")
		}
		return c.WithCurrent(ctx, func(b *conversation.Binding) error {
			if *b != f.input.Binding {
				t.Fatal("guard binding changed")
			}
			return nil
		})
	}
	h, err := f.facade.ContinueRetainedAuthorized(ctx, f.history, "conversation", f.input, guard)
	if err != nil || h == nil {
		t.Fatal(err)
	}
	revision := f.journal.revision
	replay, err := f.facade.ContinueRetainedAuthorized(ctx, f.history, "conversation", f.input, func(context.Context, *conversation.SendCurrent) error { replacement++; return nil })
	if err != nil || replay == nil || f.journal.revision != revision {
		t.Fatal("replay admitted twice", err)
	}
	if calls != 0 || f.browser.prepares != 0 || f.results.writes != 1 {
		t.Fatal("admission performed effect")
	}
	changed := f.input
	changed.Prompt = "different new prompt"
	if h, err := f.facade.ContinueRetainedAuthorized(ctx, f.history, "conversation", changed, retainedGuard); h != nil || err == nil {
		t.Fatal("changed replay accepted")
	}
	prepared, err := f.facade.PrepareNext(ctx, 100)
	if err != nil || prepared.Binding != f.input.Binding {
		t.Fatal("prepare mapping", err)
	}
	if err = replay.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || replacement != 0 || f.browser.sends != 1 {
		t.Fatal("original final guard replaced")
	}
	if f.browser.sent.Prompt != f.input.Prompt || f.browser.target.Mode != domainconversation.OwnedSaved || f.browser.target.ConversationID != "conversation" || f.browser.verification.PreviousUserTurnID != "user" || f.browser.verification.PreviousReplyID != "reply" || f.browser.verification.Requested != f.results.value.Conversation.Requested || f.browser.verification.Required != (selection.RequiredControls{Model: true, Effort: true}) {
		t.Fatal("fresh input or retained anchors lost")
	}
	if err = captured.WithCurrent(ctx, func(*conversation.Binding) error { return nil }); err == nil {
		t.Fatal("dispatch capability escaped")
	}
	if _, err = h.Result(ctx); err == nil {
		t.Fatal("old result became new turn result")
	}
	page, err := f.reader.List(ctx, 0)
	if err != nil || page.Total != 1 {
		t.Fatal("history changed", err)
	}
	old, err := f.reader.Read(ctx, page.Entries[0].Key)
	if err != nil || old.Text != "<answer>\nline two" || f.results.writes != 1 {
		t.Fatal("old retained result changed", err)
	}
}

func TestContinueRetainedAuthorizedRejectsMissingDependencies(t *testing.T) {
	f := newRetainedFixture(t)
	for _, tc := range []struct {
		name         string
		facade       *conversation.Facade
		history      *conversation.History
		auth         conversation.SendAuthorization
		source, code string
	}{
		{"nil facade", nil, f.history, retainedGuard, "chat-conversation", string(lifecycle.Invalid)},
		{"nil service", conversation.New(nil), f.history, retainedGuard, "chat-conversation", string(lifecycle.Invalid)},
		{"nil authorization", f.facade, f.history, nil, "chat-conversation", string(lifecycle.Invalid)},
		{"nil history", f.facade, nil, retainedGuard, "chat-history", string(handoff.Refused)},
		{"nil reader", f.facade, conversation.NewHistory(nil), retainedGuard, "chat-history", string(handoff.Refused)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reads := f.results.reads
			h, err := tc.facade.ContinueRetainedAuthorized(context.Background(), tc.history, "conversation", f.input, tc.auth)
			if h != nil {
				t.Fatal("missing dependency returned handle")
			}
			expectRetainedFailure(t, err, tc.source, tc.code)
			if f.results.reads != reads || f.journal.revision != 0 || f.browser.prepares != 0 {
				t.Fatal("missing dependency performed work")
			}
		})
	}
}

func TestContinueRetainedAuthorizedClassifiesHistoryFailures(t *testing.T) {
	for _, name := range []string{"invalid CID", "missing CID", "empty history", "crossed owner", "crossed profile", "crossed backend", "crossed result CID", "missing reply", "corrupt payload", "read error", "nil context", "cancelled context"} {
		t.Run(name, func(t *testing.T) {
			f := newRetainedFixture(t)
			ctx := context.Background()
			cid, code := "conversation", string(handoff.Refused)
			switch name {
			case "invalid CID":
				cid = ""
				code = string(handoff.Invalid)
			case "missing CID":
				cid = "absent"
			case "empty history":
				r, err := handoff.NewEmptyHistoryReader(domainjournal.Scope{ProfileID: "profile", BackendGeneration: "backend"}, f.authority)
				if err != nil {
					t.Fatal(err)
				}
				f.history = conversation.NewHistory(r)
			case "crossed owner":
				f.authority.scope.OwnerID = "another"
			case "crossed profile":
				f.authority.scope.ProfileID = "another"
			case "crossed backend":
				f.authority.scope.BackendGeneration = "another"
			case "crossed result CID":
				f.results.value.Conversation.ProviderConversationID = "another"
			case "missing reply":
				f.results.value.Conversation.ProviderReplyID = ""
			case "corrupt payload":
				f.results.value.Payload = []byte{0xff}
			case "read error":
				f.results.readErr = errors.New("fixture unavailable")
				code = "CHAT_HISTORY_UNAVAILABLE"
			case "nil context":
				ctx = nil
				code = string(handoff.Invalid)
			case "cancelled context":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				code = string(handoff.Invalid)
			}
			h, err := f.facade.ContinueRetainedAuthorized(ctx, f.history, cid, f.input, retainedGuard)
			if h != nil {
				t.Fatal("invalid history returned handle")
			}
			expectRetainedFailure(t, err, "chat-history", code)
			if f.journal.revision != 0 || f.browser.prepares != 0 || f.browser.sends != 0 || f.results.writes != 1 {
				t.Fatal("history failure performed effect")
			}
		})
	}
}

func TestContinueRetainedAuthorizedLifecycleScopeChecks(t *testing.T) {
	for _, name := range []string{"owner", "profile", "backend", "old operation", "old turn", "selection", "service scope"} {
		t.Run(name, func(t *testing.T) {
			f := newRetainedFixture(t)
			i := f.input
			switch name {
			case "owner":
				i.Binding.OwnerID = "another"
			case "profile":
				i.Binding.ProfileID = "another"
			case "backend":
				i.Binding.BackendGeneration = "old-backend"
			case "old operation":
				i.Binding.OperationID = "old-operation"
			case "old turn":
				i.Binding.TurnID = "old-turn"
			case "selection":
				i.Selection.AccountID = "another"
			case "service scope":
				s, err := lifecycle.New(context.Background(), domainjournal.Scope{ProfileID: "profile", BackendGeneration: "another"}, lifecycle.Dependencies{Gate: &sync.Mutex{}, Journal: f.journal, Browser: f.browser, Results: f.results, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
				if err != nil {
					t.Fatal(err)
				}
				f.facade = conversation.New(lifecycle.For(s))
			}
			h, err := f.facade.ContinueRetainedAuthorized(context.Background(), f.history, "conversation", i, retainedGuard)
			if h != nil {
				t.Fatal("crossed lifecycle returned handle")
			}
			expectRetainedFailure(t, err, "chat-conversation", "CHAT_LIFECYCLE_MISMATCH")
			if f.journal.revision != 0 || f.browser.prepares != 0 {
				t.Fatal("crossed lifecycle admitted work")
			}
		})
	}
}

func TestContinueRetainedAuthorizedPreservesKnownHandleOnLateRefusal(t *testing.T) {
	f := newRetainedFixture(t)
	ctx := context.Background()
	f.journal.afterCommit = func() { f.authority.revision++ }
	h, err := f.facade.ContinueRetainedAuthorized(ctx, f.history, "conversation", f.input, retainedGuard)
	if h == nil || f.journal.revision != 1 {
		t.Fatal("lost known admission handle", err)
	}
	expectRetainedFailure(t, err, "chat-conversation", "CHAT_CONVERSATION_UNAVAILABLE")
	f.journal.afterCommit = nil
	inspected := false
	if err := h.WithState(ctx, func(state conversation.State) error {
		inspected = true
		if state.Binding != f.input.Binding || state.HasResult || state.Prepared {
			t.Fatal("partial handle lost original admission")
		}
		return nil
	}); err != nil || !inspected {
		t.Fatal("partial handle unavailable", err)
	}
	// A fresh read lease can select the same predecessor for replay, but it may
	// not replace the original witness held by the already admitted operation.
	// That operation was never queued, so the replay repeats its refusal.
	replay, err := f.facade.ContinueRetainedAuthorized(ctx, f.history, "conversation", f.input, retainedGuard)
	if replay == nil || f.journal.revision != 1 {
		t.Fatal("known replay lost", err)
	}
	expectRetainedFailure(t, err, "chat-conversation", "CHAT_CONVERSATION_UNAVAILABLE")
	if err = h.Send(ctx, 100); err == nil {
		t.Fatal("withdrawn original proof sent")
	}
	if f.browser.prepares != 0 || f.browser.sends != 0 {
		t.Fatal("late refusal caused provider work")
	}
}

func TestContinueRetainedAuthorizedMapsFinalGuardRefusal(t *testing.T) {
	f := newRetainedFixture(t)
	ctx := context.Background()
	calls := 0
	h, err := f.facade.ContinueRetainedAuthorized(ctx, f.history, "conversation", f.input, func(ctx context.Context, c *conversation.SendCurrent) error {
		calls++
		return c.WithCurrent(ctx, func(*conversation.Binding) error { return errors.New("fixture disclosure refused") })
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.facade.PrepareNext(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err = h.Send(ctx, 100); err != nil || calls != 1 || f.browser.sends != 0 {
		t.Fatal("final guard refusal lost", err)
	}
	result, err := h.Result(ctx)
	if err != nil || result.Code != "SEND_NOT_SENT" || result.Outcome != "failed" {
		t.Fatal("known final refusal missing", result, err)
	}
}

func TestContinueRetainedAuthorizedReplayKeepsOriginalWitness(t *testing.T) {
	f := newRetainedFixture(t)
	ctx := context.Background()
	if h, err := f.facade.ContinueRetainedAuthorized(ctx, f.history, "conversation", f.input, retainedGuard); err != nil || h == nil {
		t.Fatal(err)
	}
	f.authority.revision++
	revision := f.journal.revision
	if h, err := f.facade.ContinueRetainedAuthorized(ctx, f.history, "conversation", f.input, retainedGuard); err != nil || h == nil || f.journal.revision != revision {
		t.Fatal("fresh read could not identify exact known replay", err)
	}
	if prepared, err := f.facade.PrepareNext(ctx, 100); err == nil || prepared != nil {
		t.Fatal("replay replaced withdrawn original witness")
	}
	if f.browser.prepares != 0 || f.browser.sends != 0 {
		t.Fatal("withdrawn witness caused browser work")
	}
}

func TestContinueRetainedAuthorizedCannotLoseCurrentCallback(t *testing.T) {
	for _, kind := range []string{"skip", "account-snapshot-only", "refuse", "late-refusal", "late-nil-callback", "late-nil-context", "late-nil-snapshot-context", "valid-snapshot"} {
		t.Run(kind, func(t *testing.T) {
			f := newRetainedFixture(t)
			ctx := context.Background()
			authorize := func(ctx context.Context, current *conversation.SendCurrent) error {
				if kind == "skip" {
					return nil
				}
				if kind == "account-snapshot-only" {
					_, err := current.AccountSnapshot(ctx)
					return err
				}
				if kind == "refuse" {
					return errors.New("fixture authorization refused")
				}
				inspect := func(*conversation.Binding) error { return nil }
				if err := current.WithCurrent(ctx, inspect); err != nil {
					return err
				}
				switch kind {
				case "late-nil-callback":
					_ = current.WithCurrent(ctx, nil)
				case "late-nil-context":
					_ = current.WithCurrent(nil, inspect)
				case "late-nil-snapshot-context":
					_, _ = current.AccountSnapshot(nil)
				case "valid-snapshot":
					_, err := current.AccountSnapshot(ctx)
					return err
				default:
					_ = current.WithCurrent(ctx, func(*conversation.Binding) error { return errors.New("fixture later inspection refused") })
				}
				return nil // Deliberately ignore the later capability refusal.
			}
			h, err := f.facade.ContinueRetainedAuthorized(ctx, f.history, "conversation", f.input, authorize)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.facade.PrepareNext(ctx, 100); err != nil {
				t.Fatal(err)
			}
			if err = h.Send(ctx, 100); err != nil {
				t.Fatal(err)
			}
			if kind == "valid-snapshot" {
				if f.browser.sends != 1 {
					t.Fatal("valid snapshot lost final authorization")
				}
				return
			}
			if f.browser.sends != 0 {
				t.Fatal("facade preserved Send after ignored capability refusal")
			}
			result, err := h.Result(ctx)
			if err != nil || result.Code != "SEND_NOT_SENT" || result.Outcome != "failed" {
				t.Fatal("known refusal missing", result, err)
			}
			revision := f.journal.revision
			if err = h.Send(ctx, 100); err == nil || f.browser.sends != 0 || f.journal.revision != revision {
				t.Fatal("facade retried refused Send", err)
			}
		})
	}
}

func prepareOn(s *lifecycle.Service, ctx context.Context, deadline uint64) (*domainbrowser.Binding, error) {
	r, err := s.PrepareNext(ctx, lifecycle.PrepareNextCommand{DeadlineMillis: deadline})
	if r == nil {
		return nil, err
	}
	return &r.Binding, err
}

func createOn(s *lifecycle.Service, ctx context.Context, input domainconversation.Input) (*lifecycle.Conversation, error) {
	return lifecycle.For(s).Create(ctx, input)
}

// retired returns the original proof only on success.
func retired(s *lifecycle.Service, ctx context.Context) (repo.CleanRetirement, error) {
	out, err := lifecycle.Retire(ctx, s)
	if (out == nil) == (err == nil) {
		panic("retirement result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// The helpers below keep each operation's value shape for the cases and hold the
// operation contract: a refusal has no result, anything else has one.

func captured(s *handoff.Service, ctx context.Context, binding domainhandoff.Binding, id string, origin repo.CleanRetirement) (*domainhandoff.Publication, error) {
	retirement := handoff.NewRetirement(handoff.RetirementDependencies{Gate: &sync.Mutex{}, Owner: s, Binding: binding,
		Freeze: func(context.Context) (repo.CleanRetirement, error) { return origin, nil }})
	out, err := retirement.Prepare(ctx, handoff.PrepareCommand{HandoffID: id})
	if (out == nil) == (err == nil) {
		panic("capture result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	return &out.Publication, nil
}

func acked(s *handoff.Service, ctx context.Context, ack domainhandoff.ACK) ([32]byte, error) {
	out, err := s.Acknowledge(ctx, handoff.AcknowledgeCommand{ACK: ack})
	if (out == nil) == (err == nil) {
		panic("acknowledgement result disagrees with its refusal")
	}
	if err != nil {
		return [32]byte{}, err
	}
	return out.Digest, nil
}

// observed records the terminal as the inspection service does, through the
// handoff owner's recorder.
func observed(store repo.HandoffStore, ctx context.Context, terminal domainhandoff.Terminal) error {
	recorder, err := handoff.Recorder{}.Open(store)
	if err != nil {
		return err
	}
	return recorder.ObserveTerminal(ctx, terminal, func(context.Context) error { return nil })
}

// consumption is what one successful open over the handoff leaves its journal.
type consumption struct {
	repo.CleanRetirement
	scope   domainjournal.Scope
	History *handoff.HistoryOrigin
}

func (c *consumption) Scope() domainjournal.Scope { return c.scope }

func (c *consumption) Create(context.Context) error { panic("a consumption creates no journal") }

func (c *consumption) Succeed(_ context.Context, scope domainjournal.Scope, proof repo.CleanRetirement) error {
	c.scope, c.CleanRetirement = scope, proof
	return nil
}

// consumeOnce opens the successor of the terminated handoff.
func consumeOnce(s *handoff.Service, ctx context.Context, next domainhandoff.Consumption) (*consumption, error) {
	out := &consumption{}
	opened, err := handoff.OpenWith(s, out, func() (string, error) { return next.AttemptID, nil }).Open(ctx,
		handoff.OpenCommand{Mode: domainhandoff.StoreOpen, Binding: next.NextBinding, PreviousHostDrainConfirmed: next.PreviousHostDrainConfirmed})
	if (opened == nil) == (err == nil) {
		panic("consumption result disagrees with its refusal")
	}
	if err != nil {
		return nil, err
	}
	out.History = opened.History
	return out, nil
}

// The retained admission keeps its handle when the queue is full too.
func TestContinueRetainedAuthorizedKeepsTheHandleOfARefusedQueueing(t *testing.T) {
	f := newRetainedFixture(t)
	fillQueue(t, f.facade, f.input)
	h, err := f.facade.ContinueRetainedAuthorized(context.Background(), f.history, "conversation", f.input, retainedGuard)
	assertRefusedQueueing(t, h, err)
}

// A restart keeps no "latest turn" of its own: the journal tells a turn that was
// never queued from a completed one, so the conversation continues from the
// same predecessor.
func TestContinueRetainedAfterASuccessorThatWasNeverQueued(t *testing.T) {
	f := newRetainedFixtureAfter(t, false, func(old *lifecycle.Service, gate *unlockHook, j *retainedJournal, c *lifecycle.Conversation, i domainconversation.Input) {
		lose := func(operation, turnID string) *lifecycle.Conversation {
			t.Helper()
			next := i
			next.Binding.OperationID, next.Binding.TurnID = operation, turnID
			next.Binding.TurnGeneration++
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			// Cancel the call once its admission is published, before the
			// queueing: the turn stays admitted.
			admitted := j.revision + 1
			gate.released = func() {
				if j.revision == admitted {
					cancel()
				}
			}
			out, err := lifecycle.For(old).Follow(ctx, c, next)
			gate.released = nil
			if out == nil || err != lifecycle.Code("CHAT_LIFECYCLE_CANCELLED") || j.revision != admitted {
				t.Fatal("the Follow was not left unqueued", out, err)
			}
			return out
		}
		// Retirement cancels both unqueued turns. The lifecycle tests also
		// cover one that had already been cancelled before replacement.
		first := lose("lost-operation", "lost-turn")
		if first.AdmissionOwner().Binding().OperationID != "lost-operation" {
			t.Fatal("wrong original admission")
		}
		lose("again-operation", "again-turn")
	})
	h, err := f.facade.ContinueRetainedAuthorized(context.Background(), f.history, "conversation", f.input, retainedGuard)
	if err != nil || h == nil {
		t.Fatal("the predecessor was lost after the restart", err)
	}
	if _, err := f.facade.PrepareNext(context.Background(), 100); err != nil || f.browser.target.PreviousUserTurnID != "user" || f.browser.target.PreviousReplyID != "reply" {
		t.Fatal("continued from another turn", f.browser.target, err)
	}
}
