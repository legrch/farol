package workspace

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/legrch/netgex/rpc"

	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	desktopenvelope "github.com/legrch/farol/pkg/envelope"
)

var searching = operation[wire.ComputerSearchRequest, *computerv1.SearchResponse]{
	name:     "Search",
	invalid:  "invalid_search_request",
	departed: "native-workspace",
	envelope: unnumbered,
	refusal: func(request *wire.ComputerSearchRequest, decided *domain.WorkspaceFailure) any {
		return wire.ComputerSearchRefusal{
			Request: request,
			Code:    decided.Code,
			Source:  decided.Source,
			Retry:   "never",
		}
	},
	result: searchResult,
}

// Search is the desktop method of the opened search.
func Search(opened map[string]rpc.Method) func(Calls, wire.Context) desktopenvelope.Method {
	return serve(opened, "computer.workspace.search", searching)
}

// Search searches one folder under the lease of this operation.
func (*Server) Search(ctx context.Context, in *computerv1.SearchRequest) (*computerv1.SearchResponse, error) {
	call, err := callerOf(ctx)
	if err != nil {
		return nil, err
	}
	out, err := call.service.SearchFiles(ctx, workspacesvc.SearchFilesQuery{
		Expected:     bindingOf(in),
		WorkspaceID:  in.GetWorkspaceId(),
		RelativePath: in.GetRelativePath(),
		Pattern:      in.GetPattern(),
	})
	if err != nil {
		return nil, call.answer(err, workspace.DisclosedSearch)
	}
	if len(out.Matches) > 100 {
		return nil, errInvalid
	}
	matches := make([]*computerv1.SearchMatch, 0, len(out.Matches))
	for _, match := range out.Matches {
		if !found(match, in.GetRelativePath()) {
			return nil, errInvalid
		}
		matches = append(matches, &computerv1.SearchMatch{
			Path:      match.Path,
			Line:      match.Line,
			Text:      match.Text,
			Truncated: match.Truncated,
		})
	}
	return &computerv1.SearchResponse{
		OwnerId:       in.GetOwnerId(),
		SessionId:     in.GetSessionId(),
		TaskId:        in.GetTaskId(),
		TaskEpoch:     in.GetTaskEpoch(),
		ParticipantId: in.GetParticipantId(),
		TurnId:        in.GetTurnId(),
		Generation:    in.GetGeneration(),
		CallId:        in.GetCallId(),
		WorkspaceId:   in.GetWorkspaceId(),
		RelativePath:  in.GetRelativePath(),
		Pattern:       in.GetPattern(),
		Matches:       matches,
		ResultLimited: out.ResultLimited,
		ScanLimited:   out.ScanLimited,
		Unshown:       unshown(out.Unshown),
	}, nil
}

// found reports whether match is one line of a file in the selected folder.
func found(match workspace.Match, selected string) bool {
	return match.Line > 0 && match.Line <= 9007199254740991 &&
		written(match.Text) && utf8.RuneCountInString(match.Text) <= 500 &&
		!strings.ContainsFunc(match.Text, func(r rune) bool { return r != '\t' && control(r) }) &&
		within(match.Path, selected)
}

// within checks the shape of a path alone. The owning service has already
// checked the exact selected root, exclusions and final authority before
// disclosure.
func within(path, selected string) bool {
	if !written(path) || len(path) == 0 || len(path) > 4096 || strings.Contains(path, "\\") || strings.ContainsFunc(path, control) {
		return false
	}
	for part := range strings.SplitSeq(path, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return selected == "." || path == selected || strings.HasPrefix(path, selected+"/")
}

func searchResult(out *computerv1.SearchResponse) (any, error) {
	matches := make([]wire.ComputerSearchMatch, 0, len(out.GetMatches()))
	for _, match := range out.GetMatches() {
		shown := wire.ComputerSearchMatch{
			Path:      match.GetPath(),
			Line:      desktopenvelope.Decimal(match.GetLine()),
			Text:      match.GetText(),
			Truncated: match.GetTruncated(),
		}
		// The schema of the whole answer does not look into this list.
		if desktopenvelope.ValidateValue("ComputerSearchMatch", shown) != nil {
			return nil, errInvalid
		}
		matches = append(matches, shown)
	}
	encoded, err := array(matches)
	if err != nil {
		return nil, err
	}
	return wire.ComputerSearchResponse{
		OwnerId:       out.GetOwnerId(),
		SessionId:     out.GetSessionId(),
		TaskId:        out.GetTaskId(),
		TaskEpoch:     desktopenvelope.Decimal(out.GetTaskEpoch()),
		ParticipantId: out.GetParticipantId(),
		TurnId:        out.GetTurnId(),
		Generation:    desktopenvelope.Decimal(out.GetGeneration()),
		CallId:        out.GetCallId(),
		WorkspaceId:   out.GetWorkspaceId(),
		RelativePath:  out.GetRelativePath(),
		Pattern:       out.GetPattern(),
		Matches:       encoded,
		ResultLimited: out.GetResultLimited(),
		ScanLimited:   out.GetScanLimited(),
		Unshown:       unshownResult(out.GetUnshown()),
	}, nil
}

func control(r rune) bool {
	return r < 32 || r == 127
}
