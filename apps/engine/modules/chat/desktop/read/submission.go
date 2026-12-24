package read

import (
	"context"
	"crypto/sha256"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	rules "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// approve is chat.readonly.approve: the owner confirmed the account the page
// showed twice.
func approve(owner Owner) envelope.Method {
	method := effect("ChatReadonlyApprove", func(ctx context.Context, operation string, body wire.ChatReadonlyApprove) (any, error) {
		seen := body.Observation
		_, err := owner.Approve(ctx, service.ApproveCommand{OperationID: operation, ID: body.OperationId, PrincipalKey: body.ConfirmedPrincipalKey,
			Seen: approval.AccountObservation{State: seen.State, Source: seen.Source, PrincipalKey: seen.PrincipalKey,
				ObservedAtMillis: envelope.Uint(seen.ObservedAtMillis), ExpiresAtMillis: envelope.Uint(seen.ExpiresAtMillis)}})
		return wire.Empty{}, err
	})
	method.Concurrent = true
	return method
}

// submit is chat.readonly.submit: the one call that sends the message.
func submit(owner Owner, mapping Mapping) envelope.Method {
	method := effect("ChatReadonlySubmit", func(ctx context.Context, operation string, body wire.ChatReadonlySubmit) (any, error) {
		policy, profiles, err := mapping.Models(body.Policy, body.Profiles)
		if err != nil {
			return nil, rules.ErrRefused
		}
		// The arrays keep their order in the digest.
		raw, err := json.Marshal([]any{body.Policy, body.Requested, body.Profiles})
		if err != nil {
			return nil, err
		}
		asked := body.Requested
		started := func(capture peer.ReadCapture, handle wire.ChatHandle) *wire.ChatStarted {
			selection, resolution, required := mapping.Capture(client.ModelSelectionCapture(capture))
			return &wire.ChatStarted{Handle: handle, Selection: selection, Resolution: resolution, Required: required}
		}
		out, err := owner.Submit(ctx, service.SubmitCommand{OperationID: operation, ID: body.OperationId, Facts: mapping.Facts(body.Facts), Saved: body.Saved, Confirmed: body.Confirmed,
			Policy: policy, Profiles: profiles, Digest: sha256.Sum256(raw),
			Request: client.ModelRequest{Harness: asked.Harness, Model: asked.Model, Effort: asked.Effort, RequestedMode: asked.Mode},
			Valid: func(capture peer.ReadCapture) bool {
				return envelope.ValidateValue("ChatStarted", started(capture, sample)) == nil
			}})
		if err != nil {
			return nil, err
		}
		answer := wire.ChatReadonlySubmitted{Dropped: out.Dropped, Sent: out.Sent}
		if out.Started == nil {
			answer.Code = &out.Code
			return answer, nil
		}
		answer.Started = started(out.Started.Capture, handle(out.Started.Turn))
		return answer, nil
	})
	method.Concurrent = true
	return method
}

// sample is a handle of the wire's shape, to judge a selection before there is
// a turn.
var sample = wire.ChatHandle{HandleId: "h", Binding: wire.ChatTurnBinding{ProfileId: "p", BackendGeneration: "b", OwnerId: "o", SessionId: "s", TaskId: "t", TaskEpoch: "1", ParticipantId: "a", TurnId: "u", OperationId: "i", TurnGeneration: "1"}}

func handle(turn peer.ReadTurn) wire.ChatHandle {
	b := turn.Binding
	return wire.ChatHandle{HandleId: turn.HandleID, Binding: wire.ChatTurnBinding{ProfileId: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerId: b.OwnerID, SessionId: b.SessionID, TaskId: b.TaskID,
		TaskEpoch: envelope.Decimal(b.TaskEpoch), ParticipantId: b.ParticipantID, TurnId: b.TurnID, OperationId: b.OperationID, TurnGeneration: envelope.Decimal(b.TurnGeneration)}}
}
