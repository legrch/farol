package intent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/connector"
)

func TestAdmitMapsTheRequestAndItsReceipt(t *testing.T) {
	f := newFixture()
	got, err := f.adapter.Admit(context.Background(), "admit", admission)
	if err != nil || *got != response {
		t.Fatal(got, err)
	}
	raw, _ := json.Marshal(admission)
	digest := sha256.Sum256(raw)
	c := f.owner.admit
	if c.OperationID != "admit" || c.Invalid || c.SessionID != "session" || c.TaskID != "task" || c.TurnID != "turn" || !reflect.DeepEqual(c.WorkspaceIDs, []string{"work"}) || c.Digest != hex.EncodeToString(digest[:]) || f.publication != published || c.Publication != (connector.Publication{Fence: "7", StoreRevision: "4"}) {
		t.Fatalf("%+v", c)
	}
	for _, field := range []string{"session", "task", "turn", "shape"} {
		in := admission
		switch field {
		case "session":
			in.SessionId = "a b"
		case "task":
			in.TaskId = ""
		case "turn":
			in.TurnId = ""
		case "shape":
			in.WorkspaceIds = nil
		}
		_, _ = f.adapter.Admit(context.Background(), "admit", in)
		if !f.owner.admit.Invalid {
			t.Fatal("valid", field)
		}
	}
	f.owner.err = errors.New("CHAT_ADMISSION_UNKNOWN")
	if out, err := f.call(t, "chat.turn", "admit", admission); out != nil || err != f.owner.err {
		t.Fatal(out, err)
	}
}
