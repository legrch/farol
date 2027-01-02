//go:build darwin || linux

package chat_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/tests/support/readintent"
	"github.com/legrch/farol/tests/support/role"
	"github.com/legrch/farol/tests/support/taskfixture"
)

const (
	readOnlyTask   = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"
	readOnlyFolder = "00000000-0000-4000-8000-000000000004"
)

// reader is the desktop's side of one composed runtime over its pipe: it asks,
// and answers as the ChatGPT page what the runtime asks of the browser.
type reader struct {
	t       *testing.T
	pipe    *taskfixture.TaskWireTestPeer
	runtime *role.Runtime
	launch  role.Launch
	at      wire.ComputerAuthorityPublication
	replies chan wire.Response
	early   map[string]wire.Response
	// What the page was asked for, by kind, and the operations of its sends.
	asked map[string]int
	sends []string
	// The text of the last send.
	prompt string
	// The poll for a command that the last drive left out.
	poll string
	// The test leaves a journal that the runtime cannot settle at its close.
	unsettled bool
}

// newReader starts a runtime over a saved document that approves reading one
// folder with note.md in it, and publishes that approval.
func newReader(t *testing.T) *reader {
	t.Helper()
	launch := role.Stateful(t, role.Mutable(t, role.First(t)))
	folder := filepath.Join(role.Directory(t), "work")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "note.md"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	var stat syscall.Stat_t
	if err := syscall.Lstat(folder, &stat); err != nil {
		t.Fatal(err)
	}
	saveReadable(t, launch, folder, strconv.FormatUint(uint64(stat.Dev), 10), strconv.FormatUint(stat.Ino, 10))
	runtime, err := role.Open(context.Background(), launch, role.Generation)
	if err != nil {
		t.Fatal(err)
	}
	var r *reader
	t.Cleanup(func() {
		// A journal that could not be written stays unsettled.
		if err := runtime.Close(); err != nil && (r == nil || !r.unsettled) {
			t.Error(err)
		}
	})
	peer := wire.Context{
		ProfileId:         launch.Profile.ProfileID,
		BackendGeneration: role.Generation,
	}
	pipe := taskfixture.TaskWireTestConnectMethods(t, runtime.Methods(), peer)
	r = &reader{
		t:       t,
		pipe:    pipe,
		runtime: runtime,
		launch:  launch,
		replies: make(chan wire.Response, 16),
		early:   map[string]wire.Response{},
		asked:   map[string]int{},
	}
	r.publish("publish")
	go func() {
		defer close(r.replies)
		for {
			raw, err := ipc.ReadFrame(pipe.Out)
			if err != nil {
				return
			}
			var response wire.Response
			if json.Unmarshal(raw, &response) != nil {
				return
			}
			r.replies <- response
		}
	}()
	return r
}

// publish publishes the saved approval, over the runtime and not its pipe.
func (r *reader) publish(operation string) {
	r.t.Helper()
	published := role.Data[wire.SettingsDocumentAnswer](r.t, r.runtime.Call(r.t, "computer.settings.document.publish", operation, wire.Empty{}))
	if published.Status != "done" || published.State.Publication == nil {
		r.t.Fatalf("published: %+v", published)
	}
	r.at = *published.State.Publication
}

// saveReadable saves the settings document of a verified folder.
func saveReadable(t *testing.T, launch role.Launch, root, device, inode string) {
	t.Helper()
	first, err := document.Default(launch.ComputerID)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(value any) any {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := document.Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		return decoded
	}
	build, identity := strings.Repeat("c", 64), map[string]any{
		"device": device,
		"inode":  inode,
	}
	saved, err := document.Parse(first.With("computer.workspaces", []any{decode(map[string]any{
		"workspaceId":   readOnlyFolder,
		"root":          root,
		"label":         "Work",
		"access":        "read",
		"excludedPaths": []any{},
		"rootIdentity":  identity,
		"accessCheck": map[string]any{
			"buildId":            build,
			"computerGeneration": 1,
			"verifiedAt":         "2026-10-04T09:00:00.000Z",
			"rootIdentity":       identity,
		},
	})}).With("setup.computer.configured", true).With("setup.computer.reachable", "reachable").With("setup.computer.verified", decode(map[string]any{
		"profile":           "readonly-computer/1",
		"configRevision":    1,
		"workspaceId":       readOnlyFolder,
		"runtimeGeneration": "r",
		"buildId":           build,
		"protocol":          "p",
		"verifiedAt":        "2026-10-04T09:00:00.000Z",
	})))
	if err != nil {
		t.Fatal(err)
	}
	files, err := settingsrepo.Open(launch.StateDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.SaveDocument(repoport.SaveDocumentParams{
		Document: saved,
		Fence:    repoport.DocumentFence{},
	}); err != nil {
		t.Fatal(err)
	}
}

func (r *reader) send(method, operation string, body any) string {
	r.t.Helper()
	id, at := r.pipe.NextID(), r.pipe.Scope
	raw, err := json.Marshal(body)
	if err != nil {
		r.t.Fatal(err)
	}
	frame, err := json.Marshal(wire.Request{
		Jsonrpc: "2.0",
		Id:      id,
		Method:  method,
		Params: wire.Call{
			Context:     &at,
			OperationId: taskfixture.TaskWireOptional(operation),
			Body:        raw,
		},
	})
	if err != nil {
		r.t.Fatal(err)
	}
	if err := ipc.WriteFrame(r.pipe.In, frame); err != nil {
		r.t.Fatal("write", err)
	}
	return id
}

// first is the one of ids that was replied to first.
func (r *reader) first(ids ...string) string {
	r.t.Helper()
	for {
		for _, id := range ids {
			if _, found := r.early[id]; found {
				return id
			}
		}
		select {
		case response, open := <-r.replies:
			if !open || response.Id == nil {
				r.t.Fatal("pipe ended")
			}
			r.early[*response.Id] = response
		case <-time.After(4 * time.Second):
			r.t.Fatal("no reply", ids)
		}
	}
}

func (r *reader) answered(id string) wire.Outcome {
	r.t.Helper()
	response := r.early[r.first(id)]
	if response.Result == nil {
		r.t.Fatalf("request failed: %+v", response.Error)
	}
	return *response.Result
}

func (r *reader) await(id string) wire.Outcome {
	r.t.Helper()
	outcome := r.answered(id)
	if outcome.Status != "ok" {
		code := ""
		if outcome.Code != nil {
			code = *outcome.Code
		}
		r.t.Fatal("request failed: ", outcome.Status, " ", code)
	}
	return outcome
}

func (r *reader) decode(raw []byte, into any) {
	r.t.Helper()
	if err := json.Unmarshal(raw, into); err != nil {
		r.t.Fatal(err)
	}
}

func soon(wait time.Duration) string {
	return envelope.Decimal(uint64(time.Now().Add(wait).UnixMilli()))
}

// next asks for a command for the page.
func (r *reader) next() string {
	return r.send("chat.browser.next", "", wire.BrowserNext{DeadlineMillis: soon(4 * time.Second)})
}

// command is the command that asked got.
func (r *reader) command(asked string) *wire.BrowserCommand {
	r.t.Helper()
	var got wire.BrowserNextResult
	r.decode(r.await(asked).Data, &got)
	if got.Command == nil {
		r.t.Fatal("no browser command")
	}
	return got.Command
}

// idle requires that the page is asked nothing.
func (r *reader) idle() {
	r.t.Helper()
	var got wire.BrowserNextResult
	r.decode(r.await(r.send("chat.browser.next", "", wire.BrowserNext{DeadlineMillis: soon(20 * time.Millisecond)})).Data, &got)
	if got.Command != nil {
		r.t.Fatal("the page was asked", got.Command.Kind)
	}
}

func account() wire.BrowserAccountObservation {
	seen := readintent.Account(intent.Receipt{}).Observation
	seen.ObservedAtMillis, seen.ExpiresAtMillis = envelope.Decimal(uint64(time.Now().UnixMilli())), soon(30*time.Second)
	return seen
}

// answer replies to a command as a page that does what it is asked.
func (r *reader) answer(command *wire.BrowserCommand) string {
	r.t.Helper()
	fact := func(value string) wire.BrowserControlFact {
		return wire.BrowserControlFact{
			Source:  "public-control",
			Value:   value,
			Literal: value,
		}
	}
	r.asked[command.Kind]++
	var answered any
	switch command.Kind {
	case "prepare":
		var asked wire.BrowserPrepare
		r.decode(command.Body, &asked)
		answered = wire.BrowserPrepared{
			Readiness: "ready",
			Binding: wire.BrowserBinding{
				ProviderState:      "home",
				Lease:              asked.Lease,
				ViewId:             "view-" + asked.Lease.Identity.OperationId,
				ViewGeneration:     asked.Lease.SlotGeneration,
				DocumentGeneration: asked.Lease.SlotGeneration,
			},
		}
	case "verify-send":
		var check wire.BrowserVerifySend
		r.decode(command.Body, &check)
		verified := wire.BrowserVerification{
			Binding:  check.Binding,
			Pinned:   check.Requested,
			Required: check.Required,
			Observed: wire.BrowserSelectionFacts{
				Model:            fact(check.Requested.ModelId),
				Effort:           fact(check.Requested.Effort),
				Mode:             fact(check.Requested.Mode),
				Connector:        wire.BrowserControlFact{Source: "unknown"},
				ObservedAtMillis: "1",
			},
			PreviousUserTurnId: check.PreviousUserTurnId,
			PreviousReplyId:    check.PreviousReplyId,
			IntentDigest:       check.IntentDigest,
			EvidenceId:         "proof-" + check.Binding.Lease.Identity.OperationId,
		}
		// The read-only turn is sent only for the account that was approved.
		if seen := account(); check.Requested.AccountId == seen.PrincipalKey {
			verified.Account = &seen
		}
		answered = wire.BrowserVerified{Verification: verified}
	case "send":
		var physical wire.BrowserSend
		r.decode(command.Body, &physical)
		r.sends, r.prompt = append(r.sends, physical.Binding.Lease.Identity.OperationId), physical.Prompt
		answered = wire.BrowserSent{
			Binding:        physical.Binding,
			VerificationId: physical.Verification.EvidenceId,
			Status:         "submitted",
		}
	case "observe":
		answered = wire.BrowserObserved{Events: []wire.BrowserObservation{}}
	default:
		r.t.Fatal("unasked browser command", command.Kind)
	}
	body, err := json.Marshal(answered)
	if err != nil {
		r.t.Fatal(err)
	}
	return r.send("chat.browser.reply", command.CommandId, wire.BrowserReply{
		CommandId: command.CommandId,
		Kind:      command.Kind,
		Body:      body,
	})
}

// drive answers the page's commands until the request is replied to. The last
// poll for a command stays out, and the next drive takes its answer.
func (r *reader) drive(request string) wire.Outcome {
	r.t.Helper()
	for {
		if r.poll == "" {
			r.poll = r.next()
		}
		if r.first(request, r.poll) == request {
			return r.answered(request)
		}
		command := r.command(r.poll)
		r.poll = ""
		r.await(r.answer(command))
	}
}

// facts is the desktop's saying of a verified setup over the folder.
func facts() wire.ChatTaskFacts {
	digest, build, work, generation := strings.Repeat("c", 64), "test", readOnlyFolder, "1"
	return wire.ChatTaskFacts{
		BuildId: "test",
		Settings: &wire.ChatTaskSettings{
			Account:             &digest,
			AccountBuildId:      &build,
			ComputerGeneration:  generation,
			VerifiedWorkspaceId: &work,
			VerifiedGeneration:  &generation,
			Workspaces: []wire.ChatTaskWorkspace{{
				WorkspaceId: work,
				Identified:  true,
			}},
		},
	}
}

func (r *reader) preparation(task, operation string) wire.ChatReadonlyPrepared {
	r.t.Helper()
	var out wire.ChatReadonlyPrepared
	r.decode(r.await(r.send("chat.readonly.prepare", operation, wire.ChatReadonlyPrepare{
		OperationId:    task,
		SessionId:      "session",
		TurnId:         "turn-of-" + operation,
		WorkspaceId:    readOnlyFolder,
		WorkspaceLabel: "Work",
		RelativePath:   "note.md",
		Publication:    r.at,
		Facts:          facts(),
	})).Data, &out)
	return out
}

func (r *reader) approve() {
	r.t.Helper()
	r.await(r.send("chat.readonly.approve", "readonly-approve", wire.ChatReadonlyApprove{
		OperationId:           readOnlyTask,
		ConfirmedPrincipalKey: readintent.Account(intent.Receipt{}).ConfirmedPrincipalKey,
		Observation:           account(),
	}))
}

// submit asks for the Send of the preview, of the given runtime model when one
// is named.
func (r *reader) submit(operation, runtimeModel string) string {
	r.t.Helper()
	in := readintent.Model(intent.Receipt{})
	if runtimeModel != "" {
		in.Profiles[0].RuntimeModel = runtimeModel
	}
	return r.send("chat.readonly.submit", operation, wire.ChatReadonlySubmit{
		OperationId: readOnlyTask,
		Facts:       facts(),
		Saved:       true,
		Confirmed:   true,
		Policy:      in.Policy,
		Profiles:    in.Profiles,
		Requested:   in.Requested,
	})
}

func (r *reader) submitted(outcome wire.Outcome) (out wire.ChatReadonlySubmitted) {
	r.t.Helper()
	if outcome.Status != "ok" {
		code := ""
		if outcome.Code != nil {
			code = *outcome.Code
		}
		r.t.Fatal("request failed: ", outcome.Status, " ", code)
	}
	r.decode(outcome.Data, &out)
	return out
}

func refused(out wire.ChatReadonlySubmitted, code string) bool {
	return out.Code != nil && *out.Code == code && out.Started == nil && !out.Dropped
}

// written counts the entries of one kind in the Chat journal.
func (r *reader) written(kind string) int {
	r.t.Helper()
	data, err := os.ReadFile(filepath.Join(r.launch.Profile.Root, "chat", "chat-lifecycle.json"))
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.Count(string(data), `"Kind":"`+kind+`"`)
}

func TestAReadOnlyTaskIsSentOnceOverTheRealOwners(t *testing.T) {
	r := newReader(t)
	if !r.runtime.Methods()["chat.readonly.submit"].Concurrent {
		t.Fatal("submit holds the reader of the page's answers")
	}
	if got := r.preparation(readOnlyTask, "readonly-prepare"); got.Bytes != "4" || got.ContextCharacters != 4 {
		t.Fatal(got)
	}
	r.idle()
	if got := r.submitted(r.answered(r.submit("without-account", ""))); !refused(got, "CHATGPT_ACCOUNT_CONFIRMATION_INVALID") {
		t.Fatal(got)
	}
	r.approve()
	// An unsupported model is a known refusal of the Send, which queues nothing
	// and keeps the preview.
	queued := r.written("promote-conversation")
	if got := r.submitted(r.answered(r.submit("unsupported", "unsupported"))); !refused(got, "CHATGPT_CONVERSATION_REFUSED") {
		t.Fatal(got)
	}
	r.idle()
	if r.written("promote-conversation") != queued || len(r.sends) != 0 {
		t.Fatal("a refused model queued a turn", r.sends)
	}
	got := r.submitted(r.drive(r.submit("send", "")))
	if got.Code != nil || got.Started == nil || got.Started.Handle.Binding.TaskId != readOnlyTask || got.Started.Selection.ModelId != "controlled-model" {
		t.Fatal(got)
	}
	if len(r.sends) != 1 || r.written("promote-conversation") != 1 || r.written("dispatch") != 1 {
		t.Fatal(r.sends, r.written("promote-conversation"), r.written("dispatch"))
	}
	// The turn is the admission's own, and its message has the text Go read.
	wanted, err := read.Compose("Work", "note.md", "test")
	if err != nil || got.Started.Handle.Binding.OperationId != "readonly-prepare" || r.prompt != wanted.Text {
		t.Fatal(got.Started.Handle.Binding.OperationId, r.prompt, err)
	}
}

// Neither the task nor its turn is sent again, and its progress only looks at the
// page.
func TestAReadOnlyTaskThatWasSentIsNotSentAgain(t *testing.T) {
	r := newReader(t)
	r.preparation(readOnlyTask, "readonly-prepare")
	r.approve()
	got := r.submitted(r.drive(r.submit("send", "")))
	if got.Started == nil {
		t.Fatal(got)
	}
	again := r.answered(r.submit("send-again", ""))
	if again.Status != "unknown" || again.Code == nil || *again.Code != "CHATGPT_CONVERSATION_UNCONFIRMED" {
		t.Fatalf("%+v", again)
	}
	// The poll left by the first drive takes the command of the observation.
	observed := r.send("chat.conversation.observe", "again", wire.ChatAction{
		HandleId:       got.Started.Handle.HandleId,
		DeadlineMillis: soon(4 * time.Second),
	})
	r.drive(observed)
	if r.asked["prepare"] != 1 || r.asked["send"] != 1 || r.asked["observe"] != 1 {
		t.Fatal(r.asked)
	}
	discard := r.answered(r.send("chat.readonly.discard", "discard", wire.ChatReadonlyDiscard{OperationId: readOnlyTask}))
	if discard.Status != "ok" || string(discard.Data) != `{"operationId":"`+readOnlyTask+`","next":"blocked","code":"CHATGPT_CONVERSATION_REFUSED"}` {
		t.Fatalf("%+v", discard)
	}
}

func TestADiscardedReadOnlyTaskLeavesNoIntent(t *testing.T) {
	r := newReader(t)
	r.preparation(readOnlyTask, "readonly-prepare")
	r.await(r.send("chat.readonly.discard", "discard", wire.ChatReadonlyDiscard{OperationId: readOnlyTask}))
	if r.written("cancel") != 1 || r.written("acknowledge") != 1 {
		t.Fatal("the intent was not withdrawn")
	}
	late := r.submitted(r.answered(r.submit("late", "")))
	if late.Code == nil || *late.Code != "CHATGPT_TASK_PREVIEW_NOT_FOUND" {
		t.Fatal(late)
	}
	r.idle()
	// A late Send of a discarded preview leaves the root usable: it publishes and
	// admits again.
	r.publish("publish-again")
	r.preparation("7c2e9d14-8b5f-4a36-a0d7-13f4c9e82b6a", "another-prepare")
}

// The promotion inside chat.readonly.submit waits for Chat's writer, which here
// only a browser reply on the same pipe releases. submit leaves the pipe reader,
// so the reply is read, both requests finish and nothing is poisoned.
func TestReadIntentPromotionLetsTheBrowserReplyThatFreesChatBeRead(t *testing.T) {
	r := newReader(t)
	r.preparation(readOnlyTask, "readonly-prepare")
	r.approve()
	selected := wire.BrowserSelection{
		Provider:  "farol",
		Alias:     "chatgpt",
		AccountId: "controlled-account",
		ModelId:   "controlled-model",
		Effort:    "low",
		Mode:      "standard",
	}
	var earlier wire.ChatHandle
	r.decode(r.await(r.send("chat.conversation.create", "earlier", wire.ChatCreate{
		Required: wire.BrowserRequiredControls{
			Model:  true,
			Effort: true,
			Mode:   true,
		},
		SessionId: "session",
		Prompt:    "Controlled useful conversation",
		Selection: selected,
		Resolution: wire.BrowserResolution{
			RequestedAlias:    "chatgpt",
			RequestedExecutor: "browser",
			RequestedEffort:   "low",
			RequestedMode:     "standard",
			ConfigSHA256:      strings.Repeat("a", 64),
			TranslationId:     "configured",
			Resolved:          selected,
		},
	})).Data, &earlier)
	progress := func(operation, handle string) string {
		return r.send("chat.conversation.observe", operation, wire.ChatAction{
			HandleId:       handle,
			DeadlineMillis: soon(4 * time.Second),
		})
	}
	dispatch := progress("dispatch", earlier.HandleId)
	held := r.command(r.next())
	if held.Kind != "prepare" {
		t.Fatal("first command", held.Kind)
	}
	// The preparation now holds Chat's writer until the browser answers.
	promotion := r.submit("submit", "")
	r.await(r.answer(held))
	for len(r.sends) < 1 {
		r.await(r.answer(r.command(r.next())))
	}
	var submitted wire.ChatReadonlySubmitted
	started := func() {
		t.Helper()
		submitted = r.submitted(r.await(promotion))
		if submitted.Started == nil {
			t.Fatal(submitted)
		}
	}
	asked := r.next()
	queued := r.first(promotion, asked) == promotion
	if queued {
		// The page takes one step at a time. A turn that came during the earlier
		// one's stays queued, and the window asks for it again.
		started()
		r.await(dispatch)
		promotion = progress("dispatch-queued", submitted.Started.Handle.HandleId)
	}
	for r.await(r.answer(r.command(asked))); len(r.sends) < 2; {
		r.await(r.answer(r.command(r.next())))
	}
	if r.await(promotion); !queued {
		started()
	}
	if r.await(dispatch); !slices.Equal(r.sends, []string{earlier.Binding.OperationId, "readonly-prepare"}) {
		t.Fatal("the earlier turn went first", r.sends)
	}
	// An unconfirmed promotion would have closed the publication.
	if r.written("prepared") != 2 || r.written("promote-conversation") != 1 || r.written("dispatch") != 2 {
		t.Fatal("poisoned or unqueued", r.written("prepared"), r.written("promote-conversation"))
	}
}

// A Quit still writes the settings after the root closed: the document spends its
// operation IDs in a set of its own. Here an admission whose Chat journal cannot
// be written closes the root.
func TestTheSettingsAreServedAfterTheRootClosed(t *testing.T) {
	r := newReader(t)
	journal := filepath.Join(r.launch.Profile.Root, "chat")
	if err := os.Chmod(journal, 0500); err != nil {
		t.Fatal(err)
	}
	preparation := wire.ChatReadonlyPrepare{
		OperationId:    readOnlyTask,
		SessionId:      "session",
		TurnId:         "turn",
		WorkspaceId:    readOnlyFolder,
		WorkspaceLabel: "Work",
		RelativePath:   "note.md",
		Publication:    r.at,
		Facts:          facts(),
	}
	r.unsettled = true
	lost := r.answered(r.send("chat.readonly.prepare", "lost-admission", preparation))
	if err := os.Chmod(journal, 0700); err != nil {
		t.Fatal(err)
	}
	if lost.Status != "unknown" {
		t.Fatal("admitted without a journal", lost.Status, lost.Code)
	}
	// Another task, so that the closed root alone refuses it. An open one would ask
	// Chat, whose journal is lost, and answer unknown.
	preparation.OperationId, preparation.TurnId = "5b1c7a90-6f2e-4d38-8a57-c03e9d41b762", "another-turn"
	if again := r.answered(r.send("chat.readonly.prepare", "after-closing", preparation)); again.Status != "refused" {
		t.Fatal("the root stayed open", again.Status)
	}
	for method, body := range map[string]any{
		"change":  wire.SettingsDocumentChange{Kind: "visitStep", Input: `{"step":"chatgpt"}`},
		"publish": wire.Empty{},
	} {
		name := "computer.settings.document." + method
		answer := role.Data[wire.SettingsDocumentAnswer](t, r.runtime.Call(t, name, "quit-"+method, body))
		if answer.State.Document == nil || method == "change" && answer.Status != "done" {
			t.Fatal(method, answer.Status, answer.Code)
		}
		if again := r.runtime.Call(t, name, "quit-"+method, body); again.Code != "settings_document_repeated" {
			t.Fatal("repeated", method, again.Status, again.Code)
		}
	}
	shown := role.Data[wire.SettingsDocumentState](t, r.runtime.Call(t, "computer.settings.document.next", "",
		wire.SettingsDocumentNext{
			After:          "0",
			DeadlineMillis: soon(time.Second),
		}))
	if shown.Document == nil {
		t.Fatalf("%+v", shown)
	}
}
