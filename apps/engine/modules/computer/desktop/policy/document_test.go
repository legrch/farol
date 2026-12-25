package policy

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/admission"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// owner answers as the service would and keeps what was asked.
type owner struct {
	seen
	t       *testing.T
	asked   []string
	outcome service.Outcome
	quiet   bool
	unread  bool
	// shown is what a snapshot answers in place of a document that is damaged.
	shown *service.SnapshotResult
	// left is what the last engine left open.
	left service.WithholdCommand
}

func (o *owner) Settled(ctx context.Context, _ service.SettledQuery) (*service.SettledResult, error) {
	o.asked = append(o.asked, "settled")
	if _, limited := ctx.Deadline(); !limited {
		o.t.Error("a wait without an end")
	}
	return &service.SettledResult{SnapshotResult: service.SnapshotResult{Document: kept(o.t, ""), Sequence: 7,
		Served: peer.Served{Kind: peer.ServedNone}}, Settled: !o.unread}, nil
}

func (o *owner) Change(ctx context.Context, c service.ChangeCommand) (*service.ChangeResult, error) {
	_, _ = o.seen.Change(ctx, c)
	return &service.ChangeResult{Outcome: o.outcome}, nil
}

func (o *owner) Publish(context.Context, service.PublishCommand) (*service.PublishResult, error) {
	o.asked = append(o.asked, "publish")
	return &service.PublishResult{Outcome: o.outcome}, nil
}

func (o *owner) Withhold(_ context.Context, command service.WithholdCommand) (*service.WithholdResult, error) {
	o.asked, o.left = append(o.asked, "withhold"), command
	return &service.WithholdResult{}, nil
}

func (o *owner) Announce(_ context.Context, command service.AnnounceCommand) (*service.AnnounceResult, error) {
	if command.Change == nil {
		o.t.Error("no change was announced")
	}
	o.asked = append(o.asked, "announce")
	return &service.AnnounceResult{}, nil
}

func (o *owner) Retract(_ context.Context, command service.RetractCommand) (*service.RetractResult, error) {
	if command.Unknown {
		o.asked = append(o.asked, "unknown", "retract")
		return &service.RetractResult{Code: "HELD_HERE"}, nil
	}
	o.asked = append(o.asked, "retract")
	return &service.RetractResult{}, nil
}

func (o *owner) Snapshot(context.Context, service.SnapshotQuery) (*service.SnapshotResult, error) {
	if o.shown != nil {
		return o.shown, nil
	}
	return &service.SnapshotResult{Error: "SETTINGS_CORRUPT", Sequence: 9, Served: peer.Served{Kind: peer.ServedNone}}, nil
}

func (o *owner) StartRestore(context.Context, service.StartRestoreCommand) (*service.StartRestoreResult, error) {
	o.asked = append(o.asked, "restore")
	return &service.StartRestoreResult{}, nil
}

func (o *owner) StopRestores(context.Context, service.StopRestoresCommand) (*service.StopRestoresResult, error) {
	o.asked = append(o.asked, "stop restores")
	return &service.StopRestoresResult{}, nil
}

func (o *owner) Quiesce(context.Context, service.QuiesceCommand) (*service.QuiesceResult, error) {
	o.quiet = true
	return &service.QuiesceResult{}, nil
}

func (o *owner) Watch(ctx context.Context, q service.WatchQuery) (*service.WatchResult, error) {
	o.asked = append(o.asked, "watch "+strconv.FormatUint(q.After, 10))
	if _, limited := ctx.Deadline(); !limited {
		o.t.Error("a wait without an end")
	}
	return &service.WatchResult{SnapshotResult: service.SnapshotResult{Document: kept(o.t, ""), Sequence: q.After + 1,
		Served: peer.Served{Kind: peer.ServedNone}}, Quiet: o.quiet}, nil
}

func call(t *testing.T, d Document, method, operation, body string) (*envelope.Outcome, wire.SettingsDocumentAnswer) {
	t.Helper()
	outcome, err := d.Methods()[method].Handle(t.Context(), envelope.Request{OperationID: operation, Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	var answer wire.SettingsDocumentAnswer
	if outcome.Status == "ok" && method != "computer.settings.document.next" {
		if err := envelope.ValidateValue("SettingsDocumentAnswer", json.RawMessage(outcome.Data)); err != nil {
			t.Fatalf("%s: %v\n%s", method, err, outcome.Data)
		}
		if err := json.Unmarshal(outcome.Data, &answer); err != nil {
			t.Fatal(err)
		}
	}
	return outcome, answer
}

// A change changes nothing only over a document that the file is known to have.
func TestWhatLeavesTheSettingsAsTheyAre(t *testing.T) {
	const other = `{"failure":"unsupported","selectedPath":"/y/codex","canonicalPath":"/y/codex"}`
	saved, revision := provenCodex(t), "1"
	for name, row := range map[string]struct {
		shown     *service.SnapshotResult
		input     string
		revision  *string
		unchanged bool
	}{
		"another file":             {&service.SnapshotResult{Document: saved}, other, nil, true},
		"the saved file":           {&service.SnapshotResult{Document: saved}, `{"failure":"unsupported","selectedPath":"/x/codex"}`, nil, false},
		"a link to the saved file": {&service.SnapshotResult{Document: saved}, `{"failure":"unsupported","selectedPath":"/y/link","canonicalPath":"/x/codex"}`, nil, false},
		"no saved Codex":           {&service.SnapshotResult{Document: saved.With("nativeHosts.codex", nil)}, other, nil, false},
		"a file not read back":     {&service.SnapshotResult{Document: saved, Unread: true}, other, nil, false},
		"no document":              {nil, other, nil, false},
		"an input that is none":    {&service.SnapshotResult{Document: saved}, `{"failure":"else"}`, nil, false},
		"asked over a revision":    {&service.SnapshotResult{Document: saved}, other, &revision, false},
	} {
		o := &owner{t: t, shown: row.shown}
		got := Document{Owner: o}.Unchanged(t.Context(), wire.SettingsDocumentChange{Kind: "codexHostFailure", Now: "2026-12-23T00:00:00.000Z",
			Input: row.input, Revision: row.revision})
		if got != row.unchanged || len(o.asked) != 0 {
			t.Error(name, got, o.asked)
		}
	}
}

// unheld is an authority that nobody holds.
func unheld(context.Context) (func(), string) { return func() {}, "" }

// A publication asked for is made under the authority, and one that is refused
// never reaches the owner: nothing was withdrawn.
func TestAPublicationIsMadeUnderTheAuthority(t *testing.T) {
	held, refusal := false, "CONNECTOR_STOP_REQUIRED"
	o := &owner{t: t, outcome: service.Outcome{Status: service.Done, Document: kept(t, ""), Sequence: 3,
		Served: peer.Served{Kind: peer.ServedNone}}}
	d := Document{Owner: o, Claim: Lifetime(), Hold: func(context.Context) (func(), string) {
		if refusal != "" {
			return nil, refusal
		}
		held = true
		return func() {
			if !slices.Equal(o.asked, []string{"publish"}) {
				t.Error("released before the publication", o.asked)
			}
			held = false
		}, ""
	}}
	_, answer := call(t, d, "computer.settings.document.publish", "op-refused", `{}`)
	if answer.Status != "refused" || answer.Code == nil || *answer.Code != refusal || answer.State.Sequence != "9" || len(o.asked) != 0 {
		t.Fatalf("a refused publication: %+v, asked %v", answer, o.asked)
	}
	refusal = ""
	if _, answer = call(t, d, "computer.settings.document.publish", "op-made", `{}`); answer.Status != "done" || held ||
		!slices.Equal(o.asked, []string{"publish"}) {
		t.Fatalf("a publication: %+v, asked %v, held %v", answer, o.asked, held)
	}
	// What the lost engine withheld is kept also where the publication is refused.
	refusal, o.asked = "CONNECTOR_STOP_REQUIRED", nil
	o.outcome.Withheld = true
	if _, answer = call(t, d, "computer.settings.document.publish", "op-withheld", `{"withheld":true}`); answer.Status != "refused" ||
		!slices.Equal(o.asked, []string{"withhold"}) {
		t.Fatalf("a withheld publication: %+v, asked %v", answer, o.asked)
	}
	// A change without an answer comes as itself, and one that is none of the
	// owner's as a change nobody can name.
	o.asked = nil
	call(t, d, "computer.settings.document.publish", "op-unanswered", `{"unanswered":[
		{"kind":"commands","now":"","revision":"1","input":"{\"commands\":\"none\"}"},
		{"kind":"codexRoute","now":"","input":"{}"},
		{"kind":"visitStep","now":"","input":"{\"step\":\"chatgpt\"}"}]}`)
	if !slices.Equal(o.asked, []string{"withhold"}) || !o.left.Unknown || len(o.left.Changes) != 1 {
		t.Fatalf("the unanswered changes: %+v, asked %v", o.left, o.asked)
	}
	open := kept(t, "").With("computer.commands", "verification")
	if next, err := o.left.Changes[0](open); err != nil || next.Text("computer.commands") != "none" {
		t.Fatal("not the change that was asked", err)
	}
}

// A first Finish is judged over the document and the running build. The desktop
// states only the sign-in, and a claim beside it is no input.
func TestAFirstFinishIsJudgedHere(t *testing.T) {
	build := strings.Repeat("a", 64)
	o := &owner{t: t, outcome: service.Outcome{Status: service.Done, Document: kept(t, ""), Sequence: 3,
		Served: peer.Served{Kind: peer.ServedNone}}}
	d := Document{Owner: o, BuildID: build, Claim: Lifetime(), Hold: unheld}
	operations := 0
	ask := func(input string) string {
		t.Helper()
		operations++
		o.change = nil
		body, err := json.Marshal(wire.SettingsDocumentChange{Kind: "journey", Input: input})
		if err != nil {
			t.Fatal(err)
		}
		_, answer := call(t, d, "computer.settings.document.change", "op-finish-"+strconv.Itoa(operations), string(body))
		if answer.Code != nil {
			return *answer.Code
		}
		return answer.Status
	}
	const reading = `{"documentGeneration":1,"sequence":1}`
	seen := func(state, build string) string {
		return `{"currentStep":"connect","dismissed":true,"signIn":{"state":"` + state + `","binding":` + reading +
			`,"check":{"buildId":"` + build + `","binding":` + reading + `}}}`
	}
	value, err := domain.Decode([]byte(strings.NewReplacer("#B", build, "#F", "folder").Replace(`{
		"computer":{"generation":1,"workspaces":[{"workspaceId":"#F","rootIdentity":{"device":"1","inode":"2"},
			"accessCheck":{"buildId":"#B","computerGeneration":1,"rootIdentity":{"device":"1","inode":"2"}}}],"pendingEdit":null},
		"connectors":{"secureMcp":{"generation":1,"tunnelId":"t","tunnelClient":{},"credential":"stored",
			"chatgptApp":{"name":"Farol","tunnelId":"t","connectorGeneration":1},
			"runtime":{"state":"ready","connectorGeneration":1,"computerGeneration":1,"runtimeGeneration":"r","buildId":"#B"},
			"challenge":null,"attachment":{"tunnelId":"t","workspaceId":"#F","connectorGeneration":1,"computerGeneration":1,
				"runtimeGeneration":"r","buildId":"#B","challengeSha256":"c"}}},
		"setup":{"chatgpt":{"reachable":"reachable","verified":{"buildId":"#B"}},
			"computer":{"reachable":"reachable","verified":{"buildId":"#B","configRevision":1,"workspaceId":"#F"}},
			"connect":{"verified":{"buildId":"#B","configRevision":1,"workspaceId":"#F","runtimeGeneration":"r"}}}}`)))
	if err != nil {
		t.Fatal(err)
	}
	complete, _ := value.(*domain.Object)
	if ask(seen("authenticated", build)) != "done" || !o.change.Finishing || !o.change.Proof(complete) {
		t.Fatal("a complete setup")
	}
	if o.change.Proof(kept(t, "")) || o.change.Proof(complete.With("connectors.secureMcp.attachment", nil)) {
		t.Fatal("the desktop's sign-in stood for the document")
	}
	for name, input := range map[string]string{
		"signed out":    seen("signed_out", build),
		"another build": seen("authenticated", strings.Repeat("b", 64)),
		"nothing seen":  `{"currentStep":"connect","dismissed":true,"signIn":null}`,
	} {
		if ask(input) != "done" || !o.change.Finishing || o.change.Proof(complete) {
			t.Error("complete with", name)
		}
	}
	if code := ask(`{"currentStep":"connect","dismissed":true,"signIn":null,"complete":true}`); code != "SETTINGS_INPUT_INVALID" || o.change != nil {
		t.Error("the desktop's own judgement was read", code)
	}
}

func TestDocumentMethods(t *testing.T) {
	document := kept(t, "")
	o := &owner{t: t, outcome: service.Outcome{Status: service.Done, Document: document, Sequence: 3}}
	o.outcome.Served = peer.Served{Kind: peer.ServedNone}
	d := Document{Owner: o, Claim: Lifetime(), Hold: unheld}

	_, answer := call(t, d, "computer.settings.document.change", "op-change", `{"kind":"visitStep","now":"","input":"{\"step\":\"chatgpt\"}"}`)
	if answer.Status != "done" || answer.Code != nil || answer.State.Sequence != "3" || answer.State.Document == nil ||
		answer.State.Error != nil || answer.State.Served != "none" || o.change == nil {
		t.Fatalf("a change: %+v", answer)
	}
	// The document is its own bytes, not text escaped into the frame.
	sent, err := base64.StdEncoding.Strict().DecodeString(*answer.State.Document)
	if err != nil || string(sent) != string(domain.Compact(document)) {
		t.Fatal("the document on the wire", err)
	}
	// An input no change can be read from is refused without asking the owner.
	o.change = nil
	_, answer = call(t, d, "computer.settings.document.change", "op-input", `{"kind":"visitStep","now":"","input":"{}"}`)
	if answer.Status != "refused" || *answer.Code != "SETTINGS_INPUT_INVALID" || o.change != nil || *answer.State.Error != "SETTINGS_CORRUPT" {
		t.Fatalf("a bad input: %+v", answer)
	}
	o.outcome = service.Outcome{Status: service.Unknown, Code: "SETTINGS_WRITE_FAILED", Sequence: 4, SourceChanged: true,
		Error: "SETTINGS_CORRUPT", Served: peer.Served{Kind: peer.ServedNone}}
	_, answer = call(t, d, "computer.settings.document.change", "op-lost", `{"kind":"visitStep","now":"","input":"{\"step\":\"chatgpt\"}"}`)
	if answer.Status != "unknown" || !*answer.SourceChanged || answer.State.Document != nil || *answer.State.Error != "SETTINGS_CORRUPT" {
		t.Fatalf("a lost write: %+v", answer)
	}
	call(t, d, "computer.settings.document.publish", "op-publish", `{}`)

	o.outcome = service.Outcome{Status: service.Done, Document: document, Sequence: 5,
		Served: peer.Served{Kind: peer.ServedGranted, Publication: &connector.Publication{Fence: "4", StoreRevision: "6",
			SettingsRevision: "5", Generation: "2", ApprovalDigest: strings.Repeat("a", 64), PublishOperationID: "publication"}}}
	_, answer = call(t, d, "computer.settings.document.publish", "op-granted", `{}`)
	if answer.State.Served != "granted" || answer.State.Publication == nil || answer.State.Publication.Fence != "4" ||
		answer.State.Publication.PublishOperationId != "publication" {
		t.Fatalf("served in the answer: %+v", answer.State)
	}

	deadline := envelope.Decimal(uint64(time.Now().Add(5 * time.Second).UnixMilli()))
	outcome, _ := call(t, d, "computer.settings.document.next", "", `{"after":"5","deadlineMillis":"`+deadline+`"}`)
	var state wire.SettingsDocumentState
	if err := json.Unmarshal(outcome.Data, &state); err != nil || state.Sequence != "6" {
		t.Fatalf("the next state: %+v %v", state, err)
	}
	// A wait for the next state first asks for an approval left unpublished.
	want := "publish,publish,restore,watch 5"
	if got := strings.Join(o.asked, ","); got != want {
		t.Fatalf("asked %q", got)
	}
	// An effect needs its operation identity, and a read takes none.
	o.quiet = true
	deadline = envelope.Decimal(uint64(time.Now().Add(5 * time.Second).UnixMilli()))
	if outcome, _ := call(t, d, "computer.settings.document.next", "", `{"after":"6","deadlineMillis":"`+deadline+`"}`); outcome.Code != "settings_document_quiet" {
		t.Fatalf("a quiet owner: %+v", outcome)
	}
	for method, operation := range map[string]string{"computer.settings.document.change": "", "computer.settings.document.next": "op"} {
		if outcome, _ := call(t, d, method, operation, `{}`); outcome.Code != "invalid_ingress_request" {
			t.Errorf("%s was admitted: %+v", method, outcome)
		}
	}
}

// The desktop records what it measured and what the owner prefers. Every other
// change is refused here however well its input reads, one nobody listed too:
// the authority's owner makes what a command of the authority applies, and the
// owners of the key, the connector and the edits make theirs.
func TestOnlyWhatTheDesktopRecordsIsReadFromIt(t *testing.T) {
	digest := strings.Repeat("a", 64)
	const folder, identity = `"workspaceId":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"`, `"rootIdentity":{"device":"1","inode":"2"}`
	recorded := map[string]string{
		"capture": `{}`, "general": "", "visitStep": `{"step":"chatgpt"}`, "journey": `{"currentStep":"verify","dismissed":false,"signIn":null}`,
		"observeChatGpt": `{"observation":{"state":"signed_out"},"preserve":false}`,
		"selectClient":   `{"executablePath":"/x","executableSha256":"` + digest + `","version":"1.0.0","protocol":"openai-tunnel-client/v1"}`,
		"selectApp":      `{"name":"Farol","tunnelId":"tunnel_fixture","connectorGeneration":1}`,
		"codexHost":      "", "codexHostFailure": `{"failure":"unreachable"}`, "codexAgent": "", "codexAgentFailure": `{"failure":"failed"}`,
	}
	applied := map[string]string{
		"rename": `{"name":"A"}`, "remove": `{` + folder + `}`, "exclude": `{` + folder + `,"excludedPaths":[]}`,
		"access": `{` + folder + `,"access":"write"}`, "history": `{` + folder + `,"approved":true}`, "commands": `{"commands":"workspace"}`,
		"policy": `{"filePolicy":"approved-roots-v1"}`, "clearCodexHost": `{}`, "clearCodexRoute": `{}`, "keep": `{}`,
		"codexRoute": `{` + folder + `,"transport":"codex-shared-proxy/v1","socketPath":"/s","expectedCodexHome":"/h","projectId":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
			"projectRoot":"/p","projectIdentity":{"device":"1","inode":"2"},"gitCommonDirectory":"/p/.git","execution":{"sandbox":"read-only","approvalPolicy":"on-request"},
			"harness":"codex","computerGeneration":1,"hostGeneration":1,"approvedAt":"2026-12-23T00:00:00.000Z","expiresAt":1}`,
		// The Agent check records these two under its own hold as well.
		"codexHost": "", "codexHostFailure": `{"failure":"unreachable"}`,
	}
	others := map[string]string{
		"add":    `{"id":"i","home":"/h","root":"/r","label":"l","access":"write",` + identity + `}`,
		"verify": `{` + folder + `,"profile":"p","runtimeGeneration":"g","buildId":"` + digest + `","protocol":"p","checkedAt":"","verifiedAt":"",` + identity + `}`,
		"bind":   `{` + folder + `,"expectedRevision":1,"expectedRoot":"/r",` + identity + `}`,
		"check":  `{` + folder + `,"expectedGeneration":1,"buildId":"` + digest + `",` + identity + `,"success":true,"at":""}`,
		"drift":  `{"drifted":[]}`, "uncertain": `{` + folder + `}`,
		"observeRuntime": `{"state":"ready","runtimeGeneration":"` + digest + `","computerGeneration":1,"buildId":"` + digest + `"}`,
		"prepareChallenge": `{"challenge":"aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa","runtimeGeneration":"` + digest +
			`","computerGeneration":1,"buildId":"` + digest + `"}`,
		"publishStop":      `{"purpose":"stop"}`,
		"codexLive":        `{"model":"gpt-6-astra","executableSha256":"` + digest + `","schemaSha256":"` + digest + `","buildId":"` + digest + `"}`,
		"codexLiveFailure": `{"failure":"failed"}`,
		"selectTunnel":     `{"tunnelId":"tunnel_fixture"}`, "recordCredential": `{"credential":"stored"}`, "beginCredential": `{}`,
		"completeCredential": `{"tunnelId":"tunnel_fixture","generation":1,"revision":2}`, "releaseCredential": `{"generation":1,"revision":2}`,
		"recordPending": `{"runtimeGeneration":"` + digest + `"}`, "clearPending": `{}`,
		"attach": `{"workspaceId":null,"runtimeGeneration":"` + digest + `","computerGeneration":1,"buildId":"` + digest +
			`","challengeSha256":"` + digest + `","receiptSha256":"` + digest + `"}`,
	}
	kinds := map[string]bool{routeKind: true}
	for kind := range ruled {
		kinds[kind] = true
	}
	for kind := range edits {
		kinds[kind] = true
	}
	for kind := range kinds {
		input, records := recorded[kind]
		theirs, applies := applied[kind]
		if !records && applies {
			input = theirs
		} else if other, listed := others[kind]; listed {
			input = other
		} else if !records {
			t.Error("a change no test names", kind)
		}
		if applies != admission.Applied(kind) {
			t.Error("applied by a command of the authority:", kind, !applies)
		}
		if input == "" {
			continue
		}
		if _, err := Command(Asked{Kind: kind, Input: []byte(input)}); err != nil {
			t.Fatal(kind, "is not the input the change reads:", err)
		}
		o := &owner{t: t, outcome: service.Outcome{Status: service.Done, Error: "SETTINGS_CORRUPT", Served: peer.Served{Kind: peer.ServedNone}}}
		change := wire.SettingsDocumentChange{Kind: kind, Input: input}
		body, err := json.Marshal(change)
		if err != nil {
			t.Fatal(err)
		}
		_, answer := call(t, Document{Owner: o, Claim: Lifetime()}, "computer.settings.document.change", "op", string(body))
		if asked := o.change != nil || o.route != nil; asked != records || records != (answer.Status == "done") {
			t.Errorf("%s asked the owner: %v, %+v", kind, asked, answer)
		}
		if _, err := (Document{Owner: o}).Applied(change); (err == nil) != applies {
			t.Errorf("%s for the owner of the authority: %v", kind, err)
		}
	}
}

// blocked holds the first publication until the second has been answered.
type blocked struct {
	owner
	entered, release chan struct{}
	publications     atomic.Int32
}

func (b *blocked) Publish(context.Context, service.PublishCommand) (*service.PublishResult, error) {
	b.publications.Add(1)
	close(b.entered)
	<-b.release
	return &service.PublishResult{Outcome: service.Outcome{Status: service.Done, Sequence: 2}}, nil
}

// An effect's operation identity is consumed before the effect, for every
// method that has one. A repeated one reaches no owner and is answered with its
// own code, which says nothing about what the first did.
func TestDocumentEffectsAreAdmittedOnce(t *testing.T) {
	bodies := map[string]string{
		"computer.settings.document.change":  `{"kind":"rename","now":"","input":"{\"name\":\"A\"}"}`,
		"computer.settings.document.publish": `{}`,
	}
	o := &owner{t: t, outcome: service.Outcome{Status: service.Done, Sequence: 3, Served: peer.Served{Kind: peer.ServedNone}}}
	d := Document{Owner: o, Claim: Lifetime(), Hold: unheld}
	methods := d.Methods()
	handle := func(method, operation, request string) *envelope.Outcome {
		out, err := methods[method].Handle(t.Context(), envelope.Request{RequestID: request, OperationID: operation, Body: []byte(bodies[method])})
		if err != nil {
			t.Fatal(method, err)
		}
		return out
	}
	for method := range bodies {
		operation := "once-" + method
		if out := handle(method, operation, "first"); out.Status != "ok" {
			t.Fatal(method, out)
		}
		o.asked, o.change = nil, nil
		if out := handle(method, operation, "second"); out.Status != "refused" || out.Code != "settings_document_repeated" ||
			len(o.asked) != 0 || o.change != nil {
			t.Fatal("repeated", method, out, o.asked)
		}
	}

	// The second arrives while the first is still at work.
	held := &blocked{entered: make(chan struct{}), release: make(chan struct{})}
	d = Document{Owner: held, Claim: Lifetime(), Hold: unheld}
	methods = d.Methods()
	first := make(chan *envelope.Outcome)
	go func() { first <- handle("computer.settings.document.publish", "once", "first") }()
	<-held.entered
	second := handle("computer.settings.document.publish", "once", "second")
	close(held.release)
	if out := <-first; out.Status != "ok" || second.Code != "settings_document_repeated" || held.publications.Load() != 1 {
		t.Fatal("concurrent", out, second, held.publications.Load())
	}
}

func TestRetireQuiescesTheOwner(t *testing.T) {
	o := &owner{t: t}
	if err := (&Document{Owner: o}).Retire(); err != nil || !o.quiet || !slices.Equal(o.asked, []string{"stop restores"}) {
		t.Fatal(err)
	}
}

// The owner of the authority makes a change of this route itself, once.
func TestAnAppliedChangeAnswersAsItsOwnerDid(t *testing.T) {
	revision := "7"
	o := &owner{t: t, outcome: service.Outcome{Status: service.Unknown, Code: "SETTINGS_WRITE_FAILED", SourceChanged: true}}
	d := Document{Owner: o}
	apply, err := d.Applied(wire.SettingsDocumentChange{Kind: "rename", Now: "now", Revision: &revision, Input: `{"name":"Desk"}`})
	if err != nil || o.change != nil {
		t.Fatal("asked before it was admitted", err)
	}
	recorded, err := apply(context.Background())
	if err != nil || recorded.Status != capability.RecordUnknown || recorded.Code != "SETTINGS_WRITE_FAILED" || !recorded.SourceChanged ||
		o.change == nil || *o.change.Revision != 7 {
		t.Fatal(recorded, err)
	}
	unmade := d.Announced(wire.SettingsDocumentChange{Kind: "rename", Input: `{"name":"Desk"}`})(context.Background())
	if refused, unknown := unmade(true), unmade(false); refused != "" || unknown != "HELD_HERE" {
		t.Fatal(refused, unknown)
	}
	d.Announced(wire.SettingsDocumentChange{Kind: "rename", Input: `{"name":""}`})(context.Background())(true)
	if !slices.Equal(o.asked, []string{"announce", "retract", "unknown", "retract"}) {
		t.Fatal(o.asked)
	}
	odd := "x"
	for _, body := range []wire.SettingsDocumentChange{
		{Kind: "rename", Input: `{"name":""}`}, {Kind: "none", Input: `{}`}, {Kind: "rename", Revision: &odd, Input: `{"name":"a"}`},
		{Kind: "recordCredential", Input: `{"credential":"stored"}`},
	} {
		if apply, err := d.Applied(body); err == nil || apply != nil {
			t.Fatal(body.Kind, "is read as a change")
		}
	}
}

// A settled read is one behind every change: none under way before it or after
// it, and no write that was never read back.
func TestASettledReadWaitsForWhatIsUnderWay(t *testing.T) {
	deadline := envelope.Decimal(uint64(time.Now().Add(5 * time.Second).UnixMilli()))
	body := `{"after":"0","deadlineMillis":"` + deadline + `","settled":true}`
	for name, row := range map[string]struct {
		unread   bool
		changing []bool
		settled  bool
		asked    string
	}{
		"quiet":            {false, []bool{false, false}, true, "settled"},
		"a change before":  {false, []bool{true}, false, ""},
		"a change between": {false, []bool{false, true}, false, "settled"},
		"never read back":  {true, []bool{false}, false, "settled"},
	} {
		o := &owner{t: t, unread: row.unread}
		looks := 0
		d := Document{Owner: o, Claim: Lifetime(), Changing: func() bool {
			looks++
			return looks <= len(row.changing) && row.changing[looks-1]
		}}
		outcome, _ := call(t, d, "computer.settings.document.next", "", body)
		if row.settled {
			var state wire.SettingsDocumentState
			if err := json.Unmarshal(outcome.Data, &state); err != nil || state.Sequence != "7" || state.Document == nil {
				t.Error(name, state.Sequence, err)
			}
		} else if outcome.Code != "settings_document_unsettled" {
			t.Errorf("%s: %+v", name, outcome)
		}
		if got := strings.Join(o.asked, ","); got != row.asked {
			t.Error(name, "asked", got)
		}
	}
}

// The state is the one read of this document that waits in a lane of its own.
func TestOnlyTheNextStateHasALane(t *testing.T) {
	for name, method := range (Document{}).Methods() {
		want := envelope.Lane{}
		if name == "computer.settings.document.next" {
			want = envelope.Lane{Name: "settings", Body: "SettingsDocumentNext"}
		}
		if method.Lane != want {
			t.Error(name, method.Lane)
		}
	}
}

// While an update holds the authority no record is made, and the refused one is
// asked for again under an operation of its own.
func TestAnUpdateKeepsARecordOut(t *testing.T) {
	o := &owner{t: t, outcome: service.Outcome{Status: service.Done, Document: kept(t, ""), Sequence: 3,
		Served: peer.Served{Kind: peer.ServedNone}}}
	under, held := 0, true
	d := Document{Owner: o, Claim: Lifetime(), Hold: unheld, Work: func() (func(), bool) {
		if held {
			return nil, false
		}
		under++
		return func() { under-- }, true
	}}
	const general = `{"kind":"general","now":"2026-12-25T00:00:00.000Z","input":"{\"openAtLaunch\":\"activity\",\"sidebarDefault\":\"rail\",\"activityDetail\":\"technical\"}"}`
	if _, answer := call(t, d, "computer.settings.document.change", "op-held", general); answer.Status != "refused" ||
		answer.Code == nil || *answer.Code != "AUTHORITY_CHANGE_IN_PROGRESS" || o.change != nil {
		t.Fatal(answer.Status, answer.Code)
	}
	held = false
	if _, answer := call(t, d, "computer.settings.document.change", "op-after", general); answer.Status != "done" || o.change == nil || under != 0 {
		t.Fatal(answer.Status, answer.Code, under)
	}
}
