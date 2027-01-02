//go:build darwin || linux

package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// The owner's consent is a settings document written before the first start: one
// folder, read only. The window lists that folder by the publication it was
// given, with no Chat or Task admission, and no longer once it is withdrawn.
func TestNativeCLIComputerPublicationAdmissionAndRead(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	fx.write(t, "workspace/note.md", "Real native Go ingress, synthetic owner consent.\n")
	device, inode := identity(t, fx.workspace)
	const workspaceID = "00000000-0000-4000-8000-000000000002"
	first, err := document.Default(computerID)
	must(t, err)
	consented, err := document.Decode(fmt.Appendf(nil, `{"workspaceId":%q,"root":%q,"label":"Fixture","access":"read","excludedPaths":[],"rootIdentity":{"device":"%d","inode":"%d"}}`, workspaceID, fx.workspace, device, inode))
	must(t, err)
	fx.write(t, "state/config.json", string(document.Compact(first.With("computer.workspaces", []any{consented}))))

	e := fx.start(t)
	state, _ := e.publish("publish-1")
	if state.Served != "granted" || state.Publication == nil {
		t.Fatalf("published: %+v", state)
	}
	published := *state.Publication
	// The retained journals are read independently before and after the listing.
	journals := map[string][]byte{}
	for _, relative := range []string{"computer/computer-access.json", "chat/chat-lifecycle.json"} {
		journals[relative], err = os.ReadFile(filepath.Join(fx.profile, relative))
		must(t, err)
	}
	asked := wire.ComputerSettingsListRequest{
		Publication:  published,
		WorkspaceId:  workspaceID,
		RelativePath: ".",
	}
	listed := data[wire.ComputerSettingsListResponse](t, "ComputerSettingsListResponse", e.ok("computer.settings.list", asked, ""))
	if listed.Publication != published || listed.Root.Path != fx.workspace || listed.Root.Device != fmt.Sprint(device) ||
		listed.Root.Inode != fmt.Sprint(inode) || string(listed.Entries) != `["note.md"]` || listed.Truncated {
		t.Fatalf("listed: %+v", listed)
	}
	for relative, before := range journals {
		if after, err := os.ReadFile(filepath.Join(fx.profile, relative)); err != nil || !bytes.Equal(before, after) {
			t.Fatalf("the listing changed %s: %v", relative, err)
		}
	}
	// An empty selection is published in the place of the folder.
	e.ok("computer.desktop.facts", wire.ComputerDesktopFactsRequest{
		Counter: "1",
		Fresh:   true,
	}, "facts-1")
	removed := e.authority("remove-1", wire.ComputerAuthorityChange{Command: fmt.Sprintf(`{"kind":"computer.remove-workspace","workspaceId":%q}`, workspaceID),
		Change: &wire.SettingsDocumentChange{
			Kind:  "remove",
			Now:   time.Now().UTC().Format("2006-01-02T15:04:05.000Z"),
			Input: fmt.Sprintf(`{"workspaceId":%q}`, workspaceID),
		}})
	if removed.State.Publication == nil || *removed.State.Publication == published {
		t.Fatalf("removed: %+v", removed)
	}
	if got := e.call("computer.settings.list", asked, ""); got.Status == "ok" {
		t.Fatal("a withdrawn publication listed the folder")
	}
}

// follows creates one turn of this conversation; after names the turn it follows.
func (p *page) follows(operation string, after *string) wire.ChatHandle {
	t := p.e.t
	t.Helper()
	selection := wire.BrowserSelection{
		Provider:  "farol",
		Alias:     "chatgpt",
		AccountId: "controlled-account",
		ModelId:   "controlled-model",
		Effort:    "low",
		Mode:      "standard",
	}
	return data[wire.ChatHandle](t, "ChatHandle", p.e.ok("chat.conversation.create", wire.ChatCreate{
		PreviousHandle: after,
		Required: wire.BrowserRequiredControls{
			Model:  true,
			Effort: true,
			Mode:   true,
		},
		SessionId: "session",
		Prompt:    "Prompt of " + operation,
		Selection: selection,
		Resolution: wire.BrowserResolution{
			RequestedAlias:    "chatgpt",
			RequestedExecutor: "browser",
			RequestedEffort:   "low",
			RequestedMode:     "standard",
			ConfigSHA256:      buildID,
			TranslationId:     "configured",
			Resolved:          selection,
		},
	}, operation))
}

// dispatches sends a turn and serves its page, which answers the Send with
// status. It returns the engine's answer and the page as it was prepared.
func (p *page) dispatches(turn wire.ChatHandle, operation, status string) (wire.Outcome, wire.BrowserBinding) {
	t := p.e.t
	t.Helper()
	asked := p.dispatch(turn.HandleId, operation)
	var binding wire.BrowserBinding
	serve(p, "prepare", func(asked wire.BrowserPrepare) any {
		if asked.Lease.Identity.OperationId != turn.Binding.OperationId {
			t.Fatalf("the page is prepared for %s", asked.Lease.Identity.OperationId)
		}
		binding = wire.BrowserBinding{
			ProviderState:      "bound",
			Lease:              asked.Lease,
			ViewId:             "controlled-view",
			ViewGeneration:     asked.Lease.SlotGeneration,
			DocumentGeneration: asked.Lease.SlotGeneration,
			ConversationId:     conversation,
		}
		switch {
		case asked.Target.Mode == "new-saved":
			binding.ProviderState, binding.ConversationId = "home", ""
		case asked.Target.Mode == "owned-saved" && asked.Target.ConversationId != conversation:
			t.Fatalf("the follow-up went to %q", asked.Target.ConversationId)
		}
		return wire.BrowserPrepared{
			Saved:     binding.ProviderState == "bound",
			Readiness: "ready",
			Binding:   binding,
		}
	})
	p.verifies()
	serve(p, "send", func(asked wire.BrowserSend) any {
		return wire.BrowserSent{
			Binding:        asked.Binding,
			VerificationId: asked.Verification.EvidenceId,
			Status:         status,
		}
	})
	return p.e.outcome(asked), binding
}

// The answer is streamed before the turn is complete, and a follow-up goes to
// the same conversation with one Send of its own.
func TestNativeCLIChatStreamsBeforeCompletionAndFollowsSameConversation(t *testing.T) {
	t.Parallel()
	e := newFixture(t).start(t)
	p := &page{e: e}
	first := p.follows("create-first", nil)
	sent := func(outcome wire.Outcome) {
		t.Helper()
		if outcome.Status != "ok" {
			t.Fatalf("dispatch: %+v", outcome)
		}
	}
	outcome, prepared := p.dispatches(first, "send-first", "submitted")
	sent(outcome)
	if got := e.call("chat.conversation.observe", wire.ChatAction{
		HandleId:       first.HandleId,
		DeadlineMillis: "0",
	}, "observe-expired"); got.Status != "refused" {
		t.Fatalf("an observation past its deadline: %s", got.Status)
	}
	p.observe(first.HandleId, "accepted")
	p.observe(first.HandleId, "answer-delta")
	frames := data[wire.ChatFrames](t, "ChatFrames", e.ok("chat.conversation.events", wire.ChatEventsRequest{
		HandleId:      first.HandleId,
		AfterSequence: "0",
	}, ""))
	streamed := false
	for _, frame := range frames.Frames {
		if frame.Kind == "response.completed" {
			t.Fatal("the turn is complete before its end was read")
		}
		streamed = streamed || frame.Kind == "response.output_text.delta" && bytes.Contains(frame.Data, []byte(answered))
	}
	if !streamed {
		t.Fatal("no text was streamed before the end")
	}
	for _, frame := range frames.Frames {
		e.ok("chat.conversation.frame.ack", wire.ChatFrameAck{
			HandleId: first.HandleId,
			Sequence: frame.Sequence,
		}, "frame-"+frame.Sequence)
	}
	p.observe(first.HandleId, "completed")
	result := data[wire.ChatResult](t, "ChatResult", e.ok("chat.conversation.result", wire.ChatHandleRequest{HandleId: first.HandleId}, ""))
	if !result.Complete || result.Acknowledged || result.Text != answered {
		t.Fatalf("result: %+v", result)
	}
	if result.Evidence.ObservationSource != "field-facts" || result.Evidence.Observed == nil {
		t.Fatalf("evidence: %+v", result.Evidence)
	}
	e.ok("chat.conversation.result.ack", wire.ChatResultAck{
		HandleId: first.HandleId,
		ResultId: result.ResultId,
	}, "result-ack")
	p.observe(first.HandleId, "quiescent")

	second := p.follows("create-second", &first.HandleId)
	if second.Binding.TaskId != first.Binding.TaskId || second.Binding.TurnId == first.Binding.TurnId || second.Binding.TurnGeneration != "2" {
		t.Fatalf("the follow-up: %+v after %+v", second.Binding, first.Binding)
	}
	outcome, again := p.dispatches(second, "send-second", "submitted")
	sent(outcome)
	if prepared.ProviderState != "home" || prepared.ConversationId != "" || again.ProviderState != "bound" ||
		again.ConversationId != result.ConversationId || result.ConversationId != conversation {
		t.Fatalf("the conversation changed: %+v, %q, %+v", prepared, result.ConversationId, again)
	}
	e.ok("chat.conversation.result", wire.ChatHandleRequest{HandleId: first.HandleId}, "")
	p.idle()
	if p.sends != 2 {
		t.Fatalf("%d sends of two turns", p.sends)
	}
}

// A Send whose acceptance is not known is not made again: another
// progress answers, byte for byte, what the first did, which says that the step was
// taken and not that the Send was accepted.
func TestNativeCLIChatUnknownAcceptanceCannotSendAgain(t *testing.T) {
	t.Parallel()
	e := newFixture(t).start(t)
	p := &page{e: e}
	turn := p.follows("create", nil)
	first, _ := p.dispatches(turn, "send", "unknown")
	again := e.call("chat.conversation.observe", action(turn.HandleId), "send-again")
	if first.Status != "ok" || again.Status != "ok" || !bytes.Equal(first.Data, again.Data) {
		t.Fatalf("a repeat answered otherwise: %+v, %+v", first, again)
	}
	if got := data[wire.ChatState](t, "ChatState", e.ok("chat.conversation.state", wire.ChatHandleRequest{HandleId: turn.HandleId}, "")); got.Phase != "unknown" {
		t.Fatalf("state: %s", got.Phase)
	}
	p.idle()
	if p.sends != 1 {
		t.Fatalf("%d sends", p.sends)
	}
}

// The handshake echoes the build identity on its own; only a stored record shows
// which identity the composition ran under.
func TestCLIServeRecordsTheRunningBuildInItsRetirement(t *testing.T) {
	t.Parallel()
	fx := newFixture(t)
	e := fx.start(t)
	// The Task half of the registry is serve's to add.
	e.ok("task.models.describe", wire.TaskModelCatalogueRequest{
		Revision:  "7",
		Harness:   "codex",
		Config:    json.RawMessage(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`),
		Catalogue: json.RawMessage(`{"status":"unavailable","code":"fixture"}`),
	}, "")
	e.ok("core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-build"}, "prepare-build")
	record, err := os.ReadFile(filepath.Join(fx.profile, "chat", "chat-handoff-0001.attempt"))
	if err != nil || !bytes.Contains(record, []byte(`"`+buildID+`"`)) {
		t.Fatalf("the retirement does not name the running build: %v", err)
	}
}
