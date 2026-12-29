package session

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/pkg/fake"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func (c *checkHarness) verify(handle SlotHandle, catalogue bool, workspace, call string) (*VerifyResult, error) {
	return c.service.Verify(context.Background(), VerifyCommand{Slot: handle, Catalogue: catalogue, Challenge: "challenge", WorkspaceID: workspace, CallID: call})
}

// A first verification runs every effect under the admission in this order;
// a repeat discloses the retained proof without a new attempt or inspection.
func TestVerifyRunsTheWholeSequenceUnderTheAdmission(t *testing.T) {
	for _, catalogue := range []bool{false, true} {
		c := newCheckHarness(t, false)
		c.slot().opened.Execution.TurnID = "turn-1"
		workspace, begin, recorded := "work", "begin work call held=true", "record work call held=true"
		if catalogue {
			workspace, begin, recorded = "", "begin catalogue call held=true", "record  call held=true"
		}
		var out *VerifyResult
		err := c.waits(func() error {
			var err error
			out, err = c.verify(c.slot(), catalogue, workspace, "call")
			return err
		})
		if err != nil || out.State.Binding != c.binding || out.State.Receipt == nil && out.State.CatalogueReceipt == nil || disclosedTurn(out.State) != "turn-1" {
			t.Fatal(catalogue, out, err)
		}
		requireCalls(t, c.calls.take(), "refresh first held=true", "challenge held=true", "proof held=true", begin,
			fmt.Sprintf("admit first catalogue=%v held=true", catalogue),
			fmt.Sprintf("inspect first turn %s call catalogue=%v turn=turn-1 held=true", workspace, catalogue),
			recorded, "proof held=true", "disclose first participant held=true")
		want := connector.ConnectorVerification{Host: c.slot().host, Binding: authority.Binding{ParticipantID: "participant", TurnID: "turn"},
			ChallengeDigest: sha256.Sum256([]byte("challenge")), WorkspaceID: workspace, CallID: "call", Catalogue: catalogue}
		if *c.owner.proof != want {
			t.Fatalf("recorded %+v", *c.owner.proof)
		}
		if out, err = c.verify(c.slot(), catalogue, workspace, "later"); err != nil || out.State.ReceiptSHA256 == nil {
			t.Fatal("repeat", err)
		}
		requireCalls(t, c.calls.take(), "refresh first held=true", "challenge held=true", "proof held=true",
			fmt.Sprintf("admit first catalogue=%v held=true", catalogue), "proof held=true", "disclose first participant held=true")
	}
}

func TestVerifyRefusesBeforeAnyEffectOrStopsAtTheFailingStep(t *testing.T) {
	for _, row := range []struct {
		name    string
		prepare func(c *checkHarness) SlotHandle
	}{
		{"no slot", func(c *checkHarness) SlotHandle { slot := c.slot(); c.service.current = nil; return slot }},
		{"no handle", func(*checkHarness) SlotHandle { return nil }},
		{"another slot", func(c *checkHarness) SlotHandle { copy := *c.slot(); return &copy }},
		{"closing", func(c *checkHarness) SlotHandle { c.slot().closing = true; return c.slot() }},
		{"startup uncertain", func(c *checkHarness) SlotHandle { c.slot().startupUncertain = true; return c.slot() }},
		{"no verifier", func(c *checkHarness) SlotHandle { c.service.verifier = nil; return c.slot() }},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, false)
			handle := row.prepare(c)
			if out, err := c.verify(handle, false, "work", "call"); !errors.Is(err, errUnavailable) || out != nil {
				t.Fatal(out, err)
			}
			requireCalls(t, c.calls.take())
		})
	}
	failed := errors.New("failed")
	for _, row := range []struct {
		name    string
		prepare func(c *checkHarness)
		want    error
		calls   []string
	}{
		{"refresh", func(c *checkHarness) { c.verifier.refreshErr = failed }, failed, []string{"refresh first held=true"}},
		{"no owner", func(c *checkHarness) { c.verifier.owner = nil }, errUnavailable, []string{"refresh first held=true"}},
		{"lease", func(c *checkHarness) { c.verifier.admitErr = failed }, failed,
			[]string{"refresh first held=true", "challenge held=true", "proof held=true", "begin work call held=true", "admit first catalogue=false held=true"}},
		{"inspection", func(c *checkHarness) { c.verifier.inspectErr = failed }, failed,
			[]string{"refresh first held=true", "challenge held=true", "proof held=true", "begin work call held=true", "admit first catalogue=false held=true",
				"inspect first turn work call catalogue=false turn=turn held=true"}},
		{"disclosure", func(c *checkHarness) { c.verifier.discloseErr = failed }, failed,
			[]string{"refresh first held=true", "challenge held=true", "proof held=true", "begin work call held=true", "admit first catalogue=false held=true",
				"inspect first turn work call catalogue=false turn=turn held=true", "record work call held=true", "proof held=true", "disclose first participant held=true"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			c := newCheckHarness(t, false)
			row.prepare(c)
			if out, err := c.verify(c.slot(), false, "work", "call"); !errors.Is(err, row.want) || out != nil {
				t.Fatal(out, err)
			}
			requireCalls(t, c.calls.take(), row.calls...)
		})
	}
	for name, change := range map[string]func(*VerifyCommand){
		"other kind":      func(cmd *VerifyCommand) { cmd.Catalogue, cmd.WorkspaceID = true, "" },
		"other workspace": func(cmd *VerifyCommand) { cmd.WorkspaceID = "other" },
		"other challenge": func(cmd *VerifyCommand) { cmd.Challenge = "other" },
	} {
		t.Run("previous "+name, func(t *testing.T) {
			c := newCheckHarness(t, true)
			cmd := VerifyCommand{Slot: c.slot(), Challenge: "challenge", WorkspaceID: "work", CallID: "call"}
			change(&cmd)
			if out, err := c.service.Verify(context.Background(), cmd); !errors.Is(err, errUnavailable) || out != nil {
				t.Fatal(out, err)
			}
			requireCalls(t, c.calls.take(), "refresh first held=true", "challenge held=true", "proof held=true",
				fmt.Sprintf("admit first catalogue=%v held=true", cmd.Catalogue))
		})
	}
}

// NF-1512-SCOPE: after Close and Open, the closed slot's verification handle
// is refused before any effect even though the new slot has the same
// binding and execution; the new slot's own handle verifies.
func TestVerifyOfAClosedSlotIsRefusedAfterReopen(t *testing.T) {
	c := newCheckHarness(t, false)
	old := c.slot()
	if _, err := c.close("close", nil); err != nil {
		t.Fatal(err)
	}
	current := c.slot()
	c.calls.take()
	if old.Binding() != current.Binding() || old.Execution() != current.Execution() {
		t.Fatal("the reopened slot differs in binding or execution")
	}
	if out, err := c.verify(old, false, "work", "call"); !errors.Is(err, errUnavailable) || out != nil {
		t.Fatal(out, err)
	}
	requireCalls(t, c.calls.take())
	if out, err := c.verify(current, false, "work", "call"); err != nil || out.State.ReceiptSHA256 == nil {
		t.Fatal("the new slot's own verification", err)
	}
}

// held reports whether the admission is taken by an operation.
func held(a *fake.Admission) bool {
	enters, leaves := a.Counts()
	return enters > leaves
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

type checkHarness struct {
	*harness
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
	c := &checkHarness{harness: h}
	c.owner = &proofOwner{calls: h.calls, admission: h.admission}
	c.verifier = &verifierDouble{owner: c.owner, calls: h.calls, admission: h.admission}
	h.service.verifier = c.verifier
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
