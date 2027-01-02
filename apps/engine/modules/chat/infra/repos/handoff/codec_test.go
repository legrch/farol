package handoff

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// Max-length HTML-escaped IDs and numeric/digest bounds exercise late-stage
// metadata growth independently of the unchanged retirement payload. The
// terminal/drain remain explicit fixtures; this is no host/process witness.
func TestRepositoryRetirementBudgetReservesEveryLaterStage(t *testing.T) {
	r := cancelledRecordFixture()
	id := strings.Repeat("<", 120)
	b := &r.Publication.Binding
	b.ProfileID, b.BackendGeneration, b.BuildID, b.HostLifetimeID, b.ChildLaunchID = id, id, id, id, id
	b.ParentRoot = journal.Root{
		Device:   math.MaxUint64,
		Inode:    math.MaxUint64 - 1,
		OwnerUID: math.MaxUint32,
	}
	b.ChatRoot = journal.Root{
		Device:   math.MaxUint64,
		Inode:    math.MaxUint64,
		OwnerUID: math.MaxUint32,
	}
	r.Publication.HandoffID = id
	for index := range r.Publication.ReceiptDigest {
		r.Publication.ReceiptDigest[index] = 255
	}
	r.Receipt.PublicationDigest = r.Publication.ReceiptDigest
	w := &r.Receipt.Write
	w.Scope = journal.Scope{
		ProfileID:         id,
		BackendGeneration: id,
	}
	w.Root = b.ChatRoot
	w.PreviousRevision, w.Revision = math.MaxUint64-2, math.MaxUint64-1
	seed := w.Turns[0]
	seed.Binding = turn.TurnBinding{
		ProfileID:         id,
		BackendGeneration: id,
		OwnerID:           id,
		SessionID:         id,
		TaskID:            id,
		TaskEpoch:         math.MaxUint64,
		ParticipantID:     id,
		TurnID:            id,
		OperationID:       id,
		TurnGeneration:    math.MaxUint64,
	}
	seed.Snapshot.Identity = turn.Identity{
		ProfileID:   id,
		OwnerID:     id,
		SessionID:   id,
		TaskID:      id,
		TurnID:      id,
		OperationID: id,
		Generation:  math.MaxUint64,
	}
	seed.Snapshot.Result.ID = id
	w.Turns = nil
	var oversized handoff.Record
	for index := 0; index < turn.MaxRequests; index++ {
		v := seed
		unique := strings.Repeat("<", 116) + fmt.Sprintf("%04d", index)
		v.Binding.OperationID, v.Binding.TurnID = unique, unique
		v.Snapshot.Identity.OperationID, v.Snapshot.Identity.TurnID = unique, unique
		v.AcknowledgedRevision = math.MaxUint64 - 2 - uint64(index)
		w.Turns = append(w.Turns, v)
		raw, err := json.Marshal(stored(r).Receipt.Write)
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) > 1024*1024 {
			oversized = handoff.CopyRecord(r)
			w.Turns = w.Turns[:len(w.Turns)-1]
			break
		}
	}
	if oversized.Receipt.Write.Turns == nil {
		t.Fatal("fixture never reached retirement budget")
	}
	raw, err := json.Marshal(stored(r).Receipt.Write)
	if err != nil || len(raw) < 1024*1024-16384 {
		t.Fatal("fixture is not near retirement budget", len(raw), err)
	}
	repositoryRoundtrip(t, r, true)
	d := &memoryDisk{}
	repository := repoFixture(d)
	repository.owner.roots = Roots{
		ProfileID: b.ProfileID,
		Parent:    Root{Identity: b.ParentRoot},
		Chat:      Root{Identity: b.ChatRoot},
	}
	if _, err := repository.DigestHandoff(oversized); !errors.Is(err, Invalid) {
		t.Fatal("oversize digest admitted", err)
	}
	if h, err := repository.PublishHandoff(context.Background(), repoport.HandoffParams{
		PriorDigest: [32]byte{},
		Record:      oversized,
	}); h != nil || !errors.Is(err, Invalid) || d.calls != 0 {
		t.Fatal("oversize retirement published", err, d.calls)
	}
}

func TestCodecNeverDispatchedRejectsUnsafePersistedProjection(t *testing.T) {
	r := cancelledRecordFixture()
	// Marshal bypasses encode's pre-publication policy to exercise decode itself.
	r.Receipt.Write.Turns[0].Snapshot.SendIntent = true
	raw, err := json.Marshal(stored(r))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decode(raw); err == nil {
		t.Fatal("unsafe persisted cancellation decoded")
	}
	d := &memoryDisk{records: [][]byte{raw}}
	if head, err := repoFixture(d).LoadHandoff(context.Background()); head != nil || !errors.Is(err, Unknown) {
		t.Fatal("unsafe persisted cancellation minted known head", err)
	}
	if d.calls != 0 {
		t.Fatal("bad stored receipt was repaired")
	}
}

func TestCodecRejectsNoncanonicalAndClosedUnknown(t *testing.T) {
	raw, err := encode(recordFixture())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{nil, []byte("null"), append(append([]byte{}, raw...), byte(' ')), append(append([]byte{}, raw...), raw...), append([]byte(`{"Version":1,`), raw[1:]...), append([]byte(`{"Unknown":true,`), raw[1:]...), []byte(`{"Version":99}`), make([]byte, maxBytes+1), []byte{255}} {
		if _, err := decode(bad); err == nil {
			t.Fatal("noncanonical bytes accepted")
		}
	}
	got, err := decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	canonical, _ := encode(got)
	digest := sha256.Sum256(canonical)
	if digest != sha256.Sum256(raw) {
		t.Fatal("canonical head mismatch")
	}
}

// The stored record of each stage: ACK, terminal and consumption appear as null
// until reached, and a retained turn keeps every witness.
func TestHandoffRecordGoldenBytes(t *testing.T) {
	const captured, consumed = `{"Version":1,"Stage":"ORIGIN_CAPTURED","Origin":"LIVE_OWNER_CALLBACK","Publication":{"Binding":{"ProfileID":"profile","BackendGeneration":"generation-1","BuildID":"build","HostLifetimeID":"host-1","ChildLaunchID":"child-1","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":3,"OwnerUID":501}},"HandoffID":"handoff-1","ReceiptDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"Receipt":{"Write":{"Scope":{"ProfileID":"profile","BackendGeneration":"generation-1"},"Root":{"Device":1,"Inode":3,"OwnerUID":501},"PreviousRevision":0,"Revision":1,"Turns":[]},"PublicationDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"ACK":null,"Terminal":null,"Consumption":null}`, `{"Version":1,"Stage":"SUCCESSOR_CONSUMED","Origin":"LIVE_OWNER_CALLBACK","Publication":{"Binding":{"ProfileID":"profile","BackendGeneration":"generation-1","BuildID":"build","HostLifetimeID":"host-1","ChildLaunchID":"child-1","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":3,"OwnerUID":501}},"HandoffID":"handoff-1","ReceiptDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"Receipt":{"Write":{"Scope":{"ProfileID":"profile","BackendGeneration":"generation-1"},"Root":{"Device":1,"Inode":3,"OwnerUID":501},"PreviousRevision":3,"Revision":4,"Turns":[{"Binding":{"ProfileID":"profile","BackendGeneration":"generation-1","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":1,"ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TurnGeneration":1},"Snapshot":{"Identity":{"ProfileID":"profile","OwnerID":"owner","SessionID":"session","TaskID":"task","TurnID":"turn","OperationID":"operation","Generation":1},"Phase":"cancelled","Reserved":false,"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Bound":false,"Binding":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Document":{"ProviderState":"","ViewID":"","ViewGeneration":0,"DocumentGeneration":0,"ConversationID":""}},"SendIntent":false,"Accepted":false,"DeltaCount":0,"LastSequence":0,"OutstandingCallID":"","HasResult":true,"Result":{"ID":"result","Outcome":"cancelled","Code":"NOT_DISPATCHED"},"DeliveryAcknowledged":true,"LifecycleSettled":true},"AcknowledgedRevision":3,"SettledRevision":0,"ReleasedRevision":0,"Quiescence":{"Binding":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Document":{"ProviderState":"","ViewID":"","ViewGeneration":0,"DocumentGeneration":0,"ConversationID":""}},"ResultID":"","Sequence":0,"Confirmed":false},"Disposal":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"ResultID":"","Confirmed":false}}]},"PublicationDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"ACK":{"Publication":{"Binding":{"ProfileID":"profile","BackendGeneration":"generation-1","BuildID":"build","HostLifetimeID":"host-1","ChildLaunchID":"child-1","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":3,"OwnerUID":501}},"HandoffID":"handoff-1","ReceiptDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}},"Terminal":{"Publication":{"Binding":{"ProfileID":"profile","BackendGeneration":"generation-1","BuildID":"build","HostLifetimeID":"host-1","ChildLaunchID":"child-1","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":3,"OwnerUID":501}},"HandoffID":"handoff-1","ReceiptDigest":[9,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"KnownACKDigest":[178,212,88,29,76,68,20,221,219,92,111,131,7,255,215,244,11,233,149,11,78,165,232,174,158,164,125,115,179,141,120,143],"Kind":"NORMAL_EXIT","StopMode":"GRACEFUL_STOP","ExitCode":0,"Signal":""},"Consumption":{"PreviousHostDrainConfirmed":true,"Next":{"ProfileID":"profile","BackendGeneration":"generation-2"},"NextBinding":{"ProfileID":"profile","BackendGeneration":"generation-2","BuildID":"build","HostLifetimeID":"host-2","ChildLaunchID":"child-2","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":3,"OwnerUID":501}},"AttemptID":"attempt-2"}}`
	for _, replacement := range []string{"", `,"UnknownRevision":0`} {
		changed := strings.Replace(consumed, `,"SettledRevision":0`, replacement, 1)
		if changed == consumed {
			t.Fatal("missing turn in the stored fixture")
		}
		if _, err := decode([]byte(changed)); err == nil {
			t.Fatal("accepted a missing or unknown turn field")
		}
	}
	last := nextRecord(t, nextRecord(t, nextRecord(t, cancelledRecordFixture())))
	for name, tc := range map[string]struct {
		value handoff.Record
		want  string
	}{
		"RecordCaptured": {recordFixture(), captured},
		"RecordConsumed": {last, consumed},
	} {
		got, err := encode(tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", name, got, err)
		}
		read, err := decode([]byte(tc.want))
		if err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Error(name, "record written today no longer reads", err)
		}
	}
}
