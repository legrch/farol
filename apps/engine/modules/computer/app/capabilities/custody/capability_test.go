package custody

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/tests/support/changes"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

const (
	folder   = "11111111-1111-4111-8111-111111111111"
	tunnel   = "tunnel_fixture"
	firstKey = "fixture-runtime-key-first-000000"
	otherKey = "fixture-runtime-key-other-000000"
)

var (
	build     = strings.Repeat("c", 64)
	runtimeID = strings.Repeat("1", 64)
)

// ready is a document with a ready runtime.
func ready(t *testing.T) *document.Object {
	t.Helper()
	text := strings.NewReplacer("#W", folder, "#T", tunnel, "#B", build, "#R", runtimeID).Replace(`{
"revision":7,
"computer":{"generation":3,"workspaces":[{"workspaceId":"#W"}]},
"connectors":{"secureMcp":{"generation":2,"profile":"farol","tunnelId":"#T","tunnelClient":{"protocol":"p"},"credential":"stored",
 "chatgptApp":{"name":"Farol","tunnelId":"#T","connectorGeneration":2},
 "runtime":{"state":"ready","runtimeGeneration":"#R","computerGeneration":3,"buildId":"#B","connectorGeneration":2,"observedAt":"t"},
 "confirmed":null}},
"setup":{"computer":{"verified":{"configRevision":3,"workspaceId":"#W"}},
 "connect":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","needsAction":null,"unavailable":null,"outcomeUnknown":false}}}`)
	value, err := document.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	object, _ := value.(*document.Object)
	return object
}

// fake is every owner around the capability: an in-memory record that applies the
// real rules, and the key as scripted.
type fake struct {
	document      *document.Object
	calls         []string
	answers       map[string]connector.RecordStatus
	sourceChanged bool
	stored        bool
	key           string
	storeErr      error
	statusErr     error
	beforeStore   func()
	afterStore    func()
	running       bool
	unresolved    bool
	left          bool
	onAbsent      func()
	swept         int
	sweepErr      error
	refusal       string
	reserved      int
}

func (f *fake) Current(context.Context) *document.Object { return f.document }

// events names each change of the key.
var events = map[string]string{
	"beginCredential":    "begin",
	"completeCredential": "complete",
	"releaseCredential":  "release",
	"recordCredential":   "credential",
	"selectTunnel":       "tunnel",
}

// Record applies the change unless an answer is scripted for the call, which
// then leaves the document as it was.
func (f *fake) Record(_ context.Context, change request.Change) connector.Recorded {
	call := events[change.Kind]
	f.calls = append(f.calls, call)
	if status, scripted := f.answers[call]; scripted {
		return connector.Recorded{
			Status:        status,
			Code:          "SETTINGS_WRITE_FAILED",
			Document:      f.document,
			SourceChanged: f.sourceChanged,
		}
	}
	next, err := changes.Over(change, f.document)
	if err != nil {
		return connector.Recorded{
			Status:   connector.RecordRefused,
			Code:     err.Error(),
			Document: f.document,
		}
	}
	f.document = next
	return connector.Recorded{
		Status:   connector.RecordDone,
		Document: next,
	}
}

func (f *fake) HasCredential() (bool, error) { return f.stored, f.statusErr }
func (f *fake) SweepCredentials() error      { f.swept++; return f.sweepErr }
func (f *fake) DigestCredential() (*string, error) {
	f.calls = append(f.calls, "digest")
	if f.statusErr != nil || !f.stored {
		return nil, f.statusErr
	}
	value := connector.NewSecret(f.key).Digest()
	return &value, nil
}
func (f *fake) SaveCredential(value connector.Secret) error {
	f.calls = append(f.calls, "store")
	if f.beforeStore != nil {
		f.beforeStore()
	}
	if f.storeErr == nil {
		f.key, f.stored = value.Reveal(), true
	}
	if f.afterStore != nil {
		f.afterStore()
	}
	return f.storeErr
}

// ReserveKeyChange is the authority owner: refusal, where set, is its answer.
func (f *fake) ReserveKeyChange(context.Context) *capabilityport.ReserveKeyChangeResult {
	if f.refusal != "" {
		return &capabilityport.ReserveKeyChangeResult{
			Recorded: connector.Recorded{
				Status: connector.RecordRefused,
				Code:   f.refusal,
			},
		}
	}
	f.reserved++
	return &capabilityport.ReserveKeyChangeResult{
		Release:  func() { f.reserved-- },
		Recorded: connector.Recorded{Status: connector.RecordDone},
	}
}

func (f *fake) State() connector.Process {
	return connector.Process{
		Running:    f.running,
		Unresolved: f.unresolved,
	}
}

// ended is the proof that no client of an earlier core runs.
func (f *fake) ended(context.Context) error {
	if f.onAbsent != nil {
		f.onAbsent()
	}
	if f.left {
		return errors.New("a client was left")
	}
	return nil
}

func composed(t *testing.T) (*Capability, *fake) {
	f := &fake{
		document: ready(t),
		answers:  map[string]connector.RecordStatus{},
		stored:   true,
		key:      firstKey,
	}
	return serve(f), f
}

// serve is the owner of one process over what the fake holds.
func serve(f *fake) *Capability {
	return New(Deps{
		Authority: f,
		Records:   f,
		Keys:      f,
		Process:   f,
		Display:   unseen{},
		Tunnel:    clientExit(f.ended),
	})
}

// recovery is what the owner can still settle, asked between two commands.
func recovery(t *testing.T, s *Capability) *connector.KeyRecovery {
	t.Helper()
	return s.owned(context.Background()).recovery()
}

func TestComposingTheServiceReadsAndWritesNothing(t *testing.T) {
	s, f := composed(t)
	if held := recovery(t, s); held != nil || len(f.calls) != 0 {
		t.Fatal(held, f.calls)
	}
}

// Setup is what a request says of the recovery it settles; nil says nothing.
type Setup struct {
	Recovery *connector.KeyRecovery
}

func asked(tunnelID string, key *connector.Secret, setup *Setup) capabilityport.ChangeParams {
	keyRequest := capabilityport.ChangeParams{
		TunnelID: tunnelID,
		Key:      key,
	}
	if setup != nil {
		keyRequest.Named, keyRequest.Recovery = true, setup.Recovery
	}
	return keyRequest
}

func configure(t *testing.T, s *Capability, key string, setup *Setup) capabilityport.KeyAnswer {
	t.Helper()
	var secret *connector.Secret
	if key != "" {
		value := connector.NewSecret(key)
		secret = &value
	}
	return s.Change(context.Background(), asked(tunnel, secret, setup))
}

func want(t *testing.T, out capabilityport.KeyAnswer, status connector.RecordStatus, code string) {
	t.Helper()
	if out.Status != status || out.Code != code {
		t.Fatalf("answered %d %q, want %d %q", out.Status, out.Code, status, code)
	}
}

func fenced(f *fake) bool { return f.document.Flag("setup.connect.outcomeUnknown") }

// newKey is what the owner enters after the change that left the fence.
const newKey = "fixture-runtime-key-new-00000000"

// standing names the fence the document shows, as the window does.
func standing(f *fake) *Setup {
	return &Setup{Recovery: &connector.KeyRecovery{
		Generation: f.document.Count("connectors.secureMcp.generation"),
		Revision:   f.document.Count("revision"),
	}}
}

// killed runs a key change whose process ends where hook panics.
func killed(t *testing.T, s *Capability) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("the change was not cut off")
		}
	}()
	configure(t, s, otherKey, nil)
}

// lost is a key change of a process that is gone: the document stands fenced
// and nobody retains anything.
func lost(t *testing.T) *fake {
	t.Helper()
	s, f := composed(t)
	f.storeErr = errors.New("rename")
	want(t, configure(t, s, otherKey, nil), connector.RecordUnknown, "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN")
	f.storeErr, f.calls = nil, nil
	return f
}

func TestARetainedReleaseLastsWhileTheDocumentStaysFenced(t *testing.T) {
	s, f := composed(t)
	f.storeErr, f.answers["release"] = errors.Join(repoport.CredentialKept), connector.RecordUnknown
	configure(t, s, otherKey, nil)
	held := recovery(t, s)
	if held == nil || held.TunnelID != nil || held.Generation != 3 || held.Revision != 8 {
		t.Fatal(held)
	}
	fenced := f.document
	for label, moved := range map[string]func(){
		"revision":   func() { f.document = fenced.With("revision", uint64(9)) },
		"generation": func() { f.document = fenced.With("connectors.secureMcp.generation", uint64(4)) },
		"released":   func() { f.document = fenced.With("setup.connect.outcomeUnknown", false) },
		"unshown":    func() { f.document = nil },
	} {
		s.retain(&retained{
			generation: 3,
			revision:   8,
		})
		f.document = fenced
		if recovery(t, s) == nil {
			t.Fatal(label, "was dropped early")
		}
		moved()
		if recovery(t, s) != nil {
			t.Fatal(label, "kept")
		}
		f.document = fenced
		if recovery(t, s) != nil {
			t.Fatal(label, "came back")
		}
	}
}

func TestASourceThatMovedOnDropsTheSettlement(t *testing.T) {
	s, f := composed(t)
	f.answers["complete"], f.sourceChanged = connector.RecordRefused, true
	if out := configure(t, s, otherKey, nil); out.Recovery != nil || out.Status != connector.RecordUnknown {
		t.Fatal(out.Status, out.Recovery)
	}
}

func TestRecoveryAnswersWhileAKeyChangeIsUnderWay(t *testing.T) {
	s, f := composed(t)
	f.beforeStore = func() {
		if recovery(t, s) != nil {
			t.Error("nothing is retained yet")
		}
	}
	configure(t, s, otherKey, nil)
}

func TestUnknownShowsTheCurrentDocument(t *testing.T) {
	s, _ := composed(t)
	got := s.unknown(t.Context(), "unknown")
	if got.Status != connector.RecordUnknown || got.Code != "unknown" || got.Document != s.deps.Records.Current(t.Context()) {
		t.Fatal(got)
	}
}

type presentations struct {
	latest  *connector.KeyRecovery
	changes int
}

func (p *presentations) ShowRecovery(value *connector.KeyRecovery) {
	p.latest = value
	p.changes++
}

func TestCustodyPublishesInSettlementOrder(t *testing.T) {
	s, f := composed(t)
	shown := &presentations{}
	s.deps.Display = shown
	f.answers["complete"] = connector.RecordRefused
	configure(t, s, otherKey, nil)
	if shown.latest == nil || shown.latest.TunnelID == nil || *shown.latest.TunnelID != tunnel {
		t.Fatal("missing completion")
	}
	*shown.latest.TunnelID = "changed"
	if *recovery(t, s).TunnelID != tunnel {
		t.Fatal("the view changed custody")
	}
	f.document = f.document.With("revision", uint64(9))
	if recovery(t, s) != nil || shown.latest != nil || shown.changes != 2 {
		t.Fatal("invalidation did not clear the view", shown)
	}
}

type fencedRecord struct {
	repoport.Documents
	saved *document.Object
}

func (f fencedRecord) LoadDocument() (*document.Object, error) {
	return f.saved, nil
}

func TestCustodyAndSettingsSettleBesideReaders(t *testing.T) {
	doc, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	owner := settingscap.New(settingsfixture.Complete(settingscap.Deps{Documents: fencedRecord{saved: doc.With("setup.connect.outcomeUnknown", true)}}))
	first := owner.Initialize(t.Context(), false)
	if first.Assessment.Recovery == nil {
		t.Fatal("no fence on restart")
	}
	next := first.Assessment.Recovery
	s := New(Deps{
		Records: owner,
		Display: owner,
	})
	var group sync.WaitGroup
	for range 64 {
		group.Go(func() {
			s.retain(&retained{
				generation: next.Generation,
				revision:   next.Revision,
				complete:   true,
				tunnelID:   tunnel,
			})
			s.owned(t.Context())
			s.retain(nil)
		})
		group.Go(func() {
			if shown := owner.Snapshot(t.Context()); shown.Document != first.Document || shown.Assessment.Recovery == nil {
				t.Error("lost the document or fence")
			}
		})
	}
	group.Wait()
	last := owner.Snapshot(t.Context())
	if last.Sequence <= first.Sequence || !last.Assessment.Recovery.Same(next) {
		t.Fatal("a notification was lost or reordered", last)
	}
}

type clientExit func(context.Context) error

func (f clientExit) Left(ctx context.Context) error {
	return f(ctx)
}

// unseen is a display that nobody looks at.
type unseen struct{}

func (unseen) ShowRecovery(*connector.KeyRecovery) {}
