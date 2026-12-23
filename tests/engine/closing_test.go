//go:build darwin || linux

// The desktop closes its pipe while a chat turn waits for the page. No answer of
// the page can come any more: the engine does not wait out its deadline, writes
// what it still has to and leaves.
package engine

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// closingBound is what the engine has from the end of the pipe to its own end.
// The desktop kills a closing core after a second.
const closingBound = time.Second

func TestAPipeClosedWhileAChatTurnWaitsForThePageEndsTheEngineAtOnce(t *testing.T) {
	t.Parallel()
	for name, moment := range map[string]struct {
		asked string // what the page was last asked and did not answer
		sends int
		// written: the journal holds how the turn ended.
		written bool
	}{
		"to prepare it":       {asked: "prepare"},
		"to verify the Send":  {asked: "verify-send"},
		"with the Send asked": {asked: "send", sends: 1, written: true},
		"to read the answer":  {asked: "observe", sends: 1, written: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fx := newFixture(t)
			e := fx.start(t)
			p := &page{e: e}
			turn := p.waitsAt(moment.asked)

			// The desktop's Quit: the turn under way is not told as retired.
			handoff := "handoff-" + e.context.BackendGeneration
			if got := e.call("core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: handoff}, "retire-"+handoff); got.Status == "ok" {
				t.Fatalf("an engine with a turn under way is told as retired: %s", got.Data)
			}
			e.ended = true
			began := time.Now()
			must(t, e.input.Close())
			select {
			case <-e.exited:
			case <-time.After(answerBound):
				t.Fatal("the engine did not leave")
			}
			took := time.Since(began)
			t.Logf("the engine left %s after its pipe closed with %v", took, e.exit)
			if e.exit != nil {
				t.Errorf("the engine ended with %v: %s", e.exit, e.stderr)
			}
			if took > closingBound {
				t.Errorf("the engine left after %s", took)
			}
			// A Send that was asked has an unknown outcome, and it is written
			// before the engine leaves. Before the Send nothing ended.
			if got := fx.journals(t, `"send-settled"`); got != moment.written {
				t.Errorf("the end of the Send is written: %t", got)
			}
			if fx.journals(t, `"SEND_NOT_SENT"`) || fx.journals(t, `"PROVIDER_COMPLETED"`) {
				t.Error("a turn with no answer is written as ended")
			}

			next := &page{e: fx.start(t)}
			next.forgets(turn.HandleId, "send-after-close")
			history := data[wire.ChatHistoryPage](t, "ChatHistoryPage", next.e.ok("chat.history.list", wire.ChatHistoryListRequest{}, ""))
			if len(history.Entries) != 0 {
				t.Fatalf("an answer is kept of a turn that had none: %+v", history)
			}
			if p.sends != moment.sends || next.sends != 0 {
				t.Fatalf("%d sends of the first run, %d of the next", p.sends, next.sends)
			}
			next.e.end(t)
		})
	}
}

// waitsAt dispatches a new turn and answers the page up to the given command,
// which it takes and leaves unanswered.
func (p *page) waitsAt(kind string) wire.ChatHandle {
	t := p.e.t
	t.Helper()
	if kind == "observe" {
		created := p.turn("submitted")
		p.e.start("chat.conversation.observe", action(created.HandleId), "observe")
		p.takes(kind)
		return created
	}
	selection := wire.BrowserSelection{Provider: "farol", Alias: "chatgpt", AccountId: "controlled-account", ModelId: "controlled-model", Effort: "low", Mode: "standard"}
	created := data[wire.ChatHandle](t, "ChatHandle", p.e.ok("chat.conversation.create", wire.ChatCreate{
		Required: wire.BrowserRequiredControls{Model: true, Effort: true, Mode: true}, SessionId: "session", Prompt: "What does the status file say?", Selection: selection,
		Resolution: wire.BrowserResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard",
			ConfigSHA256: buildID, TranslationId: "configured", Resolved: selection}}, "create"))
	p.dispatch(created.HandleId, "send")
	if kind != "prepare" {
		serve(p, "prepare", func(asked wire.BrowserPrepare) any {
			return wire.BrowserPrepared{Readiness: "ready", Binding: wire.BrowserBinding{ProviderState: "home", Lease: asked.Lease,
				ViewId: "controlled-view", ViewGeneration: asked.Lease.SlotGeneration, DocumentGeneration: asked.Lease.SlotGeneration}}
		})
	}
	if kind == "send" {
		serve(p, "verify-send", func(asked wire.BrowserVerifySend) any {
			return wire.BrowserVerified{Verification: wire.BrowserVerification{Binding: asked.Binding, Pinned: asked.Requested, Required: asked.Required,
				Observed: controls(asked.Requested), PreviousUserTurnId: asked.PreviousUserTurnId, PreviousReplyId: asked.PreviousReplyId,
				IntentDigest: asked.IntentDigest, EvidenceId: "proof-" + asked.Binding.Lease.Identity.OperationId}}
		})
	}
	p.takes(kind)
	return created
}

// takes is the command the page receives and never answers.
func (p *page) takes(kind string) {
	p.e.t.Helper()
	if command := p.command(5 * time.Second); command == nil || command.Kind != kind {
		p.e.t.Fatalf("the engine did not ask the page to %s: %+v", kind, command)
	}
}

// journals says whether a file of the profile's Chat stores holds text.
func (fx *fixture) journals(t *testing.T, text string) bool {
	t.Helper()
	found := false
	must(t, filepath.WalkDir(filepath.Join(fx.profile, "chat"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return err
		}
		content, err := os.ReadFile(path)
		found = found || bytes.Contains(content, []byte(text))
		return err
	}))
	return found
}
