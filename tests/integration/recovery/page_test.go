//go:build darwin || linux

package recovery_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/legrch/farol/boot"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/role"
	"github.com/legrch/farol/transport/desktop"
	"golang.org/x/sys/unix"
)

const providerConversation = "controlled-provider-conversation"

func soon(within time.Duration) string {
	return strconv.FormatInt(time.Now().Add(within).UnixMilli(), 10)
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// approve makes the owner's approval of folder for edits and names the folder.
// The answer of the picker is the fixture; the settings file, the publication
// and the access store are the core's own.
func approve(t *testing.T, runtime *role.Runtime, folder string) string {
	t.Helper()
	held := true
	facts := role.Data[wire.ComputerDesktopFactsResponse](t, runtime.Call(t, "computer.desktop.facts", "facts-1",
		wire.ComputerDesktopFactsRequest{Counter: "1", Fence: &wire.ComputerDesktopFence{Status: "kept", Held: &held}}))
	if !facts.Applied {
		t.Fatal("the facts were not taken")
	}
	var stat unix.Stat_t
	if err := unix.Lstat(folder, &stat); err != nil {
		t.Fatal(err)
	}
	access, label := "write", "Project"
	made := role.Data[wire.ComputerAuthorityChanged](t, runtime.Call(t, "computer.authority.change", "approve", wire.ComputerAuthorityChange{
		Command: `{"kind":"computer.add-workspace"}`, Add: &wire.ComputerAuthorityAdd{Access: &access,
			Picked: &wire.FolderPicked{Answer: "chosen", Root: &folder, Label: &label, Identity: &wire.FolderRootIdentity{
				Device: strconv.FormatUint(uint64(stat.Dev), 10), Inode: strconv.FormatUint(stat.Ino, 10)}}}}))
	if made.Status != "done" || made.WorkspaceId == nil || made.State.Served != "granted" || made.State.Publication == nil {
		t.Fatalf("the approval was not published: %s %s %s", made.Status, text(made.Code), made.State.Served)
	}
	return *made.WorkspaceId
}

// edit replaces before by after in one file of the approved folder and confirms
// the result, as the window's own edit does. It answers the operation's name.
func edit(t *testing.T, runtime *role.Runtime, workspaceID, path, before, after string) string {
	t.Helper()
	checked := role.Data[wire.ComputerAuthorityChanged](t, runtime.Call(t, "computer.authority.change", "verify", wire.ComputerAuthorityChange{
		Command: `{"kind":"computer.verify-workspace","workspaceId":"` + workspaceID + `"}`, Verify: &wire.ComputerAuthorityVerify{WorkspaceId: workspaceID}}))
	if checked.Status != "done" {
		t.Fatal("verify", checked.Status, text(checked.Code))
	}
	asked := role.Data[wire.FolderPreviewAnswer](t, runtime.Call(t, "computer.folder.prepare", "prepare", wire.FolderPrepareRequest{WorkspaceId: workspaceID}))
	if asked.Status != "done" {
		t.Fatal("prepare", asked.Status, text(asked.Code))
	}
	shown := role.Data[wire.FolderPreviewAnswer](t, runtime.Call(t, "computer.folder.preview", "preview",
		wire.FolderPreviewRequest{WorkspaceId: workspaceID, Answer: "chosen", Path: &path}))
	if shown.Preview == nil {
		t.Fatal("preview", shown.Status, text(shown.Code))
	}
	operation := shown.Preview.OperationId
	applied := role.Data[wire.FolderMutationAnswer](t, runtime.Call(t, "computer.folder.apply", "apply",
		wire.FolderApplyRequest{OperationId: operation, OldText: before, NewText: after, DeadlineMillis: soon(10 * time.Second)}))
	if applied.Status != "done" || applied.Mutation == nil || applied.Mutation.OperationId != operation || applied.Mutation.Replacements != 1 {
		t.Fatal("apply", applied.Status, text(applied.Code))
	}
	known := role.Data[wire.FolderAnswer](t, runtime.Call(t, "computer.folder.acknowledge", "acknowledge",
		wire.FolderResultRequest{OperationId: operation, DeadlineMillis: soon(10 * time.Second)}))
	if known.Status != "done" {
		t.Fatal("acknowledge", known.Status, text(known.Code))
	}
	return operation
}

// page is the provider page that the test plays for the desktop.
type page struct {
	t       *testing.T
	runtime *role.Runtime
	sends   int
}

type answered struct {
	outcome *desktop.Outcome
	err     error
}

// during sends one request and serves the page while it runs, one command for
// each kind.
func (p *page) during(method, operation string, body any, kinds ...string) *desktop.Outcome {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan answered, 1)
	go func() {
		outcome, err := p.runtime.Ask(ctx, method, operation, body)
		done <- answered{outcome, err}
	}()
	for _, kind := range kinds {
		p.serve(kind)
	}
	got := <-done
	if got.err != nil || got.outcome == nil || got.outcome.Status != "ok" {
		p.t.Fatalf("%s %s: %+v %v", method, operation, got.outcome, got.err)
	}
	return got.outcome
}

func (p *page) serve(kind string) {
	p.t.Helper()
	command := role.Data[wire.BrowserNextResult](p.t, p.runtime.Call(p.t, "chat.browser.next", "", wire.BrowserNext{DeadlineMillis: soon(5 * time.Second)})).Command
	if command == nil {
		p.t.Fatal("no command for", kind)
	}
	var reply any
	switch command.Kind {
	case "prepare":
		asked := body[wire.BrowserPrepare](p.t, command)
		binding := wire.BrowserBinding{ProviderState: "home", Lease: asked.Lease, ViewId: "controlled-view",
			ViewGeneration: asked.Lease.SlotGeneration, DocumentGeneration: asked.Lease.SlotGeneration}
		if asked.Target.Mode == "owned-saved" {
			if asked.Target.ConversationId != providerConversation {
				p.t.Fatal("the follow-up changed the conversation")
			}
			binding.ProviderState, binding.ConversationId = "bound", providerConversation
		}
		reply = wire.BrowserPrepared{Saved: binding.ProviderState == "bound", Readiness: "ready", Binding: binding}
	case "verify-send":
		asked := body[wire.BrowserVerifySend](p.t, command)
		reply = wire.BrowserVerified{Verification: wire.BrowserVerification{Binding: asked.Binding, Pinned: asked.Requested, Required: asked.Required,
			Observed: controls(asked.Requested), PreviousUserTurnId: asked.PreviousUserTurnId, PreviousReplyId: asked.PreviousReplyId,
			IntentDigest: asked.IntentDigest, EvidenceId: "proof-" + asked.Binding.Lease.Identity.OperationId}}
	case "send":
		asked := body[wire.BrowserSend](p.t, command)
		p.sends++
		reply = wire.BrowserSent{Binding: asked.Binding, VerificationId: asked.Verification.EvidenceId, Status: "submitted"}
	case "observe":
		asked := body[wire.BrowserObserve](p.t, command)
		sequence, err := strconv.ParseUint(asked.AfterSequence, 10, 64)
		if err != nil {
			p.t.Fatal(err)
		}
		turn := asked.Binding.Lease.Identity.TurnId
		fact := wire.BrowserObservation{Binding: asked.Binding, Sequence: strconv.FormatUint(sequence+1, 10), ObservedAtMillis: soon(0), Kind: kind,
			UserTurnId: "user-" + turn, ReplyId: "reply-" + turn}
		if kind == "accepted" && asked.Binding.ProviderState == "home" {
			fact.ProviderConversationId = providerConversation
		}
		if kind == "answer-delta" {
			fact.Text, fact.SegmentId = "A synthetic answer.", "segment-1"
		}
		reply = wire.BrowserObserved{Events: []wire.BrowserObservation{fact}}
	}
	switch kind {
	case "accepted", "answer-delta", "completed", "quiescent":
		kind = "observe"
	}
	if command.Kind != kind {
		p.t.Fatalf("the core asked the page to %s, expected %s", command.Kind, kind)
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		p.t.Fatal(err)
	}
	if got := p.runtime.Call(p.t, "chat.browser.reply", command.CommandId, wire.BrowserReply{CommandId: command.CommandId, Kind: command.Kind, Body: raw}); got.Status != "ok" {
		p.t.Fatalf("the reply to %s was refused: %+v", command.Kind, got)
	}
}

func body[T any](t *testing.T, command *wire.BrowserCommand) (out T) {
	t.Helper()
	if err := json.Unmarshal(command.Body, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// controls are the facts the page shows for a selection.
func controls(selection wire.BrowserSelection) wire.BrowserSelectionFacts {
	fact := func(value string) wire.BrowserControlFact {
		if value == "" {
			return wire.BrowserControlFact{Source: "unknown"}
		}
		return wire.BrowserControlFact{Source: "public-control", Value: value, Literal: value}
	}
	return wire.BrowserSelectionFacts{Model: fact(selection.ModelId), Effort: fact(selection.Effort), Mode: fact(selection.Mode),
		Connector: fact(selection.ConnectorId), ObservedAtMillis: soon(0)}
}

// turn is one complete chat turn: its one Send, the answer, the acknowledged
// result and the quiet page after it. previous names the turn it follows.
func (p *page) turn(operation string, previous *string) string {
	t := p.t
	t.Helper()
	selection := wire.BrowserSelection{Provider: "farol", Alias: "chatgpt", AccountId: "controlled-account", ModelId: "controlled-model", Effort: "low", Mode: "standard"}
	created := role.Data[wire.ChatHandle](t, p.runtime.Call(t, "chat.conversation.create", operation, wire.ChatCreate{PreviousHandle: previous,
		Required: wire.BrowserRequiredControls{Model: true}, SessionId: "session", Prompt: "Synthetic preservation qualification", Selection: selection,
		Resolution: wire.BrowserResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard",
			ConfigSHA256: boot.BuildID, TranslationId: "configured", Resolved: selection}}))
	handle := created.HandleId
	if !role.Data[wire.ChatDispatched](t, p.during("chat.conversation.dispatch", operation+"-send", wire.ChatDispatch{HandleId: handle}, "prepare", "verify-send", "send")).Sent {
		t.Fatal("the message was not sent")
	}
	observe := func(kind string) {
		t.Helper()
		p.during("chat.conversation.observe", operation+"-"+kind, wire.ChatAction{HandleId: handle, DeadlineMillis: soon(5 * time.Second)}, kind)
	}
	for _, kind := range []string{"accepted", "answer-delta", "completed"} {
		observe(kind)
	}
	result := role.Data[wire.ChatResult](t, p.runtime.Call(t, "chat.conversation.result", "", wire.ChatHandleRequest{HandleId: handle}))
	if !result.Complete {
		t.Fatalf("missing original result: %+v", result)
	}
	if got := p.runtime.Call(t, "chat.conversation.result.ack", operation+"-ack", wire.ChatResultAck{HandleId: handle, ResultId: result.ResultId}); got.Status != "ok" {
		t.Fatalf("result acknowledgement: %+v", got)
	}
	observe("quiescent")
	return handle
}

// workspaceBelow is a folder with one file, outside the profile.
func workspaceBelow(t *testing.T, base, content string) (folder, file string) {
	t.Helper()
	folder = filepath.Join(base, "workspace")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	file = filepath.Join(folder, "note.md")
	if err := os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return folder, file
}
