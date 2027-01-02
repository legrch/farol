package connection

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestASessionIsShownWithItsBindingAndNothingMore(t *testing.T) {
	bound := identity.Binding{
		BuildID:             "build",
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		ConnectorGeneration: "3",
	}
	const named = `"binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"3"}`
	if session(connector.Session{}) != nil {
		t.Fatal("made up")
	}
	for want, held := range map[string]connector.Session{
		`{` + named + `,"open":true}`:                 {Binding: bound, Open: true},
		`{` + named + `,"open":false,"ended":"lost"}`: {Binding: bound, Ended: connector.EndedByLoss},
	} {
		raw, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(session(held))
		var compact bytes.Buffer
		if err != nil || json.Compact(&compact, raw) != nil || compact.String() != want {
			t.Fatal(string(raw), err)
		}
	}
}

func TestWhatIsNotThereIsAbsent(t *testing.T) {
	if attempt(nil) != nil || evidence(nil) != nil || optional("") != nil {
		t.Fatal("made up")
	}
	// The time of the next start crosses as milliseconds, absent where none is.
	if at := millis(time.UnixMilli(1900000600000)); at == nil || *at != 1900000600000 || millis(time.Time{}) != nil {
		t.Fatal(at)
	}
	if told := restarts(connector.Restarts{}); told == nil || len(told) != 0 {
		t.Fatal(told)
	}
}

// A message holds only valid text.
func TestTextOfAnOwnerIsValid(t *testing.T) {
	if got := *optional("a\xffb"); got != "a�b" {
		t.Fatalf("%q", got)
	}
}
