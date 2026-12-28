package folder

import (
	"context"

	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/pkg/exchange"
)

var statuses = map[service.Status]string{service.Done: "done", service.Refused: "refused", service.Unknown: "unknown"}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

// shown is the document an answer carries. The command is over, so a request
// that ended meanwhile does not take its answer away.
func (s *Server) shown(ctx context.Context) (*computerv1.SettingsState, error) {
	return s.state(context.WithoutCancel(ctx))
}

// answered is the plain answer of one outcome.
func (s *Server) answered(ctx context.Context, outcome service.Outcome) (*computerv1.FolderAnswer, error) {
	state, err := s.shown(ctx)
	if err != nil {
		return nil, err
	}
	return &computerv1.FolderAnswer{Status: statuses[outcome.Status], Code: optional(outcome.Code), State: state}, nil
}

func (s *Server) previewed(ctx context.Context, outcome service.Outcome, found *service.Preview) (*computerv1.FolderPreviewAnswer, error) {
	state, err := s.shown(ctx)
	if err != nil {
		return nil, err
	}
	out := &computerv1.FolderPreviewAnswer{Status: statuses[outcome.Status], Code: optional(outcome.Code), State: state}
	if found != nil {
		out.Preview = &computerv1.FolderPreview{OperationId: found.OperationID, WorkspaceId: found.WorkspaceID, RelativePath: found.RelativePath,
			Bytes: found.Bytes, BeforeSha256: found.BeforeSHA256, ExpiresAt: found.ExpiresAt}
	}
	return out, nil
}

func (s *Server) mutated(ctx context.Context, outcome service.Outcome, mutation *service.Mutation) (*computerv1.FolderMutationAnswer, error) {
	state, err := s.shown(ctx)
	if err != nil {
		return nil, err
	}
	out := &computerv1.FolderMutationAnswer{Status: statuses[outcome.Status], Code: optional(outcome.Code), State: state}
	if mutation != nil {
		out.Mutation = &computerv1.FolderMutation{OperationId: mutation.OperationID, WorkspaceId: mutation.WorkspaceID,
			RelativePath: mutation.RelativePath, Operation: mutation.Operation, Bytes: mutation.Bytes,
			Replacements: mutation.Replacements, BeforeSha256: mutation.BeforeSHA256, AfterSha256: mutation.AfterSHA256,
			ResultRetention: mutation.ResultRetention, Redelivered: mutation.Redelivered}
	}
	return out, nil
}

// bounded is the request under the deadline its caller advertises, at most 15
// seconds away: an edit and its retained outcome are not waited for longer.
func bounded(ctx context.Context, millis uint64) (context.Context, context.CancelFunc, error) {
	until, err := exchange.Deadline(millis)
	if err != nil {
		return nil, nil, errRequest
	}
	call, done := context.WithDeadline(ctx, until)
	return call, done, nil
}
