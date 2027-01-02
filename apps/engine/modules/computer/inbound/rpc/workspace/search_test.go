package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/fake"
	"github.com/legrch/farol/tests/support/computerfixture"
	"github.com/legrch/farol/tests/support/files"
	"github.com/legrch/farol/tests/support/memorygrants"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

var searchBody = naming(`"workspaceId":"workspace","relativePath":"folder","pattern":"<a> & 🌊"`)

// finds answers with what fill adds to a plain answer.
func finds(fill func(*workspacesvc.SearchFilesResult)) answers {
	return func(u *useCases) {
		u.search = func(workspacesvc.SearchFilesQuery) (*workspacesvc.SearchFilesResult, error) {
			out := &workspacesvc.SearchFilesResult{}
			fill(out)
			return out, nil
		}
	}
}

func searchExchanges() map[string]exchange {
	matches := func(found ...workspace.Match) answers {
		return finds(func(out *workspacesvc.SearchFilesResult) { out.Matches = found })
	}
	at := func(path string) answers {
		return matches(workspace.Match{
			Path: path,
			Line: 1,
			Text: "text",
		})
	}
	says := func(text string) answers {
		return matches(workspace.Match{
			Path: "folder/file",
			Line: 1,
			Text: text,
		})
	}
	many := func(count int, path, text string) answers {
		found := make([]workspace.Match, count)
		for i := range found {
			found[i] = workspace.Match{
				Path: "folder/" + path,
				Line: uint64(i + 1),
				Text: text,
			}
		}
		return matches(found...)
	}
	plain := at("folder/file")
	given := map[string]answers{
		"matches": matches(
			workspace.Match{
				Path:      "folder/日本語 with spaces.md",
				Line:      9007199254740991,
				Text:      "🌊\t<a> & \"b\"\u2028",
				Truncated: true,
			},
			workspace.Match{
				Path: "folder",
				Line: 1,
			},
			workspace.Match{
				Path: "folder",
				Line: 1,
			},
		),
		"no matches":    matches(),
		"an empty list": matches([]workspace.Match{}...),
		"limited": finds(func(out *workspacesvc.SearchFilesResult) {
			out.Matches, out.ResultLimited = []workspace.Match{{Path: "folder/file", Line: 2, Text: "text"}}, true
		}),
		"scan limited": finds(func(out *workspacesvc.SearchFilesResult) {
			out.ScanLimited, out.Unshown = true, folder.Unshown{
				TooLarge:     2,
				NotText:      1,
				StoppedEarly: true,
			}
		}),
		"the most matches":      many(100, "file", "text"),
		"a match too many":      many(101, "file", "text"),
		"answer over the frame": many(100, strings.Repeat("<", 4000), strings.Repeat("<", 500)),
		"longest text":          says(strings.Repeat("🌊", 500)),
		"timeout":               failing(authority.Fail("WORKSPACE_SEARCH_TIMEOUT", "native-workspace")),
		"timeout elsewhere":     failing(authority.Fail("WORKSPACE_SEARCH_TIMEOUT", "contract")),

		"path outside":           at("../private"),
		"path above":             at("folder/../private"),
		"path from the root":     at("/folder/file"),
		"path in another folder": at("other/file"),
		"path beside the folder": at("folder2/file"),
		"this folder":            at("folder/."),
		"no path given":          at(""),
		"path to a folder":       at("folder/"),
		"path with a backslash":  at(`folder/a\b`),
		"path with a control":    at("folder/a\tb"),
		"path over its bound":    at("folder/" + strings.Repeat("x", 4090)),
		"path outside UTF-8":     at("folder/\xff"),
		"no line":                matches(workspace.Match{Path: "folder/file"}),
		"line past its range": matches(workspace.Match{
			Path: "folder/file",
			Line: 9007199254740992,
		}),
		"text over its bound": says(strings.Repeat("x", 501)),
		"text of two lines":   says("bad\nline"),
		"text with a delete":  says("bad\x7ftext"),
		"text outside UTF-8":  says("\xff"),
		"broken after a match": matches(workspace.Match{
			Path: "folder/file",
			Line: 1,
		}, workspace.Match{Path: "folder/file"}),
	}
	return joined(exchanges(searchBody, plain), answered(searchBody, given),
		answered(naming(`"workspaceId":"workspace","relativePath":".","pattern":"x"`), map[string]answers{
			"anywhere in the workspace": at("any/file"),
			"outside the workspace":     at("../file"),
		}),
		refusedBodies(plain, map[string]string{
			"no path":          naming(`"workspaceId":"workspace","relativePath":"","pattern":"x"`),
			"no pattern":       naming(`"workspaceId":"workspace","relativePath":".","pattern":""`),
			"pattern left out": naming(`"workspaceId":"workspace","relativePath":"."`),
		}))
}

func TestSearchGivesTheRecordedAnswers(t *testing.T) {
	serve := over(Search(opened(t)))
	matchRecords(t, "search.json", searchExchanges(), func(t *testing.T, e exchange) recorded { return e.run(t, serve) })
}

// The use case is asked for exactly what the body named.
func TestSearchAsksTheUseCaseForTheWholeRequest(t *testing.T) {
	var asked workspacesvc.SearchFilesQuery
	use := &useCases{search: func(query workspacesvc.SearchFilesQuery) (*workspacesvc.SearchFilesResult, error) {
		asked = query
		return nil, errors.New("asked")
	}}
	over(Search(opened(t)))(func(context.Context) (workspaces, error) { return use, nil }, testPeer).
		Handle(context.Background(), envelope.Request{
			RequestID: "request",
			Body:      json.RawMessage(searchBody),
		})
	if want := (workspacesvc.SearchFilesQuery{
		Expected:     testBinding,
		WorkspaceID:  "workspace",
		RelativePath: "folder",
		Pattern:      "<a> & 🌊",
	}); asked != want {
		t.Fatalf("asked %+v", asked)
	}
}

// CPU-only real policy and contract, with an injected filesystem boundary.
type searchCurrentFixture struct {
	binding authority.Binding
}

func (s searchCurrentFixture) WithCurrent(_ context.Context, inspect func(*authority.Binding) error) error {
	return inspect(&s.binding)
}

type searchNativeFixture struct {
	files.Unasked
	result clientport.SearchResult
	calls  int
	after  func()
}

func (w *searchNativeFixture) Read(context.Context, clientport.ReadParams) (*clientport.ReadResult, error) {
	panic("unexpected read")
}
func (w *searchNativeFixture) List(context.Context, clientport.ListParams) (*clientport.ListResult, error) {
	panic("unexpected list")
}
func (w *searchNativeFixture) Search(_ context.Context, in clientport.SearchParams) (*clientport.SearchResult, error) {
	w.calls++
	w.result.Binding = &clientport.DirectoryBinding{
		Root:         in.Workspace.Root,
		RelativePath: in.RelativePath,
		ApprovedRoot: in.Workspace.ApprovedRoot,
	}
	if w.after != nil {
		w.after()
	}
	return &w.result, nil
}
func searchFixture(t *testing.T) (envelope.Method, *searchNativeFixture, *memorygrants.Grants, wire.ComputerSearchRequest, *int) {
	t.Helper()
	now := time.UnixMilli(1791000000000)
	approval := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 7,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "workspace",
			Root:        "/fixture",
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
		}},
		Capabilities: []authority.Capability{authority.Search},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    now.Add(time.Hour),
	}
	grant, err := authority.Derive(approval, authority.Admission{
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 9007199254740993,
		},
		AuthorityID:        "authority",
		ComputerID:         "computer",
		ComputerGeneration: 7,
		Policy: authority.Policy{
			Workspaces: []authority.Scope{{
				WorkspaceID: "workspace",
				Root:        "/fixture",
				Mode:        authority.Subtree,
				Access:      authority.ReadAccess,
			}},
			Capabilities: []authority.Capability{authority.Search},
			Network:      authority.NoNetwork,
			Commands:     authority.NoCommands,
			ExpiresAt:    now.Add(time.Hour),
		},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	participant, err := authority.Create(*grant, authority.ParticipantAdmission{
		ParticipantID:     "participant",
		Role:              authority.Main,
		MutationOwnership: authority.NoOwnership,
	})
	if err != nil {
		t.Fatal(err)
	}
	store := memorygrants.New()
	store.PutApproval(approval)
	store.PutParticipant(*participant)
	native := &searchNativeFixture{result: clientport.SearchResult{
		Matches: []workspace.Match{{
			Path:      "日本語 with spaces.md",
			Line:      9007199254740991,
			Text:      "🌊\tmatch",
			Truncated: true,
		}},
		ResultLimited: true,
		ScanLimited:   true,
	}}
	issuer, err := executioncap.New(store, searchCurrentFixture{authority.Binding{
		Identity:      participant.Grant.Identity,
		ParticipantID: participant.ParticipantID,
		TurnID:        "turn",
	}}, fake.Clock{At: now}, connector.ExecutionCeiling{
		Participant: *participant,
		Approval:    approval,
	})
	if err != nil {
		t.Fatal(err)
	}
	calls := new(int)
	route := &checkedSearch{
		Route:  workspacefixture.Route{Files: native},
		issuer: issuer,
		t:      t,
		calls:  calls,
	}
	service := workspacesvc.New(workspacesvc.Deps{
		Clock: fake.Clock{At: now},
		Route: computerfixture.Route(route.Current),
	})
	method := Search(opened(t))(Serve(service), wire.Context{
		ProfileId:         "profile",
		BackendGeneration: "backend",
	})
	request := wire.ComputerSearchRequest{
		OwnerId:       "owner",
		SessionId:     "session",
		TaskId:        "task",
		TaskEpoch:     "9007199254740993",
		ParticipantId: "participant",
		TurnId:        "turn",
		Generation:    "18446744073709551615",
		CallId:        "call",
		WorkspaceId:   "workspace",
		RelativePath:  ".",
		Pattern:       "match",
	}
	return method, native, store, request, calls
}
func TestSearchWireMapsExactBoundedMatchesAndPartialState(t *testing.T) {
	method, native, _, body, calls := searchFixture(t)
	out := invokeRead(t, method, body)
	var result wire.ComputerSearchResponse
	if out.Status != "ok" || wire.Validate("ComputerSearchResponse", out.Data) != nil || json.Unmarshal(out.Data, &result) != nil {
		t.Fatalf("invalid result %+v", out)
	}
	var matches []wire.ComputerSearchMatch
	if json.Unmarshal(result.Matches, &matches) != nil || len(matches) != 1 || matches[0].Path != native.result.Matches[0].Path || matches[0].Line != "9007199254740991" || !matches[0].Truncated || !result.ResultLimited || !result.ScanLimited || result.Pattern != body.Pattern || result.TaskEpoch != body.TaskEpoch || result.Generation != body.Generation || result.CallId != body.CallId || *calls != 1 || native.calls != 1 {
		t.Fatal("search lost identity/partial state")
	}
	// Nothing passed over: the answer carries no counts at all.
	native.result = clientport.SearchResult{}
	out = invokeRead(t, method, body)
	if out.Status != "ok" || !strings.Contains(string(out.Data), `"matches":[]`) || !strings.Contains(string(out.Data), `"resultLimited":false`) || !strings.Contains(string(out.Data), `"scanLimited":false`) || strings.Contains(string(out.Data), `"unshown"`) {
		t.Fatal("empty result not explicit")
	}
	native.result = clientport.SearchResult{
		ScanLimited: true,
		Unshown: folder.Unshown{
			TooLarge:     2,
			NotText:      1,
			StoppedEarly: true,
		},
	}
	out = invokeRead(t, method, body)
	result = wire.ComputerSearchResponse{}
	if out.Status != "ok" || wire.Validate("ComputerSearchResponse", out.Data) != nil || json.Unmarshal(out.Data, &result) != nil || result.Unshown == nil || *result.Unshown != (wire.ComputerUnshown{
		TooLarge:     2,
		NotText:      1,
		StoppedEarly: true,
	}) {
		t.Fatalf("counts lost: %+v", out)
	}
}
func TestSearchWireRefusesRevocationBeforeAndAfterNative(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{
			false: "before",
			true:  "after",
		}[late], func(t *testing.T) {
			method, native, grant, body, _ := searchFixture(t)
			revoke := func() { grant.RevokeParticipant("participant") }
			if late {
				native.after = revoke
			} else {
				revoke()
			}
			out := invokeRead(t, method, body)
			if out.Status != "refused" || out.Code != "COMPUTER_PARTICIPANT_NOT_FOUND" || wire.Validate("ComputerSearchRefusal", out.Data) != nil {
				t.Fatalf("revocation disclosed search %+v", out)
			}
			expected := 0
			if late {
				expected = 1
			}
			if native.calls != expected {
				t.Fatal("wrong native count")
			}
		})
	}
}
func TestSearchWireRejectsMalformedInputAndInvalidMatches(t *testing.T) {
	for _, body := range []string{`{}`, `{"ownerId":"owner","ownerId":"other"}`, `{"root":"/outside"}`} {
		method, native, _, _, calls := searchFixture(t)
		out, err := method.Handle(context.Background(), envelope.Request{
			RequestID: "r",
			Body:      json.RawMessage(body),
		})
		if err != nil || out.Status != "refused" || *calls != 0 || native.calls != 0 {
			t.Fatal("invalid body reached owner")
		}
	}
	for _, match := range []workspace.Match{
		{
			Path: "../private",
			Line: 1,
		}, {
			Path: ".",
			Line: 1,
		}, {
			Path: "/outside",
			Line: 1,
		}, {
			Path: "file",
			Line: 0,
		}, {
			Path: "file",
			Line: 9007199254740992,
		},
		{
			Path: "file",
			Line: 1,
			Text: strings.Repeat("🌊", 501),
		}, {
			Path: "file",
			Line: 1,
			Text: "bad\nline",
		}, {
			Path: "file",
			Line: 1,
			Text: "\xff",
		},
	} {
		method, native, _, body, _ := searchFixture(t)
		native.result.Matches = []workspace.Match{match}
		raw, _ := json.Marshal(body)
		out, err := method.Handle(context.Background(), envelope.Request{
			RequestID: "r",
			Body:      raw,
		})
		if err == nil && out != nil && out.Status == "ok" {
			t.Fatal("malformed match disclosed")
		}
		if native.calls != 1 {
			t.Fatal("invalid result repeated native search")
		}
	}
	method, native, _, body, calls := searchFixture(t)
	raw, _ := json.Marshal(body)
	out, err := method.Handle(context.Background(), envelope.Request{
		RequestID:   "r",
		OperationID: "unexpected",
		Body:        raw,
	})
	if err != nil || out.Status != "refused" || *calls != 0 || native.calls != 0 {
		t.Fatal("effect operation ID reached Search")
	}
}
func TestSearchWireNeverResolvesAfterCancelOrFactoryUnknown(t *testing.T) {
	method, native, _, body, calls := searchFixture(t)
	raw, _ := json.Marshal(body)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := method.Handle(ctx, envelope.Request{
		RequestID: "r",
		Body:      raw,
	})
	if err != nil || out.Status != "refused" || *calls != 0 || native.calls != 0 {
		t.Fatal("cancel reached owner")
	}
	sentinel := errors.New("original admission unknown")
	attempts := 0
	method = Search(opened(t))(dispatch(func(context.Context, authority.Binding) (workspaces, error) {
		attempts++
		return nil, sentinel
	}).calls(), wire.Context{
		ProfileId:         "profile",
		BackendGeneration: "backend",
	})
	out, err = method.Handle(context.Background(), envelope.Request{
		RequestID: "r",
		Body:      raw,
	})
	if out != nil || !errors.Is(err, sentinel) || attempts != 1 {
		t.Fatal("factory unknown changed or retried")
	}
}

func TestSearchWireBoundsWholeEscapedResponse(t *testing.T) {
	method, native, _, body, _ := searchFixture(t)
	for i := 0; i < 100; i++ {
		native.result.Matches = append(native.result.Matches, workspace.Match{
			Path: strings.Repeat("<", 4000),
			Line: uint64(i + 1),
			Text: strings.Repeat("<", 500),
		})
	}
	native.result.Matches = native.result.Matches[1:]
	out := invokeRead(t, method, body)
	if out.Status != "refused" || out.Code != "output_bound" || strings.Contains(string(out.Data), "\\u003c") || native.calls != 1 {
		t.Fatal("oversized escaped matches disclosed", out.Status, out.Code)
	}
}

type checkedSearch struct {
	workspacefixture.Route
	issuer *executioncap.Capability
	t      *testing.T
	calls  *int
}

func (r *checkedSearch) Current() (capabilityport.ReadRoute, error) {
	return r, nil
}

func (r *checkedSearch) Select(ctx context.Context, params capabilityport.ReadRouteSelectParams) (capabilityport.ExecutionAccessRepository, error) {
	expected := params.Expected
	kind := params.Kind

	(*r.calls)++
	if expected.TaskEpoch != 9007199254740993 || kind != authority.Search {
		r.t.Fatal("counter narrowed or wrong capability")
	}
	return r.issuer.Select(ctx, capabilityport.ReadRouteSelectParams{
		Expected: expected,
		Kind:     kind,
	})
}
