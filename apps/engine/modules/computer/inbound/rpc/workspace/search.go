package workspace

import (
	"context"
	"strings"
	"unicode/utf8"

	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	desktopenvelope "github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/netgex/rpc"
)

var searching = operation[wire.ComputerSearchRequest, *computerv1.SearchResponse]{
	name: "Search", invalid: "invalid_search_request", departed: "native-workspace", envelope: unnumbered,
	refusal: func(request *wire.ComputerSearchRequest, decided *workspacedomain.Failure) any {
		return wire.ComputerSearchRefusal{Request: request, Code: decided.Code, Source: decided.Source, Retry: "never"}
	},
	result: searchResult,
}

// Search is the desktop method of the opened search.
func Search(opened map[string]rpc.Method) func(workspacect.Factory[workspacect.SearchRequest], wire.Context) desktopenvelope.Method {
	return serve[workspacect.SearchRequest](opened, "computer.workspace.search", searching)
}

// Search searches one folder under the lease of this operation.
func (*Server) Search(ctx context.Context, in *computerv1.SearchRequest) (*computerv1.SearchResponse, error) {
	request := searchRequest(in)
	contract, call, err := lease(ctx, request)
	if err != nil {
		return nil, err
	}
	out, err := contract.Search(ctx, request)
	if err != nil {
		return nil, call.failed(err)
	}
	if out == nil {
		return nil, errMissing
	}
	// A mismatched owner result is unknown, never disclosed as success. The
	// result does not repeat the pattern.
	if request != (workspacect.SearchRequest{OwnerID: out.OwnerID, SessionID: out.SessionID, TaskID: out.TaskID, TaskEpoch: out.TaskEpoch, ParticipantID: out.ParticipantID,
		TurnID: out.TurnID, Generation: out.Generation, CallID: out.CallID, WorkspaceID: out.WorkspaceID, RelativePath: out.RelativePath, Pattern: request.Pattern}) {
		return nil, errCrossed
	}
	if len(out.Matches) > 100 {
		return nil, errInvalid
	}
	matches := make([]*computerv1.SearchMatch, 0, len(out.Matches))
	for _, match := range out.Matches {
		if !found(match, request.RelativePath) {
			return nil, errInvalid
		}
		matches = append(matches, &computerv1.SearchMatch{Path: match.Path, Line: match.Line, Text: match.Text, Truncated: match.Truncated})
	}
	return &computerv1.SearchResponse{OwnerId: out.OwnerID, SessionId: out.SessionID, TaskId: out.TaskID, TaskEpoch: out.TaskEpoch,
		ParticipantId: out.ParticipantID, TurnId: out.TurnID, Generation: out.Generation, CallId: out.CallID, WorkspaceId: out.WorkspaceID, RelativePath: out.RelativePath,
		Pattern: request.Pattern, Matches: matches, ResultLimited: out.ResultLimited, ScanLimited: out.ScanLimited, Unshown: unshown(out.Unshown)}, nil
}

func searchRequest(in *computerv1.SearchRequest) workspacect.SearchRequest {
	return workspacect.SearchRequest{OwnerID: in.GetOwnerId(), SessionID: in.GetSessionId(), TaskID: in.GetTaskId(), TaskEpoch: in.GetTaskEpoch(),
		ParticipantID: in.GetParticipantId(), TurnID: in.GetTurnId(), Generation: in.GetGeneration(), CallID: in.GetCallId(), WorkspaceID: in.GetWorkspaceId(), RelativePath: in.GetRelativePath(),
		Pattern: in.GetPattern()}
}

// found reports whether match is one line of a file in the selected folder.
func found(match workspacect.SearchMatch, selected string) bool {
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
		shown := wire.ComputerSearchMatch{Path: match.GetPath(), Line: desktopenvelope.Decimal(match.GetLine()), Text: match.GetText(), Truncated: match.GetTruncated()}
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
	return wire.ComputerSearchResponse{OwnerId: out.GetOwnerId(), SessionId: out.GetSessionId(), TaskId: out.GetTaskId(), TaskEpoch: desktopenvelope.Decimal(out.GetTaskEpoch()),
		ParticipantId: out.GetParticipantId(), TurnId: out.GetTurnId(), Generation: desktopenvelope.Decimal(out.GetGeneration()), CallId: out.GetCallId(), WorkspaceId: out.GetWorkspaceId(), RelativePath: out.GetRelativePath(),
		Pattern: out.GetPattern(), Matches: encoded, ResultLimited: out.GetResultLimited(), ScanLimited: out.GetScanLimited(), Unshown: unshownResult(out.GetUnshown())}, nil
}
