package custody

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	fakes "github.com/legrch/farol/pkg/fake"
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
	challenge = strings.Repeat("2", 64)
	receipt   = strings.Repeat("3", 64)
)

// ready is a document whose runtime waits for the answer to a challenge.
func ready(t *testing.T) *document.Object {
	t.Helper()
	text := strings.NewReplacer("#W", folder, "#T", tunnel, "#B", build, "#R", runtimeID, "#C", challenge).Replace(`{
"revision":7,
"computer":{"generation":3,"workspaces":[{"workspaceId":"#W"}]},
"connectors":{"secureMcp":{"generation":2,"profile":"farol","tunnelId":"#T","tunnelClient":{"protocol":"p"},"credential":"stored",
 "chatgptApp":{"name":"Farol","tunnelId":"#T","connectorGeneration":2},
 "runtime":{"state":"ready","runtimeGeneration":"#R","computerGeneration":3,"buildId":"#B","connectorGeneration":2,"observedAt":"t"},
 "challenge":{"value":"v","challengeSha256":"#C","runtimeGeneration":"#R","computerGeneration":3,"buildId":"#B","preparedAt":"t"},
 "attachment":null,"lastVerifiedAttachment":null}},
"setup":{"computer":{"verified":{"configRevision":3,"workspaceId":"#W"}},
 "connect":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false}}}`)
	value, err := document.Decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	object, _ := value.(*document.Object)
	return object
}

// fake is every owner around the service: an in-memory record that applies the
// real rules, and the key, claims and proof as scripted.
type fake struct {
	document            *document.Object
	calls               []string
	answers             map[string]connector.RecordStatus
	sourceChanged       bool
	stored              bool
	key                 string
	storeErr, statusErr error
	beforeStore         func()
	afterStore          func()
	claimed             bool
	claimedErr          error
	claimErr            error
	record              []byte
	marked              connector.AppScope
	beside              *connector.SeparateScope
	running, unresolved bool
	left                bool
	onAbsent            func()
	swept               int
	sweepErr            error
	proof               *capability.VerificationProof
	proofErr            error
	onProof             func()
	reading             func(context.Context) error
	scoped              *connector.AppScope
	admitted            func() bool
	refusal             string
	reserved            int
}

func (f *fake) Current(context.Context) *document.Object { return f.document }

// change applies the rule unless an answer is scripted for the call, which
// then leaves the document as it was.
func (f *fake) change(call string, rule func(connector.Settings) (connector.Delta, error)) connector.Recorded {
	f.calls = append(f.calls, call)
	if status, scripted := f.answers[call]; scripted {
		return connector.Recorded{Status: status, Code: "SETTINGS_WRITE_FAILED", Document: f.document, SourceChanged: f.sourceChanged}
	}
	next, err := settings.Recorded(rule)(f.document)
	if err != nil {
		return connector.Recorded{Status: connector.RecordRefused, Code: err.Error(), Document: f.document}
	}
	f.document = next
	return connector.Recorded{Status: connector.RecordDone, Document: next}
}

func (f *fake) BeginCredential(context.Context, *connector.KeyBinding) connector.Recorded {
	return f.change("begin", connector.BeginCredential)
}
func (f *fake) CompleteCredential(_ context.Context, id string, generation, revision uint64) connector.Recorded {
	return f.change("complete", func(s connector.Settings) (connector.Delta, error) {
		return connector.CompleteCredential(s, id, generation, &revision)
	})
}
func (f *fake) ReleaseCredential(_ context.Context, generation, revision uint64) connector.Recorded {
	return f.change("release", func(s connector.Settings) (connector.Delta, error) {
		return connector.ReleaseCredential(s, generation, revision)
	})
}
func (f *fake) SaveCredential(_ context.Context, credential connector.Credential) connector.Recorded {
	return f.change("credential", func(s connector.Settings) (connector.Delta, error) {
		return connector.RecordCredential(s, credential)
	})
}
func (f *fake) SaveTunnel(_ context.Context, id string) connector.Recorded {
	return f.change("tunnel", func(s connector.Settings) (connector.Delta, error) { return connector.SelectTunnel(s, id) })
}
func (f *fake) MarkPending(_ context.Context, scope connector.AppScope, separate *connector.SeparateScope) connector.Recorded {
	f.marked, f.beside = scope, separate
	return f.change("pending", func(s connector.Settings) (connector.Delta, error) {
		return connector.RecordPending(s, scope.RuntimeGeneration)
	})
}
func (f *fake) ClearPending(_ context.Context, expected connector.PendingExpectation) connector.Recorded {
	return f.change("clear", func(s connector.Settings) (connector.Delta, error) { return connector.ClearPending(s, expected) })
}
func (f *fake) Attach(_ context.Context, proof connector.AttachmentProof, scope *connector.AppScope, _ time.Time, admit func() bool) connector.Recorded {
	f.scoped, f.admitted = scope, admit
	return f.change("attach", func(s connector.Settings) (connector.Delta, error) { return connector.Attach(s, proof, "now") })
}

func (f *fake) Stored() (bool, error) { return f.stored, f.statusErr }
func (f *fake) Sweep() error          { f.swept++; return f.sweepErr }
func (f *fake) Digest() (string, bool, error) {
	f.calls = append(f.calls, "digest")
	return connector.NewSecret(f.key).Digest(), f.stored, f.statusErr
}
func (f *fake) Store(value connector.Secret) error {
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

func (f *fake) Claimed(string) (bool, error) { return f.claimed, f.claimedErr }
func (f *fake) Claim(_ string, record []byte) error {
	f.calls = append(f.calls, "claim")
	if f.claimErr == nil {
		f.record, f.claimed = record, true
	}
	return f.claimErr
}

// ReserveKeyChange is the authority owner: refusal, where set, is its answer.
func (f *fake) ReserveKeyChange(context.Context) (func(), connector.Recorded) {
	if f.refusal != "" {
		return nil, connector.Recorded{Status: connector.RecordRefused, Code: f.refusal}
	}
	f.reserved++
	return func() { f.reserved-- }, connector.Recorded{Status: connector.RecordDone}
}

func (f *fake) Running(context.Context) bool    { return f.running }
func (f *fake) Unresolved(context.Context) bool { return f.unresolved }
func (f *fake) Absent(context.Context) bool {
	if f.onAbsent != nil {
		f.onAbsent()
	}
	return !f.running && !f.unresolved && !f.left
}

func (f *fake) Proof(ctx context.Context) (*capability.VerificationProof, error) {
	f.calls = append(f.calls, "proof")
	if f.onProof != nil {
		f.onProof()
	}
	if f.reading != nil {
		if err := f.reading(ctx); err != nil {
			return nil, err
		}
	}
	return f.proof, f.proofErr
}

func service(t *testing.T) (*Service, *fake) {
	f := &fake{document: ready(t), answers: map[string]connector.RecordStatus{}, stored: true, key: firstKey}
	return serve(f), f
}

// serve is the owner of one process over what the fake holds.
func serve(f *fake) *Service {
	return New(Dependencies{Authority: f, Records: f, Keys: f, Claims: f, Process: f, Proofs: f, BuildID: build, Timers: &fakes.Timers{},
		Now:   func() time.Time { return time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC) },
		NewID: func() string { return "00000000-0000-4000-8000-0000000000aa" }})
}

func TestComposingTheServiceReadsAndWritesNothing(t *testing.T) {
	s, f := service(t)
	out, err := s.Recovery(context.Background(), RecoveryQuery{})
	if err != nil || out.Recovery != nil || len(f.calls) != 0 {
		t.Fatal(out, err, f.calls)
	}
}
