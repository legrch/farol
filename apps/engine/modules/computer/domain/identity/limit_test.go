package identity

import (
	"fmt"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// limits are values at and beside every limit of the wire.
var limits = []string{"", "a", "0", "00", "01", "7", "-1", "+1", "1.0", " 1", "9007199254740991", "9007199254740992", "18446744073709551615", "18446744073709551616",
	"99999999999999999999", "100000000000000000000", strings.Repeat("a", 64), strings.Repeat("a", 63), strings.Repeat("A", 64), strings.Repeat("0", 64),
	strings.Repeat("a", 65), strings.Repeat("a", 127), strings.Repeat("a", 128), strings.Repeat("a", 129), strings.Repeat("b", 256), strings.Repeat("b", 257),
	"-a", "a-", "a b", "a/b:c.d_e-f", "/a", "ж", "a\n", "a\r", "a\x00", "\n", "a\tb", "<&>\u2028", strings.Repeat("ж", 128), strings.Repeat("ж", 129),
	"\xff", strings.Repeat("\xff", 85), strings.Repeat("\xff", 86), "a\xffb"}

// The domain's limits are the wire's own, value for value; the wire has no name
// for a digest, whose limit the members below have.
func TestTheLimitsAreTheWires(t *testing.T) {
	for _, value := range limits {
		for name, valid := range map[string]func(string) bool{
			"id":      ValidID,
			"decimal": ValidDecimal,
			"text":    validText,
		} {
			if got, want := valid(value), envelope.ValidateValue(name, value) == nil; got != want {
				t.Errorf("%s %q: %v, the wire says %v", name, value, got, want)
			}
		}
	}
}

// Every member of a value has the limit its wire's member has.
func TestEveryMemberHasItsWiresLimit(t *testing.T) {
	binding := Binding{
		BuildID:             "build",
		ProfileID:           "profile",
		BackendGeneration:   "backend",
		RuntimeID:           "runtime",
		ConnectorGeneration: "7",
	}
	execution := Execution{
		OwnerID:       "owner",
		SessionID:     "session",
		TaskID:        "task",
		TaskEpoch:     "1",
		ParticipantID: "participant",
		TurnID:        "turn",
		Generation:    "1",
	}
	publication := Publication{
		Fence:              "1",
		StoreRevision:      "2",
		SettingsRevision:   "3",
		Generation:         "4",
		ApprovalDigest:     strings.Repeat("a", 64),
		PublishOperationID: "publish",
	}
	for i, member := range []*string{&binding.BuildID, &binding.ProfileID, &binding.BackendGeneration, &binding.RuntimeID, &binding.ConnectorGeneration,
		&execution.OwnerID, &execution.SessionID, &execution.TaskID, &execution.TaskEpoch, &execution.ParticipantID, &execution.TurnID, &execution.Generation,
		&publication.Fence, &publication.StoreRevision, &publication.SettingsRevision, &publication.Generation, &publication.ApprovalDigest, &publication.PublishOperationID} {
		good := *member
		for _, value := range append([]string{good}, limits...) {
			*member = value
			for shape, judged := range map[string]struct {
				got  bool
				wire any
			}{
				"ComputerConnectorBinding": {binding.Valid(), wire.ComputerConnectorBinding{
					BuildId:             binding.BuildID,
					ProfileId:           binding.ProfileID,
					BackendGeneration:   binding.BackendGeneration,
					RuntimeId:           binding.RuntimeID,
					ConnectorGeneration: binding.ConnectorGeneration,
				}},
				"ComputerConnectorExecution": {execution.Valid(), wire.ComputerConnectorExecution{
					OwnerId:       execution.OwnerID,
					SessionId:     execution.SessionID,
					TaskId:        execution.TaskID,
					TaskEpoch:     execution.TaskEpoch,
					ParticipantId: execution.ParticipantID,
					TurnId:        execution.TurnID,
					Generation:    execution.Generation,
				}},
				"ComputerAuthorityPublication": {publication.Valid(), wire.ComputerAuthorityPublication{
					Fence:              publication.Fence,
					StoreRevision:      publication.StoreRevision,
					SettingsRevision:   publication.SettingsRevision,
					Generation:         publication.Generation,
					ApprovalDigest:     publication.ApprovalDigest,
					PublishOperationId: publication.PublishOperationID,
				}},
			} {
				if want := envelope.ValidateValue(shape, judged.wire) == nil; judged.got != want {
					t.Error(fmt.Sprintf("%s member %d %q:", shape, i, value), judged.got, "the wire says", want)
				}
			}
		}
		*member = good
	}
}
