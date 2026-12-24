package connector

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func openBody() wire.ComputerConnectorOpen {
	return wire.ComputerConnectorOpen{Publication: wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "4", SettingsRevision: "8", Generation: "3",
		ApprovalDigest: strings.Repeat("a", 64), PublishOperationId: "publication"}, RuntimeId: "runtime", ConnectorGeneration: "9007199254740993", LaunchDigest: strings.Repeat("b", 64)}
}

// The host's Open refuses a request outside the schema before the session,
// hands it every field of the request and reports the opened slot on the wire.
func TestHostOpenMapsTheRequestAndTheOpenedSlot(t *testing.T) {
	in := openBody()
	challenge, root := strings.Repeat("c", 64), "/profile/lifecycle"
	from := sessionBinding
	in.ChallengeSha256, in.LifecycleRoot, in.RecoveryFrom = &challenge, &root, &from
	opened := codecOpened()
	sessions := &hostSessions{open: &session.OpenResult{Opened: opened}}
	h := Host{Sessions: sessions}
	out, err := h.Open(context.Background(), "operation", in)
	if want := OpenedToWire(opened); err != nil || !reflect.DeepEqual(*out, want) {
		t.Fatal(out, err)
	}
	binding := BindingFromWire(from)
	want := session.OpenCommand{OperationID: "operation", Publication: PublicationFromWire(in.Publication), RuntimeID: "runtime",
		ConnectorGeneration: "9007199254740993", LaunchDigest: in.LaunchDigest, Challenge: &challenge, LifecycleRoot: &root, RecoveryFrom: &binding}
	if len(sessions.got) != 1 || !reflect.DeepEqual(sessions.got[0], want) {
		t.Fatalf("%+v", sessions.got)
	}
	in.RecoveryFrom = nil
	if _, err := h.Open(context.Background(), "ordinary", in); err != nil || sessions.got[1].(session.OpenCommand).RecoveryFrom != nil {
		t.Fatal("an ordinary Open carried a recovery", err)
	}
	sessions.err = errors.New("refused")
	if out, err := h.Open(context.Background(), "operation", in); out != nil || !errors.Is(err, sessions.err) {
		t.Fatal(out, err)
	}
	in.RuntimeId = ""
	if out, err := h.Open(context.Background(), "operation", in); out != nil || !reflect.DeepEqual(err, workspacect.StoreUnavailable()) || len(sessions.got) != 3 {
		t.Fatal("an invalid request reached the session", out, err, len(sessions.got))
	}
}
