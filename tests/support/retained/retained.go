// Package retained is what an earlier version left in a task's context and no
// program writes any more: the sessions of the phases nothing enters and the
// records of a summary request. The product reads them, so a test lays them
// here. A session is one the caller would have stored; a record is its stored
// bytes.
package retained

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// Stored is s as its record reads back with members in place of its own.
func Stored(s session.Session, members ...codec.Member) session.Session {
	value := s.Value()
	for _, member := range members {
		at := slices.IndexFunc(value, func(held codec.Member) bool { return held.Name == member.Name })
		value[at] = member
	}
	read, ok := session.Read(value)
	if !ok {
		panic("retained: the record does not read back: " + string(session.Encode(value)))
	}
	return read
}

func compaction(o session.Operation) codec.Member {
	optional := func(s *string) any {
		if s == nil {
			return nil
		}
		return *s
	}
	return codec.Member{
		Name: "operation",
		Value: append(o.Request.Value(),
			codec.Member{
				Name:  "sourceEpoch",
				Value: float64(o.SourceEpoch),
			}, codec.Member{
				Name:  "summaryDispatch",
				Value: string(o.SummaryDispatch),
			},
			codec.Member{
				Name:  "checkpointId",
				Value: optional(o.CheckpointID),
			}, codec.Member{
				Name:  "hostContextRef",
				Value: optional(o.HostContextRef),
			}),
	}
}

func phase(p session.Phase) codec.Member {
	return codec.Member{
		Name:  "phase",
		Value: string(p),
	}
}

// Begun is s with the compaction of request just opened.
func Begun(s session.Session, request session.Request) session.Session {
	return Stored(s, phase(session.Quiescing), compaction(session.Operation{
		Request:         request,
		SourceEpoch:     s.SourceEpoch(),
		SummaryDispatch: session.NotObserved,
	}))
}

// Offered is s with its stored checkpoint offered to the host.
func Offered(s session.Session) session.Session {
	return Stored(s, phase(session.HandoffOffered))
}

// Confirmed is s with its checkpoint confirmed by the host as reference.
func Confirmed(s session.Session, reference string) session.Session {
	operation := *s.Operation()
	operation.HostContextRef = &reference
	return Stored(s, phase(session.HostContextConfirmed), compaction(operation))
}

// Unknown is s stopped by code with the outcome of its compaction not known.
func Unknown(s session.Session, code string) session.Session {
	return Stored(s, phase(session.OutcomeUnknown), codec.Member{
		Name:  "blockedCode",
		Value: code,
	})
}

// Attempt is the record of how far a summary request came.
func Attempt(a session.Attempt) []byte {
	optional := func(s *string) any {
		if s == nil {
			return nil
		}
		return *s
	}
	return record("context_summary_attempt", "attempt", codec.Object{
		{
			Name:  "schemaVersion",
			Value: 1.0,
		}, {
			Name:  "operationId",
			Value: a.OperationID,
		},
		{
			Name:  "binding",
			Value: a.Binding.Value(),
		}, {
			Name:  "source",
			Value: string(a.Source),
		},
		{
			Name:  "sourceBoundary",
			Value: a.SourceBoundary,
		}, {
			Name:  "phase",
			Value: string(a.Phase),
		},
		{
			Name:  "conversationUrl",
			Value: optional(a.ConversationURL),
		},
		{
			Name:  "turnUserId",
			Value: optional(a.TurnUserID),
		},
		{
			Name:  "turnAssistantId",
			Value: optional(a.TurnAssistantID),
		},
	})
}

// Original is the record of the history a summary was asked from.
func Original(o session.Original) []byte {
	return record("context_source", "source", OriginalValue(o))
}

// OriginalValue is the history as a record holds it, which is what the digest
// of a source is taken over.
func OriginalValue(o session.Original) codec.Object {
	return codec.Object{
		{
			Name:  "schemaVersion",
			Value: 1.0,
		}, {
			Name:  "operationId",
			Value: o.OperationID,
		},
		{
			Name:  "binding",
			Value: o.Binding.Value(),
		}, {
			Name:  "source",
			Value: string(o.Source),
		},
		{
			Name:  "sourceBoundary",
			Value: o.SourceBoundary,
		}, {
			Name:  "variant",
			Value: string(o.Variant),
		},
		{
			Name:  "history",
			Value: o.History,
		},
	}
}

// Retirement is the record of the conversation a compaction replaced.
func Retirement(r session.Retirement) []byte {
	return record("context_retirement", "retirement", codec.Object{
		{
			Name:  "schemaVersion",
			Value: 1.0,
		}, {
			Name:  "operationId",
			Value: r.OperationID,
		},
		{
			Name:  "binding",
			Value: r.Binding.Value(),
		}, {
			Name:  "epoch",
			Value: float64(r.Epoch),
		},
		{
			Name:  "sourceCursor",
			Value: r.SourceCursor,
		},
	})
}

// Publication is the record of the intent to publish the checkpoint of request,
// with the digest of that request.
func Publication(request codec.Object) []byte {
	return append(session.Encode(codec.Object{
		{
			Name:  "schemaVersion",
			Value: 1.0,
		}, {
			Name:  "kind",
			Value: "context_checkpoint_publication",
		},
		{
			Name:  "request",
			Value: request,
		}, {
			Name:  "requestSHA256",
			Value: digest.Of(session.Encode(request)),
		},
	}), '\n')
}

// Summary is the record of the content a summary gave.
func Summary(s session.Summary) []byte {
	return record("context_summary", "summary", codec.Object{
		{
			Name:  "schemaVersion",
			Value: 1.0,
		}, {
			Name:  "operationId",
			Value: s.OperationID,
		},
		{
			Name:  "binding",
			Value: s.Binding.Value(),
		}, {
			Name:  "providerOperationId",
			Value: s.ProviderOperationID,
		},
		{
			Name:  "sourceCursor",
			Value: s.SourceCursor,
		}, {
			Name:  "content",
			Value: s.Content.Value(),
		},
	})
}

func record(kind, name string, value codec.Object) []byte {
	return append(session.Encode(codec.Object{
		{
			Name:  "schemaVersion",
			Value: 1.0,
		}, {
			Name:  "kind",
			Value: kind,
		}, {
			Name:  name,
			Value: value,
		},
	}), '\n')
}

// Write lays a record at its path in a context store, as private as the store
// keeps its own.
func Write(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
