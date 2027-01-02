package retirement

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestStoredTurnBytes(t *testing.T) {
	// These bytes were captured before the journal moved the omission rule to storage.
	const original = `{"Binding":{"ProfileID":"","BackendGeneration":"","OwnerID":"","SessionID":"","TaskID":"","TaskEpoch":0,"ParticipantID":"","TurnID":"","OperationID":"","TurnGeneration":0},"Snapshot":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Phase":"","Reserved":false,"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Bound":false,"Binding":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Document":{"ProviderState":"","ViewID":"","ViewGeneration":0,"DocumentGeneration":0,"ConversationID":""}},"SendIntent":false,"Accepted":false,"DeltaCount":0,"LastSequence":0,"OutstandingCallID":"","HasResult":false,"Result":{"ID":"","Outcome":"","Code":""},"DeliveryAcknowledged":false,"LifecycleSettled":false},"AcknowledgedRevision":1,"SettledRevision":2,"ReleasedRevision":3,"Quiescence":{"Binding":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"Document":{"ProviderState":"","ViewID":"","ViewGeneration":0,"DocumentGeneration":0,"ConversationID":""}},"ResultID":"","Sequence":0,"Confirmed":false},"Disposal":{"Reservation":{"Identity":{"ProfileID":"","OwnerID":"","SessionID":"","TaskID":"","TurnID":"","OperationID":"","Generation":0},"Ordinal":0,"Generation":0,"BackendGeneration":""},"ResultID":"","Confirmed":false}}`
	const publication = `,"ResultPublication":{"Version":3,"Root":{"Device":0,"Inode":0,"OwnerUID":0},"StorageRoot":{"Device":0,"Inode":0,"OwnerUID":0},"Digest":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0],"EncodedBytes":0}`
	const prefix = `{"Scope":{"ProfileID":"","BackendGeneration":""},"Root":{"Device":0,"Inode":0,"OwnerUID":0},"PreviousRevision":0,"Revision":0,"Turns":[`
	for _, version := range []uint32{0, 3} {
		value := journal.RetirementTurn{
			AcknowledgedRevision: 1,
			SettledRevision:      2,
			ReleasedRevision:     3,
			ResultPublication:    journal.ResultPublication{Version: version},
		}
		want := original
		if version != 0 {
			want = strings.TrimSuffix(original, "}") + publication + "}"
		}
		raw := prefix + want + "]}"
		expected := Write{Turns: []journal.RetirementTurn{value}}
		var got Write
		if err := json.Unmarshal([]byte(raw), &got); err != nil || !reflect.DeepEqual(got, expected) {
			t.Fatal(got, err)
		}
		encoded, err := json.Marshal(got)
		if err != nil || string(encoded) != raw {
			t.Fatal(string(encoded), err)
		}
		unknown := strings.Replace(raw, `"AcknowledgedRevision"`, `"Unexpected"`, 1)
		if json.Unmarshal([]byte(unknown), &got) == nil {
			t.Fatal("accepted an unknown turn field")
		}
	}
}

func TestMissingFieldsKeepTheirZeroValues(t *testing.T) {
	expected := Write{Turns: []journal.RetirementTurn{{}}}
	var got Write
	if err := json.Unmarshal([]byte(`{"Turns":[{}]}`), &got); err != nil || !reflect.DeepEqual(got, expected) {
		t.Fatal(got, err)
	}
}
