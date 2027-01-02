package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/tests/support/files"
	"github.com/legrch/farol/tests/support/memorygrants"
)

var listBody = naming(`"workspaceId":"workspace","relativePath":"a <b>/🌊"`)

// lists answers with what fill adds to a plain answer.
func lists(fill func(*workspacesvc.ListEntriesResult)) answers {
	return func(u *useCases) {
		u.list = func(workspacesvc.ListEntriesQuery) (*workspacesvc.ListEntriesResult, error) {
			out := &workspacesvc.ListEntriesResult{}
			fill(out)
			return out, nil
		}
	}
}

func listExchanges() map[string]exchange {
	entries := func(names ...string) answers {
		return lists(func(out *workspacesvc.ListEntriesResult) { out.Entries = names })
	}
	unshown := func(counts folder.Unshown) answers {
		return lists(func(out *workspacesvc.ListEntriesResult) { out.Entries, out.Unshown = []string{"one"}, counts })
	}
	many := make([]string, 501)
	for i := range many {
		many[i] = fmt.Sprintf("%03d%s", i, strings.Repeat("<", 252))
	}
	plain := entries("one", "two/")
	given := map[string]answers{
		"names and folders": entries("AGENTS.md", "one space.md", "日本語.md", "folder/", "<a> & \"b\"", "\u2028", "...", strings.Repeat("n", 255)+"/"),
		"cut short": lists(func(out *workspacesvc.ListEntriesResult) {
			out.Entries, out.Truncated = []string{"one"}, true
		}),
		"no entries":      entries(),
		"an empty list":   entries([]string{}...),
		"the most names":  entries(many[:500]...),
		"a name too many": entries(many...),
		"nothing but counts": lists(func(out *workspacesvc.ListEntriesResult) {
			out.Unshown = folder.Unshown{
				Links:        1,
				HardLinks:    2,
				Special:      3,
				Unnamed:      4,
				TooLarge:     5,
				NotText:      6,
				StoppedEarly: true,
			}
		}),
		"one count":     unshown(folder.Unshown{Unnamed: 4294967295}),
		"stopped early": unshown(folder.Unshown{StoppedEarly: true}),

		"path for a name":     entries("nested/file"),
		"path outside":        entries("../private"),
		"this folder":         entries("."),
		"the folder above":    entries("../"),
		"no name":             entries(""),
		"only a slash":        entries("/"),
		"two slashes":         entries("folder//"),
		"backslash":           entries(`a\b`),
		"file and folder":     entries("a", "a/"),
		"control character":   entries("bad\nname"),
		"delete character":    entries("bad\x7fname"),
		"name over its bound": entries(strings.Repeat("🌊", 64)),
		"name outside UTF-8":  entries("\xff"),
		"broken after a name": entries("good", "\xff"),
	}
	return joined(exchanges(listBody, plain), answered(listBody, given),
		map[string]exchange{
			"answer over the frame": {
				body:       listBody,
				answer:     plain,
				profile:    strings.Repeat("p", ipc.MaxFrameBytes),
				admissions: 1,
				calls:      1,
			},
			"the whole workspace": {
				body:       naming(`"workspaceId":"workspace","relativePath":"."`),
				answer:     plain,
				admissions: 1,
				calls:      1,
			},
		},
		refusedBodies(plain, map[string]string{
			"no path":       naming(`"workspaceId":"workspace","relativePath":""`),
			"path left out": naming(`"workspaceId":"workspace"`),
			"a pattern":     naming(`"workspaceId":"workspace","relativePath":".","pattern":"x"`),
		}))
}

func TestListGivesTheRecordedAnswers(t *testing.T) {
	serve := over(List(opened(t)))
	matchRecords(t, "list.json", listExchanges(), func(t *testing.T, e exchange) recorded { return e.run(t, serve) })
}

// The use case is asked for exactly what the body named.
func TestListAsksTheUseCaseForTheWholeRequest(t *testing.T) {
	var asked workspacesvc.ListEntriesQuery
	use := &useCases{list: func(query workspacesvc.ListEntriesQuery) (*workspacesvc.ListEntriesResult, error) {
		asked = query
		return nil, errors.New("asked")
	}}
	over(List(opened(t)))(func(context.Context) (workspaces, error) { return use, nil }, testPeer).
		Handle(context.Background(), envelope.Request{
			RequestID: "request",
			Body:      json.RawMessage(listBody),
		})
	if want := (workspacesvc.ListEntriesQuery{
		Expected:     testBinding,
		WorkspaceID:  "workspace",
		RelativePath: "a <b>/🌊",
	}); asked != want {
		t.Fatalf("asked %+v", asked)
	}
}

// CPU-only real policy and contract, with an injected filesystem boundary.
type listNativeFixture struct {
	files.Unasked
	result clientport.ListResult
	calls  int
	after  func()
}

func (w *listNativeFixture) Read(context.Context, clientport.ReadParams) (*clientport.ReadResult, error) {
	panic("unexpected read")
}
func (w *listNativeFixture) List(context.Context, clientport.ListParams) (*clientport.ListResult, error) {
	w.calls++
	if w.after != nil {
		w.after()
	}
	return &w.result, nil
}
func listFixture(t *testing.T) (envelope.Method, *listNativeFixture, *memorygrants.Grants, wire.ComputerListRequest, *int) {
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
		Capabilities: []authority.Capability{authority.List},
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
			Capabilities: []authority.Capability{authority.List},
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
	native := &listNativeFixture{result: clientport.ListResult{
		Entries:   []string{"AGENTS.md", "one space.md", "日本語.md", "folder/"},
		Truncated: true,
	}}
	contract := contracted(t, discoveryAccess{
		Grants: store,
		binding: authority.Binding{
			Identity:      participant.Grant.Identity,
			ParticipantID: "participant",
			TurnID:        "turn",
		},
	}, native, now)
	calls := new(int)
	method := List(opened(t))(dispatch(func(_ context.Context, expected authority.Binding) (workspaces, error) {
		*calls++
		if expected.TaskEpoch != 9007199254740993 {
			t.Fatal("counter narrowed")
		}
		return contract, nil
	}).calls(), wire.Context{
		ProfileId:         "profile",
		BackendGeneration: "backend",
	})
	request := wire.ComputerListRequest{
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
	}
	return method, native, store, request, calls
}
func TestListWireMapsExactBoundedNamesAndPartialState(t *testing.T) {
	method, native, _, body, calls := listFixture(t)
	out := invokeRead(t, method, body)
	var result wire.ComputerListResponse
	if out.Status != "ok" || wire.Validate("ComputerListResponse", out.Data) != nil || json.Unmarshal(out.Data, &result) != nil {
		t.Fatalf("invalid result %+v", out)
	}
	var entries []string
	if json.Unmarshal(result.Entries, &entries) != nil || !reflect.DeepEqual(entries, native.result.Entries) || !result.Truncated || result.TaskEpoch != body.TaskEpoch || result.Generation != body.Generation || result.CallId != body.CallId || *calls != 1 || native.calls != 1 {
		t.Fatal("list lost identity/partial state")
	}
	// Nothing left out: the answer carries no counts at all.
	native.result = clientport.ListResult{}
	out = invokeRead(t, method, body)
	if out.Status != "ok" || !strings.Contains(string(out.Data), `"entries":[]`) || strings.Contains(string(out.Data), `"truncated":true`) || strings.Contains(string(out.Data), `"unshown"`) {
		t.Fatal("empty result not explicit")
	}
	native.result = clientport.ListResult{Unshown: folder.Unshown{
		Links:   3,
		Special: 1,
	}}
	out = invokeRead(t, method, body)
	result = wire.ComputerListResponse{}
	if out.Status != "ok" || wire.Validate("ComputerListResponse", out.Data) != nil || json.Unmarshal(out.Data, &result) != nil || result.Unshown == nil || *result.Unshown != (wire.ComputerUnshown{
		Links:   3,
		Special: 1,
	}) {
		t.Fatalf("counts lost: %+v", out)
	}
}
func TestListWireRefusesRevocationBeforeAndAfterNative(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{
			false: "before",
			true:  "after",
		}[late], func(t *testing.T) {
			method, native, grant, body, _ := listFixture(t)
			revoke := func() { grant.RevokeParticipant("participant") }
			if late {
				native.after = revoke
			} else {
				revoke()
			}
			out := invokeRead(t, method, body)
			if out.Status != "refused" || out.Code != "COMPUTER_PARTICIPANT_NOT_FOUND" || wire.Validate("ComputerListRefusal", out.Data) != nil {
				t.Fatalf("revocation disclosed list %+v", out)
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
func TestListWireRejectsMalformedInputAndInvalidEntries(t *testing.T) {
	for _, body := range []string{`{}`, `{"ownerId":"owner","ownerId":"other"}`, `{"root":"/outside"}`} {
		method, native, _, _, calls := listFixture(t)
		out, err := method.Handle(context.Background(), envelope.Request{
			RequestID: "r",
			Body:      json.RawMessage(body),
		})
		if err != nil || out.Status != "refused" || *calls != 0 || native.calls != 0 {
			t.Fatal("invalid body reached owner")
		}
	}
	for _, entries := range [][]string{{"../private"}, {"."}, {".."}, {"nested/file"}, {"a", "a/"}, {"bad\nname"}, {strings.Repeat("🌊", 64)}, {"\xff"}, make([]string, 501)} {
		method, native, _, body, _ := listFixture(t)
		native.result.Entries = entries
		raw, _ := json.Marshal(body)
		out, err := method.Handle(context.Background(), envelope.Request{
			RequestID: "r",
			Body:      raw,
		})
		if err == nil || out != nil {
			t.Fatalf("malformed entries disclosed: %q", entries)
		}
	}
}
func TestListWireNeverResolvesAfterCancelOrFactoryUnknown(t *testing.T) {
	method, native, _, body, calls := listFixture(t)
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
	method = List(opened(t))(dispatch(func(context.Context, authority.Binding) (workspaces, error) {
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
