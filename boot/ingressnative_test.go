//go:build darwin || linux

package boot

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
	"golang.org/x/sys/unix"
)

var ingressNative = flag.Bool("ingress-native", false, "Run the Lead-owned disposable normal CLI composition journey")

// This runs the normal CLI parser and registry with native profile/stores and
// real framing. Consent and workspace are synthetic; no Electron, packaged
// binary, installed state, provider or clean successor/restart is qualified.
func TestNativeCLIComputerPublicationAdmissionAndRead(t *testing.T) {
	if !*ingressNative {
		t.Skip("Requires the exclusive native lane and -ingress-native")
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(cwd, "..", "_output", "tmp")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "g1-native-")
	if err != nil {
		t.Fatal(err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Owned disposable fixture: %s", root)
	private := func(name string) string {
		p := filepath.Join(root, name)
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
		return p
	}
	profile, workspace, home := private("profile"), private("workspace"), private("home")
	for _, name := range []string{"computer", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(profile, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	const contents = "Real native Go ingress, synthetic owner consent.\n"
	if err := os.WriteFile(filepath.Join(workspace, "note.md"), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	var ps, ws unix.Stat_t
	if err := unix.Lstat(profile, &ps); err != nil {
		t.Fatal(err)
	}
	if err := unix.Lstat(workspace, &ws); err != nil {
		t.Fatal(err)
	}
	// The owner's consent is the settings document: one folder, read only.
	const computerID, workspaceID = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	first, err := document.Default(computerID)
	if err != nil {
		t.Fatal(err)
	}
	consented, err := document.Decode(fmt.Appendf(nil, `{"workspaceId":%q,"root":%q,"label":"Fixture","access":"read","excludedPaths":[],"rootIdentity":{"device":"%d","inode":"%d"}}`, workspaceID, workspace, ws.Dev, ws.Ino))
	if err != nil {
		t.Fatal(err)
	}
	state := private("state")
	if err := os.WriteFile(filepath.Join(state, "config.json"), document.Compact(first.With("computer.workspaces", []any{consented})), 0600); err != nil {
		t.Fatal(err)
	}
	input, sender := io.Pipe()
	receiver, output := io.Pipe()
	var diagnostics bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- Run([]string{"serve", "--profile", "fixture", "--profile-root", profile, "--profile-device", fmt.Sprint(ps.Dev), "--profile-inode", fmt.Sprint(ps.Ino), "--owner", "owner-desktop", "--computer", computerID, "--home", home, "--store-mode", "create", "--state-directory", state}, input, output, &diagnostics)
	}()
	t.Cleanup(func() {
		_ = sender.Close()
		_ = receiver.Close()
		select {
		case code := <-done:
			if code != 0 {
				t.Errorf("CLI terminal %d: %s", code, diagnostics.String())
			}
			if !t.Failed() {
				if err := os.RemoveAll(root); err != nil {
					t.Error(err)
				}
			}
		case <-time.After(10 * time.Second):
			t.Error("CLI terminal unconfirmed; owned fixture retained")
		}
	})
	var peer *wire.Context
	count := 0
	invoke := func(method string, body any, operation string) *wire.Outcome {
		t.Helper()
		count++
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		call := wire.Request{Jsonrpc: "2.0", Id: wireTestID(count), Method: method, Params: wire.Call{Context: peer, Body: raw}}
		if operation != "" {
			call.Params.OperationId = &operation
		}
		data, err := json.Marshal(call)
		if err != nil {
			t.Fatal(err)
		}
		type response struct {
			data []byte
			err  error
		}
		reply := make(chan response, 1)
		go func() {
			if err := ipc.WriteFrame(sender, data); err != nil {
				reply <- response{err: err}
				return
			}
			data, err := ipc.ReadFrame(receiver)
			reply <- response{data, err}
		}()
		select {
		case got := <-reply:
			if got.err != nil {
				t.Fatal(got.err)
			}
			var r wire.Response
			if err := json.Unmarshal(got.data, &r); err != nil {
				t.Fatal(err)
			}
			if r.Error != nil || r.Result == nil {
				t.Fatalf("protocol %s: %s", method, got.data)
			}
			return r.Result
		case <-time.After(10 * time.Second):
			t.Fatalf("%s response unknown; no replay", method)
		}
		return nil
	}
	ok := func(method string, body any, operation string) *wire.Outcome {
		t.Helper()
		r := invoke(method, body, operation)
		if r.Status != "ok" {
			t.Fatalf("%s: %+v", method, r)
		}
		return r
	}
	hello := ok("core.handshake", wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: BuildID, ProfileId: "fixture"}, "")
	peer = &hello.Context
	document := func(method string, body any, operation string) wire.SettingsDocumentAnswer {
		t.Helper()
		var answer wire.SettingsDocumentAnswer
		if err := json.Unmarshal(ok(method, body, operation).Data, &answer); err != nil || answer.Status != "done" {
			t.Fatalf("%s: %v %+v", method, err, answer)
		}
		return answer
	}
	answer := document("computer.settings.document.publish", wire.Empty{}, "publish-1")
	if answer.State.Served != "granted" || answer.State.Publication == nil {
		t.Fatalf("published: %+v", answer.State)
	}
	published := *answer.State.Publication
	// Settings uses the real native owner publication without a Chat/Task
	// admission. Inspect the retained journals independently before/after IO.
	beforeSettings := make(map[string][]byte)
	for _, relative := range []string{"computer/computer-access.json", "chat/chat-lifecycle.json"} {
		raw, err := os.ReadFile(filepath.Join(profile, relative))
		if err != nil {
			t.Fatal(err)
		}
		beforeSettings[relative] = raw
	}
	settingsRequest := wire.ComputerSettingsListRequest{Publication: published, WorkspaceId: workspaceID, RelativePath: "."}
	r := ok("computer.settings.list", settingsRequest, "")
	var listed wire.ComputerSettingsListResponse
	if err := json.Unmarshal(r.Data, &listed); err != nil || wire.Validate("ComputerSettingsListResponse", r.Data) != nil ||
		listed.Publication != published || listed.Root.Path != workspace || listed.Root.Device != fmt.Sprint(ws.Dev) ||
		listed.Root.Inode != fmt.Sprint(ws.Ino) || string(listed.Entries) != `["note.md"]` || listed.Truncated {
		t.Fatalf("owner Settings native listing: %v %s", err, r.Data)
	}
	for relative, before := range beforeSettings {
		after, err := os.ReadFile(filepath.Join(profile, relative))
		if err != nil || !bytes.Equal(before, after) {
			t.Fatalf("Settings changed %s: %v", relative, err)
		}
	}
	r = ok("chat.turn", wire.ChatComputerAdmissionRequest{Publication: published, SessionId: "session-1", TaskId: "task-1", TurnId: "turn-1", WorkspaceIds: []string{workspaceID}}, "admit-1")
	var admitted wire.ChatComputerAdmissionResponse
	if err := json.Unmarshal(r.Data, &admitted); err != nil {
		t.Fatal(err)
	}
	read := wire.ComputerReadRequest{OwnerId: admitted.OwnerId, SessionId: admitted.SessionId, TaskId: admitted.TaskId, TaskEpoch: admitted.TaskEpoch, ParticipantId: admitted.ParticipantId, TurnId: admitted.TurnId, Generation: admitted.Generation, CallId: "read-1", WorkspaceId: workspaceID, RelativePath: "note.md"}
	ok("computer.workspace.catalogue", wire.ComputerCatalogueRequest{OwnerId: read.OwnerId, SessionId: read.SessionId, TaskId: read.TaskId, TaskEpoch: read.TaskEpoch, ParticipantId: read.ParticipantId, TurnId: read.TurnId, Generation: read.Generation, CallId: "catalogue-1"}, "")
	ok("computer.workspace.bootstrap", wire.ComputerBootstrapRequest{OwnerId: read.OwnerId, SessionId: read.SessionId, TaskId: read.TaskId, TaskEpoch: read.TaskEpoch, ParticipantId: read.ParticipantId, TurnId: read.TurnId, Generation: read.Generation, CallId: "bootstrap-1", WorkspaceId: workspaceID, RelativeDirectory: "."}, "")
	r = ok("computer.workspace.read", read, "")
	var result wire.ComputerReadResponse
	if err := json.Unmarshal(r.Data, &result); err != nil || result.Text != contents {
		t.Fatalf("native content mismatch: %v %s", err, r.Data)
	}
	// Removing the folder, which the owner of the authority does over an open
	// desktop, withdraws what was published; an empty selection is published in
	// its place.
	ok("computer.desktop.facts", wire.ComputerDesktopFactsRequest{Counter: "1", Fence: &wire.ComputerDesktopFence{Status: "ready"}}, "facts-1")
	r = ok("computer.authority.change", wire.ComputerAuthorityChange{Command: fmt.Sprintf(`{"kind":"computer.remove-workspace","workspaceId":%q}`, workspaceID),
		Change: &wire.SettingsDocumentChange{Kind: "remove", Now: time.Now().UTC().Format("2006-01-02T15:04:05.000Z"), Input: fmt.Sprintf(`{"workspaceId":%q}`, workspaceID)}}, "remove-1")
	var removed wire.ComputerAuthorityChanged
	if err := json.Unmarshal(r.Data, &removed); err != nil || removed.Status != "done" || removed.State.Publication == nil || removed.State.Publication.Fence == published.Fence {
		t.Fatalf("removed: %v %s", err, r.Data)
	}
	if r := invoke("computer.settings.list", settingsRequest, ""); r.Status == "ok" {
		t.Fatal("withdrawn owner Settings authority disclosed entries")
	}
	read.CallId = "read-after-withdrawal"
	if r := invoke("computer.workspace.read", read, ""); r.Status == "ok" {
		t.Fatal("withdrawn authority disclosed content")
	}
}

// The ordinary CLI parser/registry, actual native stores, Chat service, browser
// adapter and canonical pipe exchange run here. The peer is a controlled browser
// double with a controlled saved conversation, not a real page/new-chat proof.
// No Electron, child executable, provider, package, restart or containment claim.
type chatNativePeer struct {
	t       *testing.T
	sender  *io.PipeWriter
	receive <-chan wire.Response
	pending map[string]wire.Response
	peer    *wire.Context
	count   int
}

func (p *chatNativePeer) start(method string, body any, effect bool) string {
	p.t.Helper()
	p.count++
	id := wireTestID(p.count)
	raw, e := json.Marshal(body)
	if e != nil {
		p.t.Fatal(e)
	}
	req := wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: wire.Call{Context: p.peer, Body: raw}}
	if effect {
		op := "effect-" + id
		req.Params.OperationId = &op
	}
	if method == "chat.browser.reply" {
		var reply wire.BrowserReply
		if json.Unmarshal(raw, &reply) != nil {
			p.t.Fatal("reply fixture")
		}
		req.Params.OperationId = &reply.CommandId
	}
	data, e := json.Marshal(req)
	if e != nil {
		p.t.Fatal(e)
	}
	wrote := make(chan error, 1)
	go func() { wrote <- ipc.WriteFrame(p.sender, data) }()
	select {
	case e := <-wrote:
		if e != nil {
			p.t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		p.t.Fatal("normal pipe write blocked; no replay")
	}
	return id
}
func (p *chatNativePeer) await(id string) wire.Outcome {
	p.t.Helper()
	for {
		if r, ok := p.pending[id]; ok {
			delete(p.pending, id)
			if r.Error != nil || r.Result == nil {
				p.t.Fatalf("protocol failure: %+v", r)
			}
			return *r.Result
		}
		select {
		case r, ok := <-p.receive:
			if !ok {
				p.t.Fatal("normal pipe ended")
			}
			if r.Id == nil {
				p.t.Fatal("uncorrelated protocol reply")
			}
			p.pending[*r.Id] = r
		case <-time.After(4 * time.Second):
			p.t.Fatal("normal pipe reply unknown; no replay")
		}
	}
}
func (p *chatNativePeer) ok(method string, body any, effect bool) wire.Outcome {
	p.t.Helper()
	r := p.await(p.start(method, body, effect))
	if r.Status != "ok" {
		p.t.Fatalf("%s: %+v", method, r)
	}
	return r
}
func chatNativeFixture(t *testing.T) *chatNativePeer {
	t.Helper()
	if !*ingressNative {
		t.Skip("Requires exclusive native lane and -ingress-native")
	}
	return serveChatNative(t, ownedServeRoot(t, checkoutTemporary(t), "chat-normal-"))
}

func checkoutTemporary(t *testing.T) string {
	t.Helper()
	parent := filepath.Join("..", "_output", "tmp")
	if e := os.MkdirAll(parent, 0700); e != nil {
		t.Fatal(e)
	}
	return parent
}

// ownedServeRoot makes a fixture root that only serveChatNative removes, after a
// confirmed shutdown; t.TempDir would delete the evidence of an unconfirmed one.
func ownedServeRoot(t *testing.T, parent, pattern string) string {
	t.Helper()
	root, e := os.MkdirTemp(parent, pattern)
	if e != nil {
		t.Fatal(e)
	}
	root, e = filepath.EvalSymlinks(root)
	if e != nil {
		t.Fatal(e)
	}
	root, e = filepath.Abs(root)
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("Owned disposable fixture: %s", root)
	return root
}

// serveChatNative runs the CLI serve journey over a new profile under root, with
// any further launch flags.
func serveChatNative(t *testing.T, root string, flags ...string) *chatNativePeer {
	t.Helper()
	for _, path := range []string{"profile", "profile/computer", "profile/chat", "profile/task", "home"} {
		if e := os.Mkdir(filepath.Join(root, path), 0700); e != nil {
			t.Fatal(e)
		}
	}
	profile := filepath.Join(root, "profile")
	var st unix.Stat_t
	if e := unix.Lstat(profile, &st); e != nil {
		t.Fatal(e)
	}
	input, sender := io.Pipe()
	receiver, output := io.Pipe()
	responses := make(chan wire.Response, 16)
	readDone := make(chan struct{})
	done := make(chan int, 1)
	var diagnostics bytes.Buffer
	go func() {
		defer close(readDone)
		defer close(responses)
		for {
			raw, e := ipc.ReadFrame(receiver)
			if e != nil {
				return
			}
			var r wire.Response
			if json.Unmarshal(raw, &r) != nil {
				return
			}
			responses <- r
		}
	}()
	go func() {
		done <- Run(append([]string{"serve", "--profile", "fixture", "--profile-root", profile, "--profile-device", fmt.Sprint(st.Dev), "--profile-inode", fmt.Sprint(st.Ino), "--owner", "owner", "--computer", "computer", "--home", filepath.Join(root, "home"), "--store-mode", "create"}, flags...), input, output, &diagnostics)
	}()
	t.Cleanup(func() {
		_ = sender.Close()
		_ = receiver.Close()
		select {
		case code := <-done:
			if code != 0 {
				t.Errorf("CLI terminal %d: %s", code, diagnostics.String())
			}
		case <-time.After(5 * time.Second):
			t.Error("CLI terminal unconfirmed; fixture retained")
		}
		select {
		case <-readDone:
		case <-time.After(time.Second):
			t.Error("pipe reader unconfirmed")
		}
		if !t.Failed() {
			if e := os.RemoveAll(root); e != nil {
				t.Error(e)
			}
		}
	})
	p := &chatNativePeer{t: t, sender: sender, receive: responses, pending: make(map[string]wire.Response)}
	hello := p.ok("core.handshake", wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: 0, BuildId: BuildID, ProfileId: "fixture"}, false)
	p.peer = &hello.Context
	return p
}
func decodeChat[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var out T
	if e := json.Unmarshal(raw, &out); e != nil {
		t.Fatal(e)
	}
	return out
}
func nativeChatInput() wire.ChatCreate {
	selection := wire.BrowserSelection{Provider: "farol", Alias: "chatgpt", AccountId: "controlled-account", ModelId: "controlled-model", Effort: "low", Mode: "standard"}
	return wire.ChatCreate{Required: wire.BrowserRequiredControls{Model: true, Effort: true, Mode: true}, SessionId: "session", Prompt: "Synthetic controlled input", Selection: selection, Resolution: wire.BrowserResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", ConfigSHA256: strings.Repeat("a", 64), TranslationId: "configured", Resolved: selection}}
}
func (p *chatNativePeer) exchange(reply func(wire.BrowserCommand) any) {
	p.t.Helper()
	next := p.ok("chat.browser.next", wire.BrowserNext{DeadlineMillis: desktop.Decimal(uint64(time.Now().Add(2 * time.Second).UnixMilli()))}, false)
	command := decodeChat[wire.BrowserNextResult](p.t, next.Data).Command
	if command == nil {
		p.t.Fatal("missing reciprocal browser command")
	}
	body, e := json.Marshal(reply(*command))
	if e != nil {
		p.t.Fatal(e)
	}
	p.ok("chat.browser.reply", wire.BrowserReply{CommandId: command.CommandId, Kind: command.Kind, Body: body}, true)
}
func (p *chatNativePeer) prepare() wire.ChatPrepared {
	p.t.Helper()
	id := p.start("chat.conversation.prepare", wire.ChatDeadline{DeadlineMillis: desktop.Decimal(uint64(time.Now().Add(3 * time.Second).UnixMilli()))}, true)
	p.exchange(func(c wire.BrowserCommand) any {
		if c.Kind != "prepare" {
			p.t.Fatal(c.Kind)
		}
		r := decodeChat[wire.BrowserPrepare](p.t, c.Body)
		cid := "controlled-provider-conversation"
		if r.Target.Mode == "owned-saved" && r.Target.ConversationId != cid {
			p.t.Fatal("follow-up changed conversation")
		}
		state := "bound"
		if r.Target.Mode == "new-saved" {
			state = "home"
			cid = ""
		}
		return wire.BrowserPrepared{Saved: state == "bound", Readiness: "ready", Binding: wire.BrowserBinding{ProviderState: state, Lease: r.Lease, ViewId: "controlled-view", ViewGeneration: r.Lease.SlotGeneration, DocumentGeneration: r.Lease.SlotGeneration, ConversationId: cid}}
	})
	out := p.await(id)
	if out.Status != "ok" {
		p.t.Fatalf("prepare: %+v", out)
	}
	return decodeChat[wire.ChatPrepared](p.t, out.Data)
}
func (p *chatNativePeer) send(handle string, lostACK bool, attempted, accepted *int) wire.Outcome {
	p.t.Helper()
	id := p.start("chat.conversation.send", wire.ChatAction{HandleId: handle, DeadlineMillis: desktop.Decimal(uint64(time.Now().Add(3 * time.Second).UnixMilli()))}, true)
	p.exchange(func(c wire.BrowserCommand) any {
		if c.Kind != "verify-send" {
			p.t.Fatal(c.Kind)
		}
		r := decodeChat[wire.BrowserVerifySend](p.t, c.Body)
		return wire.BrowserVerified{Verification: wire.BrowserVerification{Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: controlledWireFacts(r.Requested), PreviousUserTurnId: r.PreviousUserTurnId, PreviousReplyId: r.PreviousReplyId, IntentDigest: r.IntentDigest, EvidenceId: "proof-" + r.Binding.Lease.Identity.OperationId}}
	})
	p.exchange(func(c wire.BrowserCommand) any {
		if c.Kind != "send" {
			p.t.Fatal(c.Kind)
		}
		r := decodeChat[wire.BrowserSend](p.t, c.Body)
		*attempted++
		*accepted++
		status := "submitted"
		if lostACK {
			status = "unknown"
		}
		return wire.BrowserSent{Binding: r.Binding, VerificationId: r.Verification.EvidenceId, Status: status}
	})
	return p.await(id)
}
func (p *chatNativePeer) observe(handle, kind string) {
	p.t.Helper()
	id := p.start("chat.conversation.observe", wire.ChatAction{HandleId: handle, DeadlineMillis: desktop.Decimal(uint64(time.Now().Add(3 * time.Second).UnixMilli()))}, true)
	p.exchange(func(c wire.BrowserCommand) any {
		r := decodeChat[wire.BrowserObserve](p.t, c.Body)
		e := wire.BrowserObservation{Binding: r.Binding, Sequence: desktop.Decimal(desktop.Uint(r.AfterSequence) + 1), ObservedAtMillis: desktop.Decimal(uint64(time.Now().UnixMilli())), Kind: kind, UserTurnId: "user-" + r.Binding.Lease.Identity.TurnId, ReplyId: "reply-" + r.Binding.Lease.Identity.TurnId}
		if kind == "accepted" && r.Binding.ProviderState == "home" {
			e.ProviderConversationId = "controlled-provider-conversation"
		}
		if kind == "answer-delta" {
			e.Text = "Useful incremental controlled text"
			e.SegmentId = "segment-1"
		}
		return wire.BrowserObserved{Events: []wire.BrowserObservation{e}}
	})
	if out := p.await(id); out.Status != "ok" {
		p.t.Fatalf("observe %s: %+v", kind, out)
	}
}
func TestNativeCLIChatStreamsBeforeCompletionAndFollowsSameConversation(t *testing.T) {
	p := chatNativeFixture(t)
	input := nativeChatInput()
	first := decodeChat[wire.ChatHandle](t, p.ok("chat.conversation.create", input, true).Data)
	if out := p.await(p.start("chat.conversation.prepare", wire.ChatDeadline{DeadlineMillis: "0"}, true)); out.Status != "refused" {
		t.Fatal("expired prepare was not refused before queue mutation")
	}
	prepared := p.prepare()
	if prepared.Handle.HandleId != first.HandleId {
		t.Fatal("wrong prepare owner")
	}
	attempted, accepted := 0, 0
	if out := p.send(first.HandleId, false, &attempted, &accepted); out.Status != "ok" {
		t.Fatal(out)
	}
	p.observe(first.HandleId, "accepted")
	p.observe(first.HandleId, "answer-delta")
	frames := decodeChat[wire.ChatFrames](t, p.ok("chat.conversation.events", wire.ChatEventsRequest{HandleId: first.HandleId, AfterSequence: "0"}, false).Data)
	useful := false
	for _, f := range frames.Frames {
		if f.Kind == "response.completed" {
			t.Fatal("premature terminal")
		}
		if f.Kind == "response.output_text.delta" && bytes.Contains(f.Data, []byte("Useful incremental")) {
			useful = true
		}
	}
	if !useful {
		t.Fatal("no useful stream before terminal")
	}
	for _, f := range frames.Frames {
		p.ok("chat.conversation.frame.ack", wire.ChatFrameAck{HandleId: first.HandleId, Sequence: f.Sequence}, true)
	}
	p.observe(first.HandleId, "completed")
	result := decodeChat[wire.ChatResult](t, p.ok("chat.conversation.result", wire.ChatHandleRequest{HandleId: first.HandleId}, false).Data)
	if !result.Complete || result.Acknowledged || result.Text != "Useful incremental controlled text" {
		t.Fatalf("result: %+v", result)
	}
	if result.Evidence.ObservationSource != "field-facts" || result.Evidence.Observed == nil {
		t.Fatal("missing observed evidence")
	}
	p.ok("chat.conversation.result.ack", wire.ChatResultAck{HandleId: first.HandleId, ResultId: result.ResultId}, true)
	p.observe(first.HandleId, "quiescent")
	input.PreviousHandle = &first.HandleId
	input.Prompt = "Synthetic follow-up"
	second := decodeChat[wire.ChatHandle](t, p.ok("chat.conversation.create", input, true).Data)
	if second.Binding.TaskId != first.Binding.TaskId || second.Binding.TurnId == first.Binding.TurnId || second.Binding.TurnGeneration != "2" {
		t.Fatal("follow-up identity changed")
	}
	again := p.prepare()
	if prepared.ProviderState != "home" || prepared.ConversationId != "" || again.ProviderState != "bound" || again.ConversationId != result.ConversationId || result.ConversationId != "controlled-provider-conversation" {
		t.Fatal("conversation changed")
	}
	if out := p.send(second.HandleId, false, &attempted, &accepted); out.Status != "ok" {
		t.Fatal(out)
	}
	if attempted != 2 || accepted != 2 {
		t.Fatal("duplicate send")
	}
	p.ok("chat.conversation.result", wire.ChatHandleRequest{HandleId: first.HandleId}, false)
	if attempted != 2 {
		t.Fatal("retained read resent")
	}
	t.Logf("Controlled peer ledger attempted=%d accepted=%d; useful delta preceded terminal; same provider conversation", attempted, accepted)
}
func TestNativeCLIChatUnknownAcceptanceCannotSendAgain(t *testing.T) {
	p := chatNativeFixture(t)
	h := decodeChat[wire.ChatHandle](t, p.ok("chat.conversation.create", nativeChatInput(), true).Data)
	p.prepare()
	attempted, accepted := 0, 0
	_ = p.send(h.HandleId, true, &attempted, &accepted)
	out := p.await(p.start("chat.conversation.send", wire.ChatAction{HandleId: h.HandleId, DeadlineMillis: desktop.Decimal(uint64(time.Now().Add(time.Second).UnixMilli()))}, true))
	if out.Status == "ok" {
		t.Fatal("unknown Send accepted again")
	}
	if attempted != 1 || accepted != 1 {
		t.Fatal("duplicate send")
	}
	next := p.ok("chat.browser.next", wire.BrowserNext{DeadlineMillis: desktop.Decimal(uint64(time.Now().Add(20 * time.Millisecond).UnixMilli()))}, false)
	if decodeChat[wire.BrowserNextResult](t, next.Data).Command != nil {
		t.Fatal("unknown Send queued physical retry")
	}
	t.Logf("Controlled lost-ACK ledger attempted=%d accepted=%d; second Send caused no physical command", attempted, accepted)
}

// The handshake echoes the build identity on its own; only a stored record shows
// which identity the composition ran under.
func TestCLIServeRecordsTheRunningBuildInItsRetirement(t *testing.T) {
	previous := BuildID
	BuildID = strings.Repeat("d", 64)
	// Registered first, so it restores after the serving goroutine has ended.
	t.Cleanup(func() { BuildID = previous })
	parent := ""
	if runtime.GOOS == "linux" {
		// Everyone can write to /tmp there, and a profile below it is refused.
		parent = checkoutTemporary(t)
	}
	root := ownedServeRoot(t, parent, "chat-build-")
	p := serveChatNative(t, root, "--host-lifetime", "host", "--child-launch", "child")
	// The Task half of the registry is serve's to add.
	p.ok("task.models.describe", wire.TaskModelCatalogueRequest{Revision: "7", Harness: "codex",
		Config:    json.RawMessage(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`),
		Catalogue: json.RawMessage(`{"status":"unavailable","code":"fixture"}`)}, false)
	p.ok("core.retirement.prepare", wire.CoreRetirementPrepare{HandoffId: "handoff-build"}, true)
	record, err := os.ReadFile(filepath.Join(root, "profile", "chat", "chat-handoff-0001.attempt"))
	if err != nil || !bytes.Contains(record, []byte(`"`+BuildID+`"`)) {
		t.Fatalf("retirement lost the running build: %v", err)
	}
}

// These facts are the explicit controlled peer oracle, not real DOM evidence.
func controlledWireFacts(s wire.BrowserSelection) wire.BrowserSelectionFacts {
	fact := func(v string) wire.BrowserControlFact {
		if v == "" {
			return wire.BrowserControlFact{Source: "unknown"}
		}
		return wire.BrowserControlFact{Source: "public-control", Value: v, Literal: v}
	}
	return wire.BrowserSelectionFacts{Model: fact(s.ModelId), Effort: fact(s.Effort), Mode: fact(s.Mode), Connector: fact(s.ConnectorId), ObservedAtMillis: desktop.Decimal(uint64(time.Now().UnixMilli()))}
}

const wireTestNonce = "c0000000-0000-4000-8000-000000000001"

func wireTestID(sequence int) string {
	return "desktop-call:" + wireTestNonce + ":" + strconv.Itoa(sequence)
}
