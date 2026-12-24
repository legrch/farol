// Package archive is the typed inbound adapter of the retired stored replies. It
// implements no history, delivery, handoff, acknowledgement or execution
// interface: a stored reply stays an unconfirmed observation. The active recovery
// reader and confirmed history are separate capabilities that no request can
// select.
package archive

import (
	"context"
	"encoding/hex"
	"errors"

	"connectrpc.com/connect/v2"
	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

type service struct{ archive *app.Service }

// Register puts the two reads on server. That publishes no method: boot lists
// the procedures it opens.
func Register(server *connect.Server, archive *app.Service) {
	chatv1connect.RegisterArchiveServiceHandler(server, service{archive})
}

var listing = invocation.Call[wire.ChatArchiveListRequest, *chatv1.ArchivePage]{
	Request: "ChatArchiveListRequest", Response: "ChatArchivePage",
	Ended: func(*wire.ChatArchiveListRequest) error { return app.Unavailable },
	Result: func(out *chatv1.ArchivePage) (any, error) {
		entries := make([]wire.ChatArchiveSummary, len(out.GetEntries()))
		for i, entry := range out.GetEntries() {
			entries[i] = summaryResult(entry)
		}
		return wire.ChatArchivePage{Observation: out.GetObservation(), Entries: entries, Next: out.GetNext(), Unresolved: out.GetUnresolved()}, nil
	},
}

var reading = invocation.Call[wire.ChatArchiveReadRequest, *chatv1.ArchiveReply]{
	Request: "ChatArchiveReadRequest", Response: "ChatArchiveReply",
	Ended: func(*wire.ChatArchiveReadRequest) error { return app.Unavailable },
	Result: func(out *chatv1.ArchiveReply) (any, error) {
		return wire.ChatArchiveReply{Observation: out.GetObservation(), Summary: summaryResult(out.GetSummary()), Text: out.GetText()}, nil
	},
}

// Methods are the desktop methods of the opened reads. They run beside the other
// calls of a connection.
func Methods(opened map[string]rpc.Method) map[string]envelope.Method {
	methods := invocation.Opened(opened, map[string]invocation.Served{
		"chat.retired.list": listing.Read(failed),
		"chat.retired.read": reading.Read(failed),
	})
	for name, method := range methods {
		method.Concurrent = true
		methods[name] = method
	}
	return methods
}

func (s service) List(ctx context.Context, in *chatv1.ArchiveListRequest) (*chatv1.ArchivePage, error) {
	page, err := s.archive.List(ctx, app.ListQuery{After: in.GetAfter()})
	if err != nil {
		return nil, err
	}
	out := &chatv1.ArchivePage{Observation: page.Observation, Next: page.Next, Unresolved: page.Unresolved}
	for _, entry := range page.Entries {
		out.Entries = append(out.Entries, summary(entry))
	}
	return out, nil
}

func (s service) Read(ctx context.Context, in *chatv1.ArchiveReadRequest) (*chatv1.ArchiveReply, error) {
	digest, ok := decodeDigest(in.GetDigest())
	if !ok {
		return nil, app.Invalid
	}
	reply, err := s.archive.Read(ctx, app.ReadQuery{Key: in.GetKey(), Digest: digest})
	if err != nil {
		return nil, err
	}
	return &chatv1.ArchiveReply{Observation: reply.Observation, Summary: summary(reply.Summary), Text: reply.Text}, nil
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

func summary(value app.Summary) *chatv1.ArchiveSummary {
	return &chatv1.ArchiveSummary{Key: value.Key, Digest: hex.EncodeToString(value.Digest[:]), BackendGeneration: value.BackendGeneration, OperationId: value.OperationID,
		ResultId: value.ResultID, ConversationId: value.ConversationID, RecordedOutcome: value.RecordedOutcome, Bytes: uint32(value.Bytes)}
}

func summaryResult(value *chatv1.ArchiveSummary) wire.ChatArchiveSummary {
	return wire.ChatArchiveSummary{Key: value.GetKey(), Digest: value.GetDigest(), BackendGeneration: value.GetBackendGeneration(), OperationId: value.GetOperationId(),
		ResultId: value.GetResultId(), ConversationId: value.GetConversationId(), RecordedOutcome: value.GetRecordedOutcome(), Bytes: value.GetBytes()}
}

// failed maps a classified archive failure to its closed desktop code and keeps
// every unclassified one, or an answer that fails its own shape, unavailable
// rather than refused.
func failed(err error) (*envelope.Outcome, error) {
	code := app.Unavailable
	errors.As(err, &code)
	status := "unavailable"
	if code == app.Invalid || code == app.Refused {
		status = "refused"
	}
	return &envelope.Outcome{Status: status, Code: string(code)}, nil
}
