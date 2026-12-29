package selftest

import (
	"strconv"
	"strings"

	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// text is a string of the store as a message holds it.
func text(held string) string { return strings.ToValidUTF8(held, "\uFFFD") }

// optional is held, or nil for empty.
func optional(held string) *string {
	if held == "" {
		return nil
	}
	held = text(held)
	return &held
}

// fits says whether message, as it would be answered, has the named closed wire
// shape.
func fits(shape string, message proto.Message) bool {
	data, err := protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(message)
	return err == nil && wire.Validate(shape, data) == nil
}

// publication is the connector publication a request selects under.
func publication(p *computerv1.AuthorityPublication) connectorwire.Publication {
	return connectorwire.Publication{Fence: p.GetFence(), StoreRevision: p.GetStoreRevision(), SettingsRevision: p.GetSettingsRevision(), Generation: p.GetGeneration(), ApprovalDigest: p.GetApprovalDigest(), PublishOperationID: p.GetPublishOperationId()}
}

// selection is the wire selection of one listed self-test binding.
func selection(b mutation.SelfTestBinding) *computerv1.SelfTestObserve {
	version := strconv.FormatUint(uint64(b.Version), 10)
	return &computerv1.SelfTestObserve{OperationId: text(b.Identity.OperationID), WorkspaceId: text(b.WorkspaceID), ComputerGeneration: b.ComputerGeneration, PlanVersion: &version}
}
