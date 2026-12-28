package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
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
	binding  peer.TaskBinding
	name     string
	verifier *verifierDouble
}

func (l leaseDouble) Binding() peer.TaskBinding { return l.binding }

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
	return leaseDouble{binding: peer.TaskBinding{ParticipantID: "participant", TurnID: "turn"}, name: a.name, verifier: v}, nil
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

func (d *digesterDouble) ReceiptDigest(r connector.VerificationReceipt) (string, error) {
	return d.of(r)
}
func (d *digesterDouble) CatalogueReceiptDigest(r connector.CatalogueReceipt) (string, error) {
	return d.of(r)
}
func (d *digesterDouble) ProofDigest(proof capability.ConnectorVerification) (string, error) {
	return d.of(proof)
}

// checkExecution is what the checked slot runs for.
var checkExecution = connector.Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant", TurnID: "turn", Generation: "1"}

func (v *verifierDouble) VerificationOwner(parts) capability.VerificationOwner {
	if v.owner == nil {
		return nil
	}
	return v.owner
}

type proofOwner struct {
	calls     *calls
	admission *fake.Admission
	proof     *capability.ConnectorVerification
	err       error
}

func (o *proofOwner) CheckVerificationChallenge(context.Context, [32]byte) error {
	o.calls.add("challenge held=%v", held(o.admission))
	return nil
}
func (o *proofOwner) CurrentVerification(context.Context) (*capability.ConnectorVerification, error) {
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
func (o *proofOwner) RecordVerification(_ context.Context, _ [32]byte, observed capability.ConnectorVerification) error {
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
	c.owner.proof = &capability.ConnectorVerification{ChallengeDigest: challenge, WorkspaceID: "work", CallID: "call"}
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
func (c *checkHarness) scope(mode connector.Mode, checkID string) connector.Scope {
	c.t.Helper()
	b := c.binding
	scope := connector.Scope{Mode: mode, ScopeDigest: digestOf("scope"), BuildID: b.BuildID, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeID,
		ConnectorGeneration: b.ConnectorGeneration, ComputerGeneration: "3", TunnelID: "tunnel", AppName: "app", WorkspaceID: "work",
		ChallengeDigest: digestOf("challenge"), Model: "temporary-instant", PromptDigest: digestOf("prompt"), DocumentDigest: digestOf("document")}
	if mode == connector.Status {
		scope.CheckID, scope.AttachmentDigest = checkID, digestOf("none")
		if c.owner.proof != nil {
			scope.AttachmentDigest = c.proofDigest()
		}
	} else {
		scope.Challenge = "challenge"
	}
	if !connector.ValidScope(scope) {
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
	mode := connector.Status
	if checkID == "" {
		mode = connector.Bootstrap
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

func TestCurrentCheckObservesTheSlotThenTheStoreThenTheProofUnderTheAdmission(t *testing.T) {
	for _, proven := range []bool{false, true} {
		c := newCheckHarness(t, proven)
		var out *CurrentCheckResult
		err := c.waits(func() error {
			var err error
			out, err = c.service.CurrentCheck(context.Background(), CurrentCheckQuery{})
			return err
		})
		want := CurrentCheckResult{Binding: c.binding, ComputerGeneration: "3", ChallengeDigest: digestOf("challenge")}
		if proven {
			want.ProofCurrent, want.ProofDigest, want.ProofWorkspaceID = true, c.proofDigest(), "work"
		}
		if err != nil || *out != want {
			t.Fatal(proven, out, err)
		}
		requireCalls(t, c.calls.take(), "refresh first held=true", "store held=true", "proof held=true")
	}
	// A verification that was begun and gave no proof is told, not refused.
	pending := newCheckHarness(t, false)
	pending.owner.err = authority.Fail(authority.VerificationUnconfirmed, "connector-owner")
	if out, err := pending.service.CurrentCheck(context.Background(), CurrentCheckQuery{}); err != nil ||
		*out != (CurrentCheckResult{Binding: pending.binding, ComputerGeneration: "3", ChallengeDigest: digestOf("challenge"), ProofUnconfirmed: true}) {
		t.Fatal(out, err)
	}
	owner, expired := errors.New("proof"), authority.Fail("AUTHORITY_EXPIRED", "connector-owner")
	for _, row := range []struct {
		name    string
		prepare func(*checkHarness)
		want    error
		calls   []string
	}{
		{"no slot", func(c *checkHarness) { c.service.current = nil }, errUnavailable, nil},
		{"closing", func(c *checkHarness) { c.slot().closing = true }, errUnavailable, nil},
		{"startup uncertain", func(c *checkHarness) { c.slot().startupUncertain = true }, errUnavailable, nil},
		{"no owner", func(c *checkHarness) { c.verifier.owner = nil }, errUnavailable, nil},
		{"no verifier", func(c *checkHarness) { c.service.verifier = nil }, errUnavailable, nil},
		{"no challenge", func(c *checkHarness) { c.slot().challengeDigest = "" }, errUnavailable, nil},
		{"no runtime", func(c *checkHarness) { c.slot().opened.Endpoint.Binding.RuntimeID = "" }, errUnavailable, nil},
		{"store failure", func(c *checkHarness) { c.store.err = errors.New("store") }, errUnavailable, []string{"refresh first held=true", "store held=true"}},
		{"approval absent", func(c *checkHarness) { c.store.absent = true }, errUnavailable, []string{"refresh first held=true", "store held=true"}},
		{"no store", func(c *checkHarness) { c.service.checks = nil }, errUnavailable, []string{"refresh first held=true"}},
		{"approval not renewed", func(c *checkHarness) { c.verifier.refreshErr = expired }, expired, []string{"refresh first held=true"}},
		{"approval expired", func(c *checkHarness) { c.owner.err = expired }, expired, []string{"refresh first held=true", "store held=true", "proof held=true"}},
		{"owner failure is unmapped", func(c *checkHarness) { c.owner.err = owner }, owner, []string{"refresh first held=true", "store held=true", "proof held=true"}},
		{"proof of another challenge", func(c *checkHarness) { c.owner.proof.ChallengeDigest = [32]byte{1} }, errUnavailable, []string{"refresh first held=true", "store held=true", "proof held=true"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			row.prepare(c)
			out, err := c.service.CurrentCheck(context.Background(), CurrentCheckQuery{})
			if !errors.Is(err, row.want) || out != nil {
				t.Fatal(out, err)
			}
			requireCalls(t, c.calls.take(), row.calls...)
		})
	}
}

// A proof that cannot be named by a digest is reported by no check.
func TestCurrentCheckRefusesAProofWithoutADigest(t *testing.T) {
	c := newCheckHarness(t, true)
	c.digests.err = errors.New("digest")
	if out, err := c.service.CurrentCheck(context.Background(), CurrentCheckQuery{}); err == nil || out != nil {
		t.Fatal("observed a proof without its digest", out)
	}
}

func TestArmCheckReadsTheStoreFirstAndReplacesTheSlotCheck(t *testing.T) {
	t.Run("status replaces an acknowledged sent check", func(t *testing.T) {
		c := newCheckHarness(t, true)
		c.arm("earlier", testOther)
		c.slot().statusCheckID, c.slot().statusSendRecorded = testOther, true
		err := c.waits(func() error {
			_, err := c.service.ArmCheck(context.Background(), ArmCheckCommand{ParentID: testParent, CheckID: testCheck, Scope: c.scope(connector.Status, testCheck)})
			return err
		})
		if err != nil || c.state() != `parent="parent" expected="11111111-1111-4111-8111-111111111111" ack="" send=false` {
			t.Fatal(err, c.state())
		}
		requireCalls(t, c.calls.take(), "store held=true", "proof held=true")
	})
	t.Run("bootstrap clears the expectation", func(t *testing.T) {
		c := newCheckHarness(t, false)
		c.slot().expectedStatusCheckID, c.slot().statusCheckID, c.slot().statusSendRecorded, c.slot().checkParentID = testOther, testOther, true, "earlier"
		if _, err := c.service.ArmCheck(context.Background(), ArmCheckCommand{ParentID: testParent, Scope: c.scope(connector.Bootstrap, "")}); err != nil ||
			c.state() != `parent="parent" expected="" ack="" send=false` {
			t.Fatal(err, c.state())
		}
	})
	t.Run("before the admission", func(t *testing.T) {
		for name, change := range map[string]func(*ArmCheckCommand){
			"invalid scope":      func(cmd *ArmCheckCommand) { cmd.Scope.Model = "other" },
			"no document digest": func(cmd *ArmCheckCommand) { cmd.Scope.DocumentDigest = "" },
			"no parent":          func(cmd *ArmCheckCommand) { cmd.ParentID = "" },
		} {
			c := newCheckHarness(t, true)
			cmd := ArmCheckCommand{ParentID: testParent, CheckID: testCheck, Scope: c.scope(connector.Status, testCheck)}
			change(&cmd)
			err := c.unadmitted(func() error { _, err := c.service.ArmCheck(context.Background(), cmd); return err })
			if !errors.Is(err, errUnavailable) || len(c.calls.take()) != 0 {
				t.Fatal(name, err)
			}
		}
	})
	owner := errors.New("pending")
	storeOnly, both := []string{"store held=true"}, []string{"store held=true", "proof held=true"}
	for _, row := range []struct {
		name    string
		proven  bool
		mode    connector.Mode
		prepare func(c *checkHarness, cmd *ArmCheckCommand)
		want    error
		calls   []string
	}{
		{"store failure", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.store.err = errors.New("store") }, errUnavailable, storeOnly},
		{"approval absent", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.store.absent = true }, errUnavailable, storeOnly},
		{"other generation", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.ComputerGeneration = "4" }, errUnavailable, storeOnly},
		{"no slot", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.service.current = nil }, errUnavailable, storeOnly},
		{"closing", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.slot().closing = true }, errUnavailable, storeOnly},
		{"startup uncertain", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.slot().startupUncertain = true }, errUnavailable, storeOnly},
		{"no owner", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.verifier.owner = nil }, errUnavailable, storeOnly},
		{"same parent", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.slot().checkParentID = testParent }, errUnavailable, storeOnly},
		{"other check ID", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.CheckID = testOther }, errUnavailable, storeOnly},
		{"other challenge", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.ChallengeDigest = digestOf("other") }, errUnavailable, storeOnly},
		{"other build", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.BuildID = digestOf("other") }, errUnavailable, storeOnly},
		{"other backend generation", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.BackendGeneration = "other" }, errUnavailable, storeOnly},
		{"other runtime", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.RuntimeID = "other" }, errUnavailable, storeOnly},
		{"other connector generation", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.ConnectorGeneration = "8" }, errUnavailable, storeOnly},
		{"owner failure is unmapped", true, connector.Status, func(c *checkHarness, _ *ArmCheckCommand) { c.owner.err = owner }, owner, both},
		{"status without proof", false, connector.Status, func(*checkHarness, *ArmCheckCommand) {}, errUnavailable, both},
		{"other attachment", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.AttachmentDigest = digestOf("other") }, errUnavailable, both},
		{"other workspace", true, connector.Status, func(_ *checkHarness, cmd *ArmCheckCommand) { cmd.Scope.WorkspaceID = "other" }, errUnavailable, both},
		{"bootstrap with proof", true, connector.Bootstrap, func(*checkHarness, *ArmCheckCommand) {}, errUnavailable, both},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, row.proven)
			id := testCheck
			if row.mode == connector.Bootstrap {
				id = ""
			}
			cmd := ArmCheckCommand{ParentID: testParent, CheckID: id, Scope: c.scope(row.mode, id)}
			row.prepare(c, &cmd)
			before := c.state()
			if _, err := c.service.ArmCheck(context.Background(), cmd); !errors.Is(err, row.want) || c.state() != before {
				t.Fatal(err, c.state())
			}
			requireCalls(t, c.calls.take(), row.calls...)
		})
	}
}

func TestRecordCheckSendRecordsOnlyTheArmedCheckOfTheBoundParent(t *testing.T) {
	c := newCheckHarness(t, true)
	c.arm(testParent, testCheck)
	before, armed := c.state(), c.slot().checkScope
	if armed != c.scope(connector.Status, testCheck) {
		t.Fatal("the armed scope is not kept", armed)
	}
	if err := c.unadmitted(func() error {
		_, err := c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{Scope: connector.Scope{Mode: connector.Bootstrap}})
		return err
	}); err != nil || c.state() != before || c.slot().checkScope != armed {
		t.Fatal("bootstrap", err)
	}
	invalid := c.scope(connector.Status, testCheck)
	invalid.Model = "other"
	for name, cmd := range map[string]RecordCheckSendCommand{
		"invalid scope": {ParentID: testParent, Scope: invalid},
		"no parent":     {Scope: c.scope(connector.Status, testCheck)},
	} {
		if err := c.unadmitted(func() error { _, err := c.service.RecordCheckSend(context.Background(), cmd); return err }); !errors.Is(err, errUnavailable) || c.slot().checkScope != armed {
			t.Fatal(name, err)
		}
	}
	for name, cmd := range map[string]RecordCheckSendCommand{
		"other parent": {ParentID: "other", Scope: c.scope(connector.Status, testCheck)},
		"other check":  {ParentID: testParent, Scope: c.scope(connector.Status, testOther)},
	} {
		if _, err := c.service.RecordCheckSend(context.Background(), cmd); !errors.Is(err, errUnavailable) || c.state() != before || c.slot().checkScope != armed {
			t.Fatal(name, err, c.state())
		}
	}
	for name, mark := range map[string]func(*Slot[parts], bool){
		"closing":           func(s *Slot[parts], v bool) { s.closing = v },
		"startup uncertain": func(s *Slot[parts], v bool) { s.startupUncertain = v },
	} {
		mark(c.slot(), true)
		_, err := c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{ParentID: testParent, Scope: c.scope(connector.Status, testCheck)})
		mark(c.slot(), false)
		if !errors.Is(err, errUnavailable) || c.state() != before || c.slot().checkScope != armed {
			t.Fatal(name, err)
		}
	}
	scope := c.scope(connector.Status, testCheck)
	err := c.waits(func() error {
		_, err := c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{ParentID: testParent, Scope: scope})
		return err
	})
	if err != nil || c.state() != `parent="parent" expected="11111111-1111-4111-8111-111111111111" ack="" send=true` || len(c.calls.take()) != 0 || c.slot().checkScope != armed {
		t.Fatal(err, c.state())
	}
	slot := c.slot()
	c.service.current = nil
	if _, err = c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{ParentID: testParent, Scope: scope}); !errors.Is(err, errUnavailable) {
		t.Fatal("no slot", err)
	}
	c.service.current = slot
}

func TestConfirmCheckReturnsTheCorrelationOfTheAcknowledgedCheck(t *testing.T) {
	confirmed := func(c *checkHarness) {
		c.arm(testParent, testCheck)
		c.slot().statusCheckID = testCheck
	}
	t.Run("status", func(t *testing.T) {
		c := newCheckHarness(t, true)
		confirmed(c)
		before := c.state()
		var out *ConfirmCheckResult
		err := c.waits(func() error {
			var err error
			out, err = c.service.ConfirmCheck(context.Background(), ConfirmCheckQuery{ParentID: testParent, Scope: c.scope(connector.Status, testCheck)})
			return err
		})
		want, _ := connector.CheckCorrelation(testParent, digestOf("scope"), testCheck, c.proofDigest(), c.binding.RuntimeID)
		if err != nil || out.Digest != want || c.state() != before {
			t.Fatal(out, err)
		}
		requireCalls(t, c.calls.take(), "store held=true", "proof held=true")
	})
	t.Run("bootstrap", func(t *testing.T) {
		c := newCheckHarness(t, false)
		c.arm(testParent, "")
		c.prove()
		out, err := c.service.ConfirmCheck(context.Background(), ConfirmCheckQuery{ParentID: testParent, Scope: c.scope(connector.Bootstrap, "")})
		want, _ := connector.CheckCorrelation(testParent, digestOf("scope"), "", c.proofDigest(), c.binding.RuntimeID)
		if err != nil || out.Digest != want {
			t.Fatal(out, err)
		}
	})
	t.Run("before the admission", func(t *testing.T) {
		c := newCheckHarness(t, true)
		for name, change := range map[string]func(*connector.Scope){
			"invalid scope":      func(s *connector.Scope) { s.Model = "other" },
			"no document digest": func(s *connector.Scope) { s.DocumentDigest = "" },
		} {
			scope := c.scope(connector.Status, testCheck)
			change(&scope)
			if err := c.unadmitted(func() error {
				_, err := c.service.ConfirmCheck(context.Background(), ConfirmCheckQuery{ParentID: testParent, Scope: scope})
				return err
			}); !errors.Is(err, errUnavailable) {
				t.Fatal(name, err)
			}
		}
	})
	storeOnly, both := []string{"store held=true"}, []string{"store held=true", "proof held=true"}
	for _, row := range []struct {
		name    string
		prepare func(c *checkHarness, q *ConfirmCheckQuery)
		calls   []string
	}{
		{"store failure", func(c *checkHarness, _ *ConfirmCheckQuery) { c.store.err = errors.New("store") }, storeOnly},
		{"other generation", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.ComputerGeneration = "4" }, storeOnly},
		{"no slot", func(c *checkHarness, _ *ConfirmCheckQuery) { c.service.current = nil }, storeOnly},
		{"closing", func(c *checkHarness, _ *ConfirmCheckQuery) { c.slot().closing = true }, storeOnly},
		{"startup uncertain", func(c *checkHarness, _ *ConfirmCheckQuery) { c.slot().startupUncertain = true }, storeOnly},
		{"other parent", func(_ *checkHarness, q *ConfirmCheckQuery) { q.ParentID = "other" }, storeOnly},
		{"other challenge", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.ChallengeDigest = digestOf("other") }, storeOnly},
		{"other build", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.BuildID = digestOf("other") }, storeOnly},
		{"other backend generation", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.BackendGeneration = "other" }, storeOnly},
		{"other runtime", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.RuntimeID = "other" }, storeOnly},
		{"other connector generation", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.ConnectorGeneration = "8" }, storeOnly},
		{"no owner", func(c *checkHarness, _ *ConfirmCheckQuery) { c.verifier.owner = nil }, storeOnly},
		{"owner failure is mapped", func(c *checkHarness, _ *ConfirmCheckQuery) { c.owner.err = errors.New("pending") }, both},
		{"no proof", func(c *checkHarness, _ *ConfirmCheckQuery) { c.owner.proof = nil }, both},
		{"other workspace", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.WorkspaceID = "other" }, storeOnly},
		{"other attachment", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.AttachmentDigest = digestOf("other") }, storeOnly},
		{"other check", func(_ *checkHarness, q *ConfirmCheckQuery) { q.Scope.CheckID = testOther }, storeOnly},
		{"bootstrap scope of the armed status check", func(c *checkHarness, q *ConfirmCheckQuery) { q.Scope = c.scope(connector.Bootstrap, "") }, storeOnly},
		{"not acknowledged", func(c *checkHarness, _ *ConfirmCheckQuery) { c.slot().statusCheckID = "" }, both},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			confirmed(c)
			q := ConfirmCheckQuery{ParentID: testParent, Scope: c.scope(connector.Status, testCheck)}
			row.prepare(c, &q)
			before := c.state()
			if out, err := c.service.ConfirmCheck(context.Background(), q); !errors.Is(err, errUnavailable) || out != nil || c.state() != before {
				t.Fatal(out, err, c.state())
			}
			requireCalls(t, c.calls.take(), row.calls...)
		})
	}
	// B-CONFIRM-SCOPE: a confirmation must name the exact armed scope. Each
	// row changes one field of the acknowledged check's scope; a missing
	// document digest refuses before the admission, any other change after
	// the Store read and before the proof is read.
	for _, row := range scopeVariations {
		t.Run("armed scope "+row.field, func(t *testing.T) {
			c := newCheckHarness(t, true)
			confirmed(c)
			q := ConfirmCheckQuery{ParentID: testParent, Scope: c.scope(connector.Status, testCheck)}
			row.vary(&q.Scope)
			before, armed := c.state(), c.slot().checkScope
			if out, err := c.service.ConfirmCheck(context.Background(), q); !errors.Is(err, errUnavailable) || out != nil || c.state() != before || c.slot().checkScope != armed {
				t.Fatal(out, err, c.state())
			}
			if q.Scope.DocumentDigest == "" {
				requireCalls(t, c.calls.take())
			} else {
				requireCalls(t, c.calls.take(), storeOnly...)
			}
		})
	}
	// B-CONFIRM-SCOPE: a Bootstrap confirmation of an armed Status check
	// whose Send is neither recorded nor acknowledged names the same parent,
	// endpoint, workspace and challenge, and is still refused.
	t.Run("bootstrap scope before acknowledgement", func(t *testing.T) {
		c := newCheckHarness(t, true)
		c.arm(testParent, testCheck)
		before, armed := c.state(), c.slot().checkScope
		if out, err := c.service.ConfirmCheck(context.Background(), ConfirmCheckQuery{ParentID: testParent, Scope: c.scope(connector.Bootstrap, "")}); !errors.Is(err, errUnavailable) || out != nil || c.state() != before || c.slot().checkScope != armed {
			t.Fatal("a Bootstrap confirmation of an armed Status check", out, err, c.state())
		}
		requireCalls(t, c.calls.take(), storeOnly...)
	})
}

func TestRetireCheckClearsTheMatchingCheckEvenOfAClosingSlot(t *testing.T) {
	const cleared = `parent="" expected="" ack="" send=false`
	retired := func(c *checkHarness) {
		c.arm(testParent, testCheck)
		c.slot().statusCheckID, c.slot().statusSendRecorded = testCheck, true
	}
	t.Run("an empty request waits for the admission", func(t *testing.T) {
		c := newCheckHarness(t, true)
		retired(c)
		before, armed := c.state(), c.slot().checkScope
		err := c.waits(func() error {
			_, err := c.service.RetireCheck(context.Background(), RetireCheckCommand{})
			return err
		})
		if !errors.Is(err, errUnavailable) || c.state() != before || c.slot().checkScope != armed {
			t.Fatal(err, c.state())
		}
	})
	for _, row := range []struct {
		name    string
		prepare func(c *checkHarness, cmd *RetireCheckCommand)
		ok      bool
	}{
		{"no slot", func(c *checkHarness, _ *RetireCheckCommand) { c.service.current = nil }, false},
		{"other parent", func(_ *checkHarness, cmd *RetireCheckCommand) { cmd.ParentID = "other" }, false},
		{"other runtime", func(_ *checkHarness, cmd *RetireCheckCommand) { cmd.Scope.RuntimeID = "other" }, false},
		{"other backend generation", func(_ *checkHarness, cmd *RetireCheckCommand) { cmd.Scope.BackendGeneration = "other" }, false},
		{"other check", func(_ *checkHarness, cmd *RetireCheckCommand) { cmd.Scope.CheckID = testOther }, false},
		{"other build", func(_ *checkHarness, cmd *RetireCheckCommand) { cmd.Scope.BuildID = "other" }, true},
		{"other connector generation", func(_ *checkHarness, cmd *RetireCheckCommand) { cmd.Scope.ConnectorGeneration = "other" }, true},
		{"closing", func(c *checkHarness, _ *RetireCheckCommand) { c.slot().closing = true }, true},
		{"startup uncertain", func(c *checkHarness, _ *RetireCheckCommand) { c.slot().startupUncertain = true }, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			retired(c)
			cmd := RetireCheckCommand{ParentID: testParent, Scope: c.scope(connector.Status, testCheck)}
			slot, armed := c.slot(), c.slot().checkScope
			if armed != cmd.Scope {
				t.Fatal("the armed scope is not kept", armed)
			}
			row.prepare(c, &cmd)
			before := c.state()
			_, err := c.service.RetireCheck(context.Background(), cmd)
			// A retirement clears the armed scope with the parent; a refusal
			// keeps it.
			if row.ok && (err != nil || c.state() != cleared || slot.checkScope != connector.Scope{}) ||
				!row.ok && (!errors.Is(err, errUnavailable) || c.state() != before || slot.checkScope != armed) {
				t.Fatal(err, c.state(), slot.checkScope)
			}
			requireCalls(t, c.calls.take())
		})
	}
}

// scopeVariations each change exactly one field of a valid Status scope
// and keep it valid. Mode, Model, Challenge and CheckID are not varied:
// another mode is another path, another model or a challenge is an invalid
// Status scope, and another check ID has its own rows.
var scopeVariations = []struct {
	field string
	vary  func(*connector.Scope)
}{
	{"ScopeDigest", func(s *connector.Scope) { s.ScopeDigest = digestOf("other scope") }},
	{"BuildID", func(s *connector.Scope) { s.BuildID = digestOf("other build") }},
	{"BackendGeneration", func(s *connector.Scope) { s.BackendGeneration = "other" }},
	{"RuntimeID", func(s *connector.Scope) { s.RuntimeID = "other" }},
	{"ConnectorGeneration", func(s *connector.Scope) { s.ConnectorGeneration = "other" }},
	{"ComputerGeneration", func(s *connector.Scope) { s.ComputerGeneration = "4" }},
	{"TunnelID", func(s *connector.Scope) { s.TunnelID = "other" }},
	{"AppName", func(s *connector.Scope) { s.AppName = "other" }},
	{"WorkspaceID", func(s *connector.Scope) { s.WorkspaceID = "other" }},
	{"WorkspaceID", func(s *connector.Scope) { s.WorkspaceID = "" }},
	{"ChallengeDigest", func(s *connector.Scope) { s.ChallengeDigest = digestOf("other challenge") }},
	{"AttachmentDigest", func(s *connector.Scope) { s.AttachmentDigest = digestOf("other attachment") }},
	{"PromptDigest", func(s *connector.Scope) { s.PromptDigest = digestOf("other prompt") }},
	{"DocumentDigest", func(s *connector.Scope) { s.DocumentDigest = digestOf("other document") }},
	{"DocumentDigest", func(s *connector.Scope) { s.DocumentDigest = "" }},
}

// B-RECORD-SCOPE: a Send record whose parent and check ID equal the armed
// check's but whose scope differs from the armed scope in exactly one field
// is refused and changes nothing, so a following argument-free status call
// on the slot's own socket acknowledges nothing. The control row records
// the Send of the exact armed scope. Another check ID is pinned by
// TestRecordCheckSendRecordsOnlyTheArmedCheckOfTheBoundParent; another
// mode records nothing.
func TestRecordCheckSendRefusesAScopeOtherThanTheArmedOne(t *testing.T) {
	rows := scopeVariations
	// Every Scope field is varied by a row or excluded in scopeVariations,
	// so a new field fails here until it is classified.
	covered := map[string]bool{"Mode": true, "Model": true, "Challenge": true, "CheckID": true}
	for _, row := range rows {
		covered[row.field] = true
	}
	fields := reflect.TypeFor[connector.Scope]()
	for i := range fields.NumField() {
		if !covered[fields.Field(i).Name] {
			t.Fatal("scope field not varied", fields.Field(i).Name)
		}
	}
	for _, row := range rows {
		t.Run(row.field, func(t *testing.T) {
			c := newCheckHarness(t, true)
			c.arm(testParent, testCheck)
			scope := c.scope(connector.Status, testCheck)
			row.vary(&scope)
			if !connector.ValidScope(scope) || scope == c.scope(connector.Status, testCheck) {
				t.Fatalf("the row does not vary one field of a valid scope: %+v", scope)
			}
			before, armed := c.state(), c.slot().checkScope
			if _, err := c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{ParentID: testParent, Scope: scope}); !errors.Is(err, errUnavailable) || c.state() != before || c.slot().checkScope != armed {
				t.Fatal("a Send of another scope was recorded", err, c.state(), c.slot().checkScope)
			}
			if out, err := c.observe(c.slot(), nil); err != nil || out.State.CheckID != nil || c.state() != before || c.slot().checkScope != armed {
				t.Fatal("an argument-free status call acknowledged the check", out, err, c.state())
			}
		})
	}
	t.Run("exact armed scope", func(t *testing.T) {
		c := newCheckHarness(t, true)
		c.arm(testParent, testCheck)
		if _, err := c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{ParentID: testParent, Scope: c.scope(connector.Status, testCheck)}); err != nil {
			t.Fatal(err)
		}
		if out, err := c.observe(c.slot(), nil); err != nil || out.State.CheckID == nil || *out.State.CheckID != testCheck ||
			c.state() != `parent="parent" expected="11111111-1111-4111-8111-111111111111" ack="11111111-1111-4111-8111-111111111111" send=true` {
			t.Fatal("the armed Send was not recorded", out, err, c.state())
		}
	})
}

// NF-1512-SCOPE: after Close and an Open of another runtime whose slot is
// armed with the same parent and check, Arm, Record, Confirm and Retire
// requests naming the closed slot's endpoint are refused and change nothing.
func TestCheckRequestsNamingAClosedSlotAreRefusedAfterReopen(t *testing.T) {
	c := newCheckHarness(t, true)
	old := c.scope(connector.Status, testCheck)
	c.arm(testParent, testCheck)
	if _, err := c.close("close", nil); err != nil {
		t.Fatal(err)
	}
	c.binding.RuntimeID = "runtime-b"
	c.transport.endpoint.Binding = c.binding
	c.slot().challengeDigest = digestOf("challenge")
	c.arm(testParent, testCheck)
	armed, armedScope := c.state(), c.slot().checkScope
	if _, err := c.service.RecordCheckSend(context.Background(), RecordCheckSendCommand{ParentID: testParent, Scope: old}); !errors.Is(err, errUnavailable) || c.state() != armed || c.slot().checkScope != armedScope {
		t.Fatal("record", err, c.state())
	}
	c.slot().statusCheckID, c.slot().statusSendRecorded = testCheck, true
	before := c.state()
	if _, err := c.service.ArmCheck(context.Background(), ArmCheckCommand{ParentID: "fresh", CheckID: testCheck, Scope: old}); !errors.Is(err, errUnavailable) {
		t.Fatal("arm", err)
	}
	if out, err := c.service.ConfirmCheck(context.Background(), ConfirmCheckQuery{ParentID: testParent, Scope: old}); !errors.Is(err, errUnavailable) || out != nil {
		t.Fatal("confirm", out, err)
	}
	if _, err := c.service.RetireCheck(context.Background(), RetireCheckCommand{ParentID: testParent, Scope: old}); !errors.Is(err, errUnavailable) {
		t.Fatal("retire", err)
	}
	if c.state() != before {
		t.Fatal("a closed slot's request changed the new slot", c.state())
	}
	current := c.scope(connector.Status, testCheck)
	if out, err := c.service.ConfirmCheck(context.Background(), ConfirmCheckQuery{ParentID: testParent, Scope: current}); err != nil || out.Digest == "" {
		t.Fatal("the new slot's own confirmation", err)
	}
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
