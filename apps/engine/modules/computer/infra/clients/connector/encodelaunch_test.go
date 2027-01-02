package connector

import (
	"strings"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// The launch file is one line with these exact bytes; its digest is pinned by
// the host.
func TestCodecEncodesTheLaunchFileByteForByte(t *testing.T) {
	data, err := Codec{}.EncodeLaunch(clientport.EncodeLaunchParams{
		Opened:        codecOpened(),
		LifecycleRoot: "/profile/lifecycle",
	})
	want := `{"schema":"farol-go-connector/1","opened":{"endpoint":{"binding":{"buildId":"build","profileId":"profile","backendGeneration":"backend",` +
		`"runtimeId":"runtime","connectorGeneration":"9007199254740993"},"socketPath":"/private/tmp/fixture.sock","token":"` + strings.Repeat("a", 64) + `"},` +
		`"execution":{"ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"1","participantId":"participant","turnId":"turn","generation":"3"},` +
		`"admissionOperationId":"admission","commands":"workspace"},"lifecycleRoot":"/profile/lifecycle"}` + "\n"
	if err != nil || string(data) != want {
		t.Fatalf("%s %v", data, err)
	}
}
