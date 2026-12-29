package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/pkg/fake"
)

// held reports whether the admission is taken by an operation.
func held(a *fake.Admission) bool {
	enters, leaves := a.Counts()
	return enters > leaves
}

type checkStoreDouble struct {
	calls      *calls
	admission  *fake.Admission
	generation uint64
	absent     bool
	err        error
}

func (c *checkStoreDouble) ApprovalGeneration(context.Context) (uint64, bool, error) {
	c.calls.add("store held=%v", held(c.admission))
	return c.generation, !c.absent, c.err
}

// verifierDouble serves one verification owner for every attachment, none
// when owner is nil, and records each lease admission and disclosure.
type verifierDouble struct {
	owner       *proofOwner
	calls       *calls
	admission   *fake.Admission
	admitErr    error
	discloseErr error
	refreshErr  error
	inspectErr  error
	inspected   *folder.VerificationInspected
}

func (v *verifierDouble) RefreshSlotApproval(_ context.Context, a parts) error {
	v.calls.add("refresh %s held=%v", a.name, held(v.admission))
	return v.refreshErr
}

func (v *verifierDouble) InspectVerification(_ context.Context, a parts, lease capability.VerificationLease, in capability.VerificationInspection) (*folder.VerificationInspected, error) {
	v.calls.add("inspect %s %s %s %s catalogue=%v turn=%s held=%v", a.name, lease.Binding().TurnID, in.WorkspaceID, in.CallID, in.Catalogue, in.Execution.TurnID, held(v.admission))
	if v.inspectErr != nil {
		return nil, v.inspectErr
	}
	if v.inspected != nil {
		return v.inspected, nil
	}
	return &folder.VerificationInspected{WorkspaceID: in.WorkspaceID, CallID: in.CallID}, nil
}

// leaseDouble is a lease the verifier admitted for the attachment name.
type leaseDouble struct {
	binding  authority.Binding
	name     string
	verifier *verifierDouble
}

func (l leaseDouble) Binding() authority.Binding { return l.binding }

// WithSnapshot is read once for each final disclosure.
func (l leaseDouble) WithSnapshot(_ context.Context, participant string, inspect func(port.AccessSnapshot) error) error {
	l.verifier.calls.add("disclose %s %s held=%v", l.name, participant, held(l.verifier.admission))
	if l.verifier.discloseErr != nil {
		return l.verifier.discloseErr
	}
	return inspect(port.AccessSnapshot{})
}

func (v *verifierDouble) AdmitVerification(_ context.Context, a parts, catalogue bool) (capability.VerificationLease, error) {
	v.calls.add("admit %s catalogue=%v held=%v", a.name, catalogue, held(v.admission))
	if v.admitErr != nil {
		return nil, v.admitErr
	}
	return leaseDouble{binding: authority.Binding{ParticipantID: "participant", TurnID: "turn"}, name: a.name, verifier: v}, nil
}

// digesterDouble digests a value as it stands, so a test names the digest of
// the evidence it holds and any other differs.
type digesterDouble struct{ err error }

func (d *digesterDouble) of(value any) (string, error) {
	if d.err != nil {
		return "", d.err
	}
	raw, err := json.Marshal(value)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), err
}

func (d *digesterDouble) ReceiptDigest(r wire.VerificationReceipt) (string, error) {
	return d.of(r)
}

func (d *digesterDouble) CatalogueReceiptDigest(r wire.CatalogueReceipt) (string, error) {
	return d.of(r)
}

// checkExecution is what the checked slot runs for.
var checkExecution = wire.Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant", TurnID: "turn", Generation: "1"}

func (v *verifierDouble) VerificationOwner(parts) capability.VerificationOwner {
	if v.owner == nil {
		return nil
	}
	return v.owner
}

type proofOwner struct {
	calls     *calls
	admission *fake.Admission
	proof     *connector.ConnectorVerification
	err       error
}

func (o *proofOwner) CheckVerificationChallenge(context.Context, [32]byte) error {
	o.calls.add("challenge held=%v", held(o.admission))
	return nil
}

func (o *proofOwner) CurrentVerification(context.Context) (*connector.ConnectorVerification, error) {
	o.calls.add("proof held=%v", held(o.admission))
	if o.err != nil || o.proof == nil {
		return nil, o.err
	}
	value := *o.proof
	return &value, nil
}

func (o *proofOwner) BeginVerification(_ context.Context, _ [32]byte, workspaceID, callID string) error {
	o.calls.add("begin %s %s held=%v", workspaceID, callID, held(o.admission))
	return nil
}

func (o *proofOwner) BeginCatalogueVerification(_ context.Context, _ [32]byte, callID string) error {
	o.calls.add("begin catalogue %s held=%v", callID, held(o.admission))
	return nil
}

func (o *proofOwner) RecordVerification(_ context.Context, _ [32]byte, observed connector.ConnectorVerification) error {
	o.calls.add("record %s %s held=%v", observed.WorkspaceID, observed.CallID, held(o.admission))
	value := observed
	o.proof = &value
	return nil
}

const (
	testParent = "parent"
	testCheck  = "11111111-1111-4111-8111-111111111111"
	testOther  = "22222222-2222-4222-8222-222222222222"
)

type checkHarness struct {
	*harness
	store    *checkStoreDouble
	verifier *verifierDouble
	owner    *proofOwner
}

// newCheckHarness opens one slot whose challenge is the digest of
// "challenge" and whose owner holds a proof when proven.
func newCheckHarness(t *testing.T, proven bool) *checkHarness {
	t.Helper()
	h := newHarness(t)
	h.binding.BuildID = digestOf("build")
	h.transport.endpoint.Binding = h.binding
	c := &checkHarness{harness: h, store: &checkStoreDouble{calls: h.calls, admission: h.admission, generation: 3}}
	c.owner = &proofOwner{calls: h.calls, admission: h.admission}
	c.verifier = &verifierDouble{owner: c.owner, calls: h.calls, admission: h.admission}
	h.service.checks, h.service.verifier = c.store, c.verifier
	c.slot().challengeDigest = digestOf("challenge")
	if proven {
		c.prove()
	}
	h.calls.take()
	return c
}

func (c *checkHarness) slot() *Slot[parts] {
	if c.service.current == nil {
		slot := c.started("first", func(ctx context.Context) { <-ctx.Done() })
		slot.opened.Execution = checkExecution
		return slot
	}
	return c.service.current
}

func (c *checkHarness) prove() {
	var challenge [32]byte
	copy(challenge[:], mustHex(digestOf("challenge")))
	c.owner.proof = &connector.ConnectorVerification{ChallengeDigest: challenge, WorkspaceID: "work", CallID: "call"}
}

func digestOf(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func mustHex(value string) []byte {
	raw, err := hex.DecodeString(value)
	if err != nil {
		panic(err)
	}
	return raw
}

func (c *checkHarness) proofDigest() string {
	raw, err := json.Marshal(c.owner.proof)
	if err != nil {
		c.t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// scope is a valid scope of mode naming the current slot's endpoint.
func (c *checkHarness) scope(mode check.Mode, checkID string) check.Scope {
	c.t.Helper()
	b := c.binding
	scope := check.Scope{Mode: mode, ScopeDigest: digestOf("scope"), BuildID: b.BuildID, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeID,
		ConnectorGeneration: b.ConnectorGeneration, ComputerGeneration: "3", TunnelID: "tunnel", AppName: "app", WorkspaceID: "work",
		ChallengeDigest: digestOf("challenge"), Model: "temporary-instant", PromptDigest: digestOf("prompt"), DocumentDigest: digestOf("document")}
	if mode == check.Status {
		scope.CheckID, scope.AttachmentDigest = checkID, digestOf("none")
		if c.owner.proof != nil {
			scope.AttachmentDigest = c.proofDigest()
		}
	} else {
		scope.Challenge = "challenge"
	}
	if !check.ValidScope(scope) {
		c.t.Fatalf("invalid scope %+v", scope)
	}
	return scope
}

func (c *checkHarness) state() string {
	slot := c.service.current
	if slot == nil {
		return "no slot"
	}
	return fmt.Sprintf("parent=%q expected=%q ack=%q send=%v", slot.checkParentID, slot.expectedStatusCheckID, slot.statusCheckID, slot.statusSendRecorded)
}

func (c *checkHarness) arm(parent, checkID string) {
	c.t.Helper()
	mode := check.Status
	if checkID == "" {
		mode = check.Bootstrap
	}
	if _, err := c.service.ArmCheck(context.Background(), ArmCheckCommand{ParentID: parent, CheckID: checkID, Scope: c.scope(mode, checkID)}); err != nil {
		c.t.Fatal(err)
	}
	c.calls.take()
}

// unadmitted requires call to return without entering the admission.
func (c *checkHarness) unadmitted(call func() error) error {
	c.t.Helper()
	before, _ := c.admission.Counts()
	err := call()
	if after, _ := c.admission.Counts(); after != before {
		c.t.Fatal("the call took the admission")
	}
	return err
}

// waits requires call to wait for the held admission and returns its error
// after release.
func (c *checkHarness) waits(call func() error) error {
	c.t.Helper()
	c.admission.Hold()
	done := make(chan error, 1)
	go func() { done <- call() }()
	bound, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	if err := c.admission.AwaitWaiting(bound, 1); err != nil {
		c.t.Fatal("the call did not wait for the admission", err)
	}
	c.admission.Release()
	return <-done
}

// scopeVariations each change exactly one field of a valid Status scope
// and keep it valid. Mode, Model, Challenge and CheckID are not varied:
// another mode is another path, another model or a challenge is an invalid
// Status scope, and another check ID has its own rows.
var scopeVariations = []struct {
	field string
	vary  func(*check.Scope)
}{
	{"ScopeDigest", func(s *check.Scope) { s.ScopeDigest = digestOf("other scope") }},
	{"BuildID", func(s *check.Scope) { s.BuildID = digestOf("other build") }},
	{"BackendGeneration", func(s *check.Scope) { s.BackendGeneration = "other" }},
	{"RuntimeID", func(s *check.Scope) { s.RuntimeID = "other" }},
	{"ConnectorGeneration", func(s *check.Scope) { s.ConnectorGeneration = "other" }},
	{"ComputerGeneration", func(s *check.Scope) { s.ComputerGeneration = "4" }},
	{"TunnelID", func(s *check.Scope) { s.TunnelID = "other" }},
	{"AppName", func(s *check.Scope) { s.AppName = "other" }},
	{"WorkspaceID", func(s *check.Scope) { s.WorkspaceID = "other" }},
	{"WorkspaceID", func(s *check.Scope) { s.WorkspaceID = "" }},
	{"ChallengeDigest", func(s *check.Scope) { s.ChallengeDigest = digestOf("other challenge") }},
	{"AttachmentDigest", func(s *check.Scope) { s.AttachmentDigest = digestOf("other attachment") }},
	{"PromptDigest", func(s *check.Scope) { s.PromptDigest = digestOf("other prompt") }},
	{"DocumentDigest", func(s *check.Scope) { s.DocumentDigest = digestOf("other document") }},
	{"DocumentDigest", func(s *check.Scope) { s.DocumentDigest = "" }},
}

func TestNewKeepsTheCheckPorts(t *testing.T) {
	h := newHarness(t)
	d := h.dependencies(h.lifetime, func() {})
	store, verifier := &checkStoreDouble{}, &verifierDouble{}
	d.Checks, d.Verifier = store, verifier
	s, err := New(d)
	if err != nil || s.checks != store || s.verifier != verifier {
		t.Fatal("check ports", err)
	}
}
