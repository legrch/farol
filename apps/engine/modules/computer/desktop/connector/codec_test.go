package connector

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var _ client.ConnectorCodec = Codec{}

// sessionBinding is a well-formed connector binding.
var sessionBinding = wire.ComputerConnectorBinding{BuildId: "build", ProfileId: "profile", BackendGeneration: "backend", RuntimeId: "runtime", ConnectorGeneration: "9007199254740993"}

// codecOpened is a report the wire schema accepts.
func codecOpened() domain.Opened {
	return domain.Opened{
		Endpoint: domain.Endpoint{Binding: BindingFromWire(sessionBinding), SocketPath: "/private/tmp/fixture.sock", Token: strings.Repeat("a", 64)},
		Execution: domain.Execution{OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: "1", ParticipantID: "participant",
			TurnID: "turn", Generation: "3"},
		AdmissionOperationID: "admission",
	}
}

// The launch file is one line with these exact bytes; its digest is pinned by
// the host.
func TestCodecEncodesTheLaunchFileByteForByte(t *testing.T) {
	data, err := Codec{}.EncodeLaunch(codecOpened(), "/profile/lifecycle", "challenge")
	want := `{"schema":"farol-go-connector/1","opened":{"endpoint":{"binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend",` +
		`"runtimeId":"runtime","connectorGeneration":"9007199254740993"},"socketPath":"/private/tmp/fixture.sock","token":"` + strings.Repeat("a", 64) + `"},` +
		`"execution":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"3"},` +
		`"admissionOperationId":"admission"},"lifecycleRoot":"/profile/lifecycle","challengeSha256":"challenge"}` + "\n"
	if err != nil || string(data) != want {
		t.Fatalf("%s %v", data, err)
	}
}

// Endpoints and reports are judged by the wire schema, the lifecycle root by
// the composed rule alone.
func TestCodecValidatesTheHostEdgeShapes(t *testing.T) {
	codec := Codec{LifecycleRoot: func(path string) bool { return path == "/profile" }}
	opened := codecOpened()
	if !codec.ValidOpened(opened) || !codec.ValidEndpoint(opened.Endpoint) || !codec.ValidLifecycleRoot("/profile") || codec.ValidLifecycleRoot("/other") {
		t.Fatal("a valid shape was refused, or the rule was not applied")
	}
	if codec.ValidOpened(domain.Opened{}) || codec.ValidEndpoint(domain.Endpoint{}) {
		t.Fatal("an empty shape passed the schema")
	}
}
