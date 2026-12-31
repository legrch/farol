package settings

import (
	"context"
	"encoding/base64"
	"strings"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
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
func asked(in *computerv1.SettingsDocumentChange) request.Asked {
	return request.Asked{Kind: in.GetKind(), Now: in.GetNow(), Revision: in.Revision, Input: []byte(in.GetInput())}
}

var statuses = map[service.Status]string{service.Done: "done", service.Refused: "refused", service.Unknown: "unknown"}

// answered is one outcome with the document as it then stands.
func answered(outcome service.Outcome) *computerv1.SettingsAnswer {
	state := state(service.SnapshotResult{Document: outcome.Document, Steps: outcome.Steps, Folders: outcome.Folders, Sequence: outcome.Sequence, Error: outcome.Error,
		Held: outcome.Held, Withheld: outcome.Withheld, Stays: outcome.Stays, Served: outcome.Served})
	out := &computerv1.SettingsAnswer{Status: statuses[outcome.Status], Code: optional(outcome.Code), State: state}
	if outcome.SourceChanged {
		out.SourceChanged = &outcome.SourceChanged
	}
	return out
}

// Shown is the settings as the owner now shows them, for the answer of another
// owner's method that changed them.
func (s *Server) Shown(ctx context.Context) (*computerv1.SettingsState, error) {
	shown, err := s.owner.Snapshot(ctx, service.SnapshotQuery{})
	if err != nil {
		return nil, err
	}
	return state(*shown), nil
}

// state is one snapshot of the owner in the contract. One without a document names
// why the settings cannot be shown.
func state(shown service.SnapshotResult) *computerv1.SettingsState {
	state := &computerv1.SettingsState{Sequence: envelope.Decimal(shown.Sequence), Held: optional(shown.Held), Served: text(string(shown.Served.Kind))}
	if shown.Stays != nil {
		state.AccessStays = &computerv1.AccessStays{Allowed: shown.Stays.Allowed, Folder: shown.Stays.Folder}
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
		return state
	}
	// The document travels as its own bytes: its numbers and depth are judged by the
	// desktop's schema, not by the wire, and base64 keeps a document of the file's
	// size inside a frame whatever it holds, which text escaped a second time does
	// not.
	encoded := base64.StdEncoding.EncodeToString(document.Compact(shown.Document))
	state.Document = &encoded
	set := shown.Folders
	state.FolderSet = &computerv1.FolderSet{Identified: set.Identified, Exclusions: set.Exclusions,
		FolderLimit: set.FolderLimit, ExclusionLimit: set.ExclusionLimit, AddLimit: set.AddLimit, CommandsReady: set.CommandsReady, CommandChoices: set.CommandChoices, ShellRefusal: optional(set.ShellRefusal)}
	steps := shown.Steps
	state.Steps = &computerv1.SetupSteps{Signin: steps.Signin, Folders: steps.Folders,
		Connection: steps.Connection, Attachment: steps.Attachment}
	return state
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
