package lifecycle

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func planRecordRaw(t *testing.T) []byte {
	t.Helper()
	_, p := fresh(t)
	source := struct {
		Scope             any
		Revision          uint64
		PublicationDigest string
	}{scope, 0, digest}
	operation := struct {
		Source                                                      any
		OperationDigest, BindingDigest, IntentDigest, WitnessDigest string
		Outcome                                                     any `json:",omitempty"`
	}{source, digest, digest, digest, digest, nil}
	extension, err := json.Marshal([]any{operation})
	if err != nil {
		t.Fatal(err)
	}
	return append(append(append([]byte{}, p.raw[:len(p.raw)-1]...), []byte(`,"plans":`)...), append(extension, '}')...)
}

func TestPlanLedgerCanonicalReservedMetadataIsRetained(t *testing.T) {
	raw := planRecordRaw(t)
	got, err := decode(raw, Limits{Bytes: 1 << 20, Records: 256})
	if err != nil {
		t.Fatalf("valid content-free original reservation rejected: %v", err)
	}
	again, err := encode(got, Limits{Bytes: 1 << 20, Records: 256})
	if err != nil || !bytes.Equal(raw, again) {
		t.Fatal("operation evidence lost", err)
	}
}

func TestPlanLedgerPlanOnlyJournalCannotQualifyAsEmpty(t *testing.T) {
	raw := planRecordRaw(t)
	got, err := inspectRecord(raw, Root{ProfileID: "profile", Device: 11, Inode: 23, OwnerUID: 501}, Limits{Bytes: 1 << 20, Records: 256})
	if err != nil {
		t.Fatalf("reserved operation inspection rejected: %v", err)
	}
	if got.EmptyFirstIncarnation {
		t.Fatal("consumed inference operation was classified as empty journal")
	}
}

// storePlan gives the owner a journal in which an earlier version reserved one
// plan operation. Nothing in production writes one any more.
func storePlan(t *testing.T, r *Repository, p *physicalFixture, operation string, outcome *PlanOutcome) planRecord {
	t.Helper()
	s := r.owner
	plan := planRecord{
		Source:          PlanHead{Scope: s.current.Scope, Revision: uint64(len(s.current.Writes)), PublicationDigest: digest},
		OperationDigest: planHash([]byte(operation)), BindingDigest: digest, IntentDigest: digest, WitnessDigest: digest, Outcome: outcome,
	}
	image := s.current
	image.Plans = []planRecord{plan}
	raw, err := encode(image, s.limits)
	if err != nil {
		t.Fatal(err)
	}
	p.raw, s.current, s.digest = raw, image, sha256.Sum256(raw)
	return plan
}

func TestPlanLedgerKeepsAStoredPlanThroughABrowserCommit(t *testing.T) {
	outcome := PlanOutcome{State: "completed", ResponseDigest: planHash([]byte("response-original")), HTTPStatus: 200}
	for _, recorded := range []*PlanOutcome{nil, &outcome} {
		r, p := fresh(t)
		plan := storePlan(t, r, p, "plan-op", recorded)
		if _, err := r.Commit(context.Background(), admissionWrite(t)); err != nil {
			t.Fatal(err)
		}
		image, err := decode(p.raw, r.owner.limits)
		if err != nil || len(image.Writes) != 1 || len(image.Plans) != 1 || !reflect.DeepEqual(image.Plans[0], plan) {
			t.Fatal("stored plan metadata lost", err)
		}
	}
}

func TestPlanLedgerStoredOperationRefusesItsReuseByTheBrowser(t *testing.T) {
	r, p := fresh(t)
	storePlan(t, r, p, "operation", nil)
	if _, err := r.Commit(context.Background(), admissionWrite(t)); !errors.Is(err, Refused) || p.replaces != 0 {
		t.Fatal("plan operation ID reused", err)
	}
}

func TestPlanLedgerInspectionAndRetirementCannotPruneConsumedOperations(t *testing.T) {
	r, p := fresh(t)
	storePlan(t, r, p, "plan-op", nil)
	view, err := inspectRecord(p.raw, Root{ProfileID: "profile", Device: 11, Inode: 23, OwnerUID: 501}, r.owner.limits)
	if err != nil || view.PlanCount != 1 || view.EmptyFirstIncarnation {
		t.Fatal(view, err)
	}
	if _, err := closedInspectionMetadata(view, scope); !errors.Is(err, Refused) {
		t.Fatal("plan-only snapshot minted closed-empty proof", err)
	}
	retirement := journal.RetirementWrite{Scope: scope, Root: fixtureRoot, Revision: 1, Turns: []journal.RetirementTurn{}}
	if receipt, err := r.Retire(context.Background(), retirement); receipt != nil || !errors.Is(err, Refused) || p.replaces != 0 {
		t.Fatal("plan metadata discarded by browser retirement", receipt, err)
	}
}
func TestPlanLedgerBoundsCanonicalAndOldBytesRemainExact(t *testing.T) {
	for _, variant := range []struct {
		version   int
		admission bool
	}{{2, false}, {2, true}, {3, false}, {3, true}} {
		r, _ := fresh(t)
		image := r.owner.current
		image.Version = variant.version
		if variant.admission {
			image.Writes = []repo.JournalWrite{admissionWrite(t)}
		}
		before, err := encode(image, r.owner.limits)
		if err != nil {
			t.Fatal(err)
		}
		var old struct {
			Root         journal.Root             `json:"root"`
			Incarnations []string                 `json:"incarnations"`
			Retirement   *journal.RetirementWrite `json:"retirement"`
			Version      int                      `json:"version"`
			Scope        journal.Scope            `json:"scope"`
			Writes       writeList                `json:"writes"`
		}
		old.Root = image.Root
		old.Incarnations = image.Incarnations
		old.Retirement = image.Retirement
		old.Version = image.Version
		old.Scope = image.Scope
		old.Writes = image.Writes
		expected, _ := json.Marshal(old)
		if !bytes.Equal(before, expected) {
			t.Fatal("unused v2/v3 image changed")
		}
		decoded, err := decode(before, r.owner.limits)
		if err != nil || len(decoded.Plans) != 0 {
			t.Fatal(err)
		}
	}
	raw := planRecordRaw(t)
	for n, alter := range []func([]byte) []byte{
		func(b []byte) []byte { return append(b, ' ') },
		func(b []byte) []byte { return bytes.Replace(b, []byte(`"plans":`), []byte(`"unrecognizedPlans":`), 1) },
		func(b []byte) []byte { return bytes.Replace(b, []byte(`"version":3`), []byte(`"version":2`), 1) },
		func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"WitnessDigest":"`+digest+`"`), []byte(`"WitnessDigest":"invalid"`), 1)
		},
		func(b []byte) []byte { return bytes.Replace(b, []byte(`"Revision":0`), []byte(`"Revision":1`), 1) },
	} {
		if _, err := decode(alter(raw), Limits{Bytes: 1 << 20, Records: 256}); !errors.Is(err, Invalid) {
			t.Fatalf("invalid metadata %d accepted: %v", n, err)
		}
	}
	image, err := decode(raw, Limits{Bytes: 1 << 20, Records: 1})
	if err != nil {
		t.Fatal(err)
	}
	image.Plans[0].Outcome = &PlanOutcome{State: "unknown", Code: "INFERENCE_TRANSPORT_UNKNOWN"}
	if _, err := encode(image, Limits{Bytes: 1 << 20, Records: 1}); !errors.Is(err, Invalid) {
		t.Fatal("a recorded outcome escaped the record bound", err)
	}
}

func TestPlanLedgerReadsOnlyClosedRemoteMetadata(t *testing.T) {
	stored := func(outcome PlanOutcome) error {
		image, err := decode(planRecordRaw(t), Limits{Bytes: 1 << 20, Records: 256})
		if err != nil {
			t.Fatal(err)
		}
		image.Plans[0].Outcome = &outcome
		raw, err := json.Marshal(image)
		if err != nil {
			t.Fatal(err)
		}
		_, err = decode(raw, Limits{Bytes: 1 << 20, Records: 256})
		return err
	}
	valid := PlanOutcome{State: "completed", ResponseDigest: digest, HTTPStatus: 200}
	if err := stored(valid); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"not_sent", "failed", "unknown"} {
		if err := stored(PlanOutcome{State: state, Code: "INFERENCE_TRANSPORT_UNKNOWN"}); err != nil {
			t.Fatal(state, err)
		}
	}
	for n, change := range []func(*PlanOutcome){
		func(v *PlanOutcome) { v.State = "suppressed" },
		func(v *PlanOutcome) { v.ResponseDigest = "raw-response-id" },
		func(v *PlanOutcome) { v.HTTPStatus = 600 },
		func(v *PlanOutcome) { v.HTTPStatus = -1 },
		func(v *PlanOutcome) { v.Code = "provider private diagnostic" },
		func(v *PlanOutcome) { v.ResponseDigest = "" },
	} {
		outcome := valid
		change(&outcome)
		if err := stored(outcome); !errors.Is(err, Invalid) {
			t.Fatal("unsafe remote metadata admitted", n, err)
		}
	}
}

func TestPlanLedgerCanonicalDuplicateNullAndPrivateFieldsAreRejected(t *testing.T) {
	raw := planRecordRaw(t)
	image, err := decode(raw, Limits{Bytes: 1 << 20, Records: 256})
	if err != nil {
		t.Fatal(err)
	}
	image.Plans = append(image.Plans, image.Plans[0])
	if _, err := encode(image, Limits{Bytes: 1 << 20, Records: 256}); !errors.Is(err, Invalid) {
		t.Fatal("duplicate operation accepted", err)
	}
	for n, bad := range [][]byte{
		bytes.Replace(raw, []byte(`,"plans":`), []byte(`,"plans":null,"plans":`), 1),
		bytes.Replace(raw, []byte(`"WitnessDigest":"`+digest+`"`), []byte(`"WitnessDigest":"`+digest+`","Text":"private response"`), 1),
		bytes.Replace(raw, []byte(`"WitnessDigest":"`+digest+`"`), []byte(`"WitnessDigest":"`+digest+`","Outcome":null`), 1),
	} {
		if _, err := decode(bad, Limits{Bytes: 1 << 20, Records: 256}); !errors.Is(err, Invalid) {
			t.Fatalf("noncanonical/private shape %d accepted: %v", n, err)
		}
	}
}
