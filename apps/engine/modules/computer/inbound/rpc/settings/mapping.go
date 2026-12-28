package settings

import (
	"context"
	"encoding/base64"
	"strings"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// answering is an effect of the wire: both answer SettingsDocumentAnswer.
func answering[Body any](request string) invocation.Call[Body, *computerv1.SettingsAnswer] {
	return invocation.Call[Body, *computerv1.SettingsAnswer]{
		Request: request, Response: "SettingsDocumentAnswer", Ended: ended[Body],
	}
}

// asked is one change as the desktop spells it.
func asked(in *computerv1.SettingsDocumentChange) service.Asked {
	return service.Asked{Kind: in.GetKind(), Now: in.GetNow(), Revision: in.Revision, Input: []byte(in.GetInput())}
}

var statuses = map[service.Status]string{service.Done: "done", service.Refused: "refused", service.Unknown: "unknown"}

// answered is one outcome with the document as it then stands.
func (s *Server) answered(ctx context.Context, outcome service.Outcome) (*computerv1.SettingsAnswer, error) {
	state, err := s.state(ctx, service.SnapshotResult{Document: outcome.Document, Sequence: outcome.Sequence, Error: outcome.Error,
		Held: outcome.Held, Withheld: outcome.Withheld, Served: outcome.Served})
	if err != nil {
		return nil, err
	}
	out := &computerv1.SettingsAnswer{Status: statuses[outcome.Status], Code: optional(outcome.Code), State: state}
	if outcome.SourceChanged {
		out.SourceChanged = &outcome.SourceChanged
	}
	return out, nil
}

// Shown is the settings as the owner now shows them, for the answer of another
// owner's method that changed them.
func (s *Server) Shown(ctx context.Context) (*computerv1.SettingsState, error) {
	shown, err := s.owner.Snapshot(ctx, service.SnapshotQuery{})
	if err != nil {
		return nil, err
	}
	return s.state(ctx, *shown)
}

// state is one snapshot of the owner in the contract. One without a document names
// why the settings cannot be shown.
func (s *Server) state(ctx context.Context, shown service.SnapshotResult) (*computerv1.SettingsState, error) {
	unproven, err := s.owner.Unproven(ctx, service.UnprovenQuery{Document: shown.Document})
	if err != nil {
		return nil, err
	}
	state := &computerv1.SettingsState{Sequence: envelope.Decimal(shown.Sequence), Held: optional(shown.Held), Served: text(string(shown.Served.Kind))}
	if codex := unproven.Codex; codex != nil {
		state.Unproven = &computerv1.SettingsUnproven{ExecutablePath: text(codex.ExecutablePath), ExecutableSha256: text(codex.ExecutableSHA256)}
	}
	if shown.Withheld {
		state.Withheld = &shown.Withheld
	}
	if p := shown.Served.Publication; p != nil {
		state.Publication = &computerv1.AuthorityPublication{Fence: text(p.Fence), StoreRevision: text(p.StoreRevision),
			SettingsRevision: text(p.SettingsRevision), Generation: text(p.Generation), ApprovalDigest: text(p.ApprovalDigest),
			PublishOperationId: text(p.PublishOperationID)}
	}
	if shown.Document == nil {
		fault := text(shown.Error)
		state.Error = &fault
		return state, nil
	}
	// The document travels as its own bytes: its numbers and depth are judged by the
	// desktop's schema, not by the wire, and base64 keeps a document of the file's
	// size inside a frame whatever it holds, which text escaped a second time does
	// not.
	encoded := base64.StdEncoding.EncodeToString(document.Compact(shown.Document))
	state.Document = &encoded
	return state, nil
}

// text is a text that a message may hold.
func text(value string) string { return strings.ToValidUTF8(value, "\uFFFD") }

func optional(value string) *string {
	if value == "" {
		return nil
	}
	value = text(value)
	return &value
}
