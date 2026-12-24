// Package archive is the Chat desktop adapter for retired stored replies. Its
// DTOs implement no history, delivery, handoff, acknowledgement or execution
// interface: a stored reply stays an unconfirmed observation.
package archive

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Methods exposes the two retired-archive reads. The active recovery reader
// and confirmed history are separate capabilities that no request can select.
func Methods(service *app.Service) map[string]envelope.Method {
	return map[string]envelope.Method{
		"chat.retired.list": {Concurrent: true, Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			var in wire.ChatArchiveListRequest
			if !envelope.DecodeRead(request, "ChatArchiveListRequest", &in) {
				return envelope.InvalidRequest()
			}
			page, err := service.List(ctx, app.ListQuery{After: in.After})
			if err != nil {
				return outcome("", nil, err)
			}
			out := wire.ChatArchivePage{Observation: page.Observation, Next: page.Next, Unresolved: page.Unresolved, Entries: make([]wire.ChatArchiveSummary, 0, len(page.Entries))}
			for _, entry := range page.Entries {
				out.Entries = append(out.Entries, summary(entry))
			}
			return outcome("ChatArchivePage", out, nil)
		}},
		"chat.retired.read": {Concurrent: true, Handle: func(ctx context.Context, request envelope.Request) (*envelope.Outcome, error) {
			var in wire.ChatArchiveReadRequest
			if !envelope.DecodeRead(request, "ChatArchiveReadRequest", &in) {
				return envelope.InvalidRequest()
			}
			digest, ok := decodeDigest(in.Digest)
			if !ok {
				return envelope.InvalidRequest()
			}
			reply, err := service.Read(ctx, app.ReadQuery{Key: in.Key, Digest: digest})
			if err != nil {
				return outcome("", nil, err)
			}
			return outcome("ChatArchiveReply", wire.ChatArchiveReply{Observation: reply.Observation, Summary: summary(reply.Summary), Text: reply.Text}, nil)
		}},
	}
}

// decodeDigest accepts only the canonical lowercase hex of exactly 32 bytes.
func decodeDigest(value string) ([32]byte, bool) {
	var digest [32]byte
	raw, err := hex.DecodeString(value)
	if err != nil || len(raw) != len(digest) || hex.EncodeToString(raw) != value {
		return digest, false
	}
	copy(digest[:], raw)
	return digest, true
}

func summary(value app.Summary) wire.ChatArchiveSummary {
	return wire.ChatArchiveSummary{Key: value.Key, Digest: hex.EncodeToString(value.Digest[:]), BackendGeneration: value.BackendGeneration, OperationId: value.OperationID, ResultId: value.ResultID, ConversationId: value.ConversationID, RecordedOutcome: value.RecordedOutcome, Bytes: uint32(value.Bytes)}
}

// outcome maps a classified archive failure to its closed desktop code and
// keeps every unclassified failure, or a reply that fails its own wire shape,
// unavailable rather than refused.
func outcome(shape string, value any, err error) (*envelope.Outcome, error) {
	if err != nil {
		status, code := "unavailable", string(app.Unavailable)
		var classified app.Code
		if errors.As(err, &classified) {
			code = string(classified)
			if classified == app.Invalid || classified == app.Refused {
				status = "refused"
			}
		}
		return &envelope.Outcome{Status: status, Code: code}, nil
	}
	raw, err := json.Marshal(value)
	if err != nil || wire.Validate(shape, raw) != nil {
		return &envelope.Outcome{Status: "unavailable", Code: string(app.Unavailable)}, nil
	}
	return &envelope.Outcome{Status: "ok", Data: raw}, nil
}
