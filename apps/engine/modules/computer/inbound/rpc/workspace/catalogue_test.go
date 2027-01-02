package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	workspacesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/fake"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/farol/tests/support/computerfixture"
	"github.com/legrch/farol/tests/support/files"
	"github.com/legrch/farol/tests/support/memorygrants"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

// catalogues answers with what fill adds to a plain answer.
func catalogues(fill func(*workspacesvc.ListWorkspacesResult)) answers {
	return func(u *useCases) {
		u.catalogue = func(workspacesvc.ListWorkspacesQuery) (*workspacesvc.ListWorkspacesResult, error) {
			out := &workspacesvc.ListWorkspacesResult{
				Consistency: "twice-checked",
				Next:        "bootstrap",
			}
			fill(out)
			return out, nil
		}
	}
}

// brokenRoots are roots the wire does not know, by what is wrong.
func brokenRoots() map[string]workspace.Root {
	return map[string]workspace.Root{
		"root without a path":         {Device: "1", Inode: "2"},
		"root over its bound":         {Path: strings.Repeat("x", 4097), Device: "1", Inode: "2"},
		"root outside UTF-8":          {Path: "/\xff", Device: "1", Inode: "2"},
		"root without a device":       {Path: "/disposable", Inode: "2"},
		"device with a leading zero":  {Path: "/disposable", Device: "01", Inode: "2"},
		"device with a sign":          {Path: "/disposable", Device: "+1", Inode: "2"},
		"inode past its range":        {Path: "/disposable", Device: "1", Inode: "18446744073709551616"},
		"inode that is no number":     {Path: "/disposable", Device: "1", Inode: "0x2"},
		"inode with a space after it": {Path: "/disposable", Device: "1", Inode: "2 "},
	}
}

func catalogueExchanges() map[string]exchange {
	root := workspace.Root{
		Path:   "/disposable/<a>",
		Device: "18446744073709551615",
		Inode:  "0",
	}
	entries := func(found ...workspacesvc.CatalogueEntry) answers {
		return catalogues(func(out *workspacesvc.ListWorkspacesResult) { out.Workspaces = found })
	}
	usable := workspacesvc.CatalogueEntry{
		WorkspaceID:  "workspace",
		Root:         "/disposable/<a>",
		ApprovedRoot: root,
	}
	refused := func(code, source, stage, reason string) workspacesvc.CatalogueEntry {
		return workspacesvc.CatalogueEntry{
			WorkspaceID:  "refused",
			Root:         "/disposable",
			ApprovedRoot: root,
			Refusal: workspacesvc.CatalogueRefusal{
				Code:   code,
				Source: source,
				Stage:  stage,
				Reason: reason,
			},
		}
	}
	many := func(count int, path string) answers {
		found := make([]workspacesvc.CatalogueEntry, count)
		for i := range found {
			found[i] = workspacesvc.CatalogueEntry{
				WorkspaceID: fmt.Sprintf("work%d", i),
				Root:        path,
				ApprovedRoot: workspace.Root{
					Path:   path,
					Device: "1",
					Inode:  "2",
				},
			}
		}
		return entries(found...)
	}
	shared := usable
	shared.WorkspaceID, shared.WritableByOthers = "shared", true
	markedRefusal := refused("WORKSPACE_NOT_FOUND", "native-workspace", "", "")
	markedRefusal.WritableByOthers = true
	unnamed, rootless := usable, usable
	unnamed.WorkspaceID, rootless.Root = "", ""
	broken := refused("WORKSPACE_NOT_FOUND", "native-workspace", "", "")
	broken.Root, broken.ApprovedRoot = "\xff", workspace.Root{Path: "\xff"}
	plain := entries(usable)
	given := map[string]answers{
		"usable, shared and refused":           entries(usable, shared, refused("WORKSPACE_PATH_REFUSED", "native-workspace", "root", "unsafe_root"), refused("WORKSPACE_NOT_FOUND", "native-workspace", "", "")),
		"no workspaces":                        entries(),
		"an empty list":                        entries([]workspacesvc.CatalogueEntry{}...),
		"the same workspace twice":             entries(usable, usable),
		"the most workspaces":                  many(32, "/disposable"),
		"a workspace too many":                 many(33, "/disposable"),
		"answer over the frame":                many(32, "/"+strings.Repeat("<", 4095)),
		"refused with a private reason":        entries(refused("WORKSPACE_PATH_REFUSED", "native-workspace", "root", "/private/path")),
		"refused with an unknown code":         entries(refused("PRIVATE_CODE", "native-workspace", "root", "unsafe_root")),
		"refused by an unknown source":         entries(refused("WORKSPACE_NOT_FOUND", "a private source", "", "")),
		"refused with a root outside the wire": entries(broken),
		"refused and shared":                   entries(markedRefusal),
		"workspace without a name":             entries(unnamed),
		"workspace without a root":             entries(rootless),
		"broken after a workspace":             entries(usable, rootless),
		"no consistency":                       catalogues(func(out *workspacesvc.ListWorkspacesResult) { out.Consistency = "" }),
		"next step outside UTF-8":              catalogues(func(out *workspacesvc.ListWorkspacesResult) { out.Next = "\xff" }),
		"next step over its bound":             catalogues(func(out *workspacesvc.ListWorkspacesResult) { out.Next = strings.Repeat("x", 4097) }),
	}
	for name, root := range brokenRoots() {
		entry := usable
		entry.ApprovedRoot = root
		given[name] = entries(entry)
	}
	cases := joined(exchanges(identityBody, plain), answered(identityBody, given), refusedBodies(plain, map[string]string{
		"a workspace": naming(`"workspaceId":"workspace"`),
	}), map[string]exchange{
		"request ID outside the wire":    {body: identityBody, answer: plain, request: "bad id"},
		"profile outside the wire":       {body: identityBody, answer: plain, profile: "bad profile"},
		"operation ID on another body":   {body: "{}", answer: plain, operation: "operation"},
		"cancelled with an operation ID": {body: identityBody, answer: plain, operation: "operation", leaves: leavesBefore},
		"cancelled at a refused admission": {
			body:       identityBody,
			answer:     plain,
			admit:      refuses("AUTHORITY_EXPIRED", "task-grant"),
			leaves:     leavesAtAdmission,
			admissions: 1,
		},
	})
	return leavingAtAdmission(cases)
}

// leavingAtAdmission says that a use case is not asked for a caller that left
// while the lease was taken.
func leavingAtAdmission(cases map[string]exchange) map[string]exchange {
	left := cases["cancelled at admission"]
	left.calls = 0
	cases["cancelled at admission"] = left
	return cases
}

func TestCatalogueGivesTheRecordedAnswers(t *testing.T) {
	serve := over(Catalogue(opened(t)))
	matchRecords(t, "catalogue.json", catalogueExchanges(), func(t *testing.T, e exchange) recorded { return e.run(t, serve) })
}

// The use case is asked for exactly what the body named.
func TestCatalogueAsksTheUseCaseForTheWholeRequest(t *testing.T) {
	var asked workspacesvc.ListWorkspacesQuery
	use := &useCases{catalogue: func(query workspacesvc.ListWorkspacesQuery) (*workspacesvc.ListWorkspacesResult, error) {
		asked = query
		return nil, errors.New("asked")
	}}
	over(Catalogue(opened(t)))(func(context.Context) (workspaces, error) { return use, nil }, testPeer).
		Handle(context.Background(), envelope.Request{
			RequestID: "request",
			Body:      json.RawMessage(identityBody),
		})
	if want := (workspacesvc.ListWorkspacesQuery{Expected: testBinding}); asked != want {
		t.Fatalf("asked %+v", asked)
	}
}

// A refusal the module would never publish is not shown either.
func TestACatalogueEntryIsCheckedAgainstTheWire(t *testing.T) {
	refusal := workspacesvc.CatalogueRefusal{
		Code:   "WORKSPACE_PATH_REFUSED",
		Source: "native-workspace",
		Stage:  "root",
		Reason: "unsafe_root",
	}
	show := func(refusal workspacesvc.CatalogueRefusal) error {
		entry, err := catalogueEntry(workspacesvc.CatalogueEntry{
			WorkspaceID: "refused",
			Refusal:     refusal,
		})
		if err != nil {
			return err
		}
		_, err = catalogueResult(&computerv1.CatalogueResponse{Workspaces: []*computerv1.CatalogueEntry{entry}})
		return err
	}
	if err := show(refusal); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*workspacesvc.CatalogueRefusal){
		func(r *workspacesvc.CatalogueRefusal) { r.Reason = "/private/path" },
		func(r *workspacesvc.CatalogueRefusal) { r.Stage = "elsewhere" },
		func(r *workspacesvc.CatalogueRefusal) { r.Source = "a private source" },
		func(r *workspacesvc.CatalogueRefusal) { r.Code = "\xff" },
	} {
		changed := refusal
		change(&changed)
		if show(changed) == nil {
			t.Errorf("shown: %+v", changed)
		}
	}
}

func TestCatalogueRefusalIsReallowlistedAtTheBoundary(t *testing.T) {
	type shown workspacesvc.CatalogueRefusal
	for _, tc := range []struct {
		in   shown
		want shown
	}{
		{shown{"WORKSPACE_PATH_REFUSED", "native-workspace", "root", "unsafe_root"}, shown{"WORKSPACE_PATH_REFUSED", "native-workspace", "root", "unsafe_root"}},
		{shown{"WORKSPACE_PATH_REFUSED", "native-workspace", "root", "/private/path"}, shown{"WORKSPACE_PATH_REFUSED", "native-workspace", "", ""}},
		{shown{"WORKSPACE_NOT_FOUND", "native-workspace", "root", "unsafe_root"}, shown{"WORKSPACE_NOT_FOUND", "native-workspace", "", ""}},
		{shown{"PRIVATE_NATIVE_DETAIL", "native-workspace", "", ""}, shown{"WORKSPACE_HELPER_FAILED", "native-workspace", "", ""}},
		{shown{"WORKSPACE_NOT_FOUND", "private-setting", "", ""}, shown{"WORKSPACE_HELPER_FAILED", "native-workspace", "", ""}},
	} {
		if got := publishedRefusal(workspacesvc.CatalogueRefusal(tc.in)); got != workspacesvc.CatalogueRefusal(tc.want) {
			t.Fatalf("%+v became %+v, want %+v", tc.in, got, tc.want)
		}
	}
}

// discovery is one of the two calls that tell a caller where it may work.
type discovery struct {
	name    string
	body    string
	refusal string
	serve   served
}

func discoveries(t *testing.T) []discovery {
	return []discovery{
		{"computer.workspace.catalogue", identityBody, "ComputerCatalogueRefusal", over(Catalogue(opened(t)))},
		{"computer.workspace.bootstrap", naming(`"workspaceId":"workspace","relativeDirectory":"a/b"`), "ComputerBootstrapRefusal", over(Bootstrap(opened(t)))},
	}
}

func TestDiscoveryAdmitsNoAuthorityFromItsBody(t *testing.T) {
	for _, found := range discoveries(t) {
		calls := 0
		sentinel := errors.New("factory outcome unknown")
		method := found.serve(func(context.Context) (workspaces, error) { calls++; return nil, sentinel }, testPeer)
		foreign := []string{found.body + " {}", strings.Replace(found.body, `"owner"`, `"\ud800"`, 1), strings.Replace(found.body, `"9007199254740993"`, `"01"`, 1)}
		for _, field := range []string{"root", "approvedRoot", "grants", "home", "positiveAdmission"} {
			foreign = append(foreign, strings.TrimSuffix(found.body, "}")+`,"`+field+`":{}}`)
		}
		for _, body := range foreign {
			out, err := method.Handle(context.Background(), envelope.Request{
				RequestID: "r",
				Body:      json.RawMessage(body),
			})
			if err != nil || out == nil || out.Status != "refused" || calls != 0 || wire.Validate(found.refusal, out.Data) != nil {
				t.Fatalf("%s reached the factory: %v %+v calls=%d", body, err, out, calls)
			}
		}
		// Nothing of a failure is kept for the next call.
		for n := range 2 {
			out, err := method.Handle(context.Background(), envelope.Request{
				RequestID: fmt.Sprintf("r%d", n),
				Body:      json.RawMessage(found.body),
			})
			if out != nil || !errors.Is(err, sentinel) || calls != n+1 {
				t.Fatal("factory failure was rewritten, cached or replayed")
			}
		}
	}
}

// In-memory access and workspace doubles only. No native filesystem, process,
// provider, production owner or durable fixed lease is qualified by this fixture.
type discoveryAccess struct {
	*memorygrants.Grants
	binding authority.Binding
}

func (a discoveryAccess) Binding() authority.Binding { return a.binding }

type discoveryWorkspace struct {
	files.Unasked
	reads int
	lists int
}

func (n *discoveryWorkspace) Inspect(ctx context.Context, r clientport.ListParams) (*clientport.DirectoryBinding, error) {
	out, err := n.List(ctx, r)
	if err != nil {
		return nil, err
	}
	return out.Binding, nil
}

func (n *discoveryWorkspace) List(_ context.Context, r clientport.ListParams) (*clientport.ListResult, error) {
	n.lists++
	return &clientport.ListResult{Binding: &clientport.DirectoryBinding{
		RelativePath:     r.RelativePath,
		Root:             r.Workspace.Root,
		ApprovedRoot:     r.Workspace.ApprovedRoot,
		Physical:         discoveryWitness,
		ApprovedPhysical: discoveryWitness,
	}}, nil
}
func (n *discoveryWorkspace) Read(_ context.Context, r clientport.ReadParams) (*clientport.ReadResult, error) {
	n.reads++
	switch r.RelativePath {
	case "AGENTS.md":
		return &clientport.ReadResult{
			Text:             "🌊",
			Bytes:            4,
			SHA256:           strings.Repeat("a", 64),
			Physical:         discoveryWitness,
			ApprovedPhysical: discoveryWitness,
		}, nil
	case "a/AGENTS.md":
		return nil, authority.Fail("WORKSPACE_NOT_FOUND", "native-workspace")
	case "a/b/AGENTS.md":
		return nil, authority.Fail("WORKSPACE_NOT_TEXT", "native-workspace")
	default:
		return nil, errors.New("unexpected instruction path")
	}
}
func discoveryContract(t *testing.T) (workspaces, *discoveryWorkspace) {
	t.Helper()
	now := time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)
	approval := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 17,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "workspace",
			Root:        "/disposable",
			Access:      authority.ReadAccess,
			RootIdentity: authority.RootIdentity{
				Device: "18446744073709551615",
				Inode:  "9007199254740993",
			},
		}},
		Capabilities: []authority.Capability{authority.Read, authority.List},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    now.Add(time.Hour),
	}
	grant, err := authority.Derive(approval, authority.Admission{
		AuthorityID: "authority",
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 9007199254740993,
		},
		ComputerID:         "computer",
		ComputerGeneration: 17,
		Policy: authority.Policy{
			Workspaces: []authority.Scope{{
				WorkspaceID: "workspace",
				Root:        "/disposable",
				Mode:        authority.Subtree,
				Access:      authority.ReadAccess,
			}},
			Capabilities: []authority.Capability{authority.Read, authority.List},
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
	native := &discoveryWorkspace{}
	selected := discoveryAccess{
		Grants: store,
		binding: authority.Binding{
			Identity:      grant.Identity,
			ParticipantID: "participant",
			TurnID:        "turn",
		},
	}
	return contracted(t, selected, native, now), native
}

func TestDiscoveryOwningContractMapsExactCorrelationAndVariants(t *testing.T) {
	for i, found := range discoveries(t) {
		contract, native := discoveryContract(t)
		calls := 0
		method := found.serve(func(context.Context) (workspaces, error) { calls++; return contract, nil }, testPeer)
		out, err := method.Handle(context.Background(), envelope.Request{
			RequestID: "r",
			Body:      json.RawMessage(found.body),
		})
		if err != nil || out == nil || out.Status != "ok" || calls != 1 {
			t.Fatalf("%d: %v %+v selections=%d", i, err, out, calls)
		}
		var result map[string]json.RawMessage
		if json.Unmarshal(out.Data, &result) != nil {
			t.Fatal("invalid data")
		}
		var expected map[string]json.RawMessage
		if json.Unmarshal([]byte(found.body), &expected) != nil {
			t.Fatal("invalid fixture")
		}
		for key, value := range expected {
			if !bytes.Equal(value, result[key]) {
				t.Fatalf("lost %s", key)
			}
		}
		if i == 0 {
			var entries []wire.ComputerCatalogueEntry
			if json.Unmarshal(result["workspaces"], &entries) != nil || len(entries) != 1 || entries[0].WorkspaceId != "workspace" || entries[0].Root == nil || *entries[0].Root != "/disposable" || entries[0].ApprovedRoot.Device != "18446744073709551615" || entries[0].ApprovedRoot.Inode != "9007199254740993" || native.reads != 0 || native.lists != 2 {
				t.Fatal("catalogue mapping or defined two-pass observation lost")
			}
		} else {
			var instructions []map[string]any
			if json.Unmarshal(result["instructions"], &instructions) != nil || len(instructions) != 3 || instructions[0]["status"] != "read" || instructions[0]["text"] != "🌊" || instructions[0]["bytes"] != "4" || instructions[1]["status"] != "not_found" || instructions[2]["status"] != "unavailable" || instructions[2]["code"] != "WORKSPACE_NOT_TEXT" || string(result["complete"]) != "false" || native.reads != 6 || native.lists != 2 {
				t.Fatal("closed instruction facts/boolean or defined two-pass observation lost")
			}
		}
	}
}

// The exact envelope counts too: an answer that fits by itself is refused when
// it does not fit in its frame.
func TestDiscoveryBoundsTheWholeFrame(t *testing.T) {
	const width = 4095 // of a path after its slash
	paths := make([]string, 64)
	method := over(Catalogue(opened(t)))(func(context.Context) (workspaces, error) {
		use := &useCases{}
		catalogues(func(out *workspacesvc.ListWorkspacesResult) {
			for i := range len(paths) / 2 {
				out.Workspaces = append(out.Workspaces, workspacesvc.CatalogueEntry{
					WorkspaceID: fmt.Sprintf("work%d", i),
					Root:        paths[2*i],
					ApprovedRoot: workspace.Root{
						Path:   paths[2*i+1],
						Device: "1",
						Inode:  "2",
					},
				})
			}
		})(use)
		return use, nil
	}, testPeer)
	request := "r"
	// frame asks with so many characters that take five bytes more on the wire.
	frame := func(escapes int) (*envelope.Outcome, int) {
		for i := range paths {
			count := min(escapes, width)
			paths[i] = "/" + strings.Repeat("<", count) + strings.Repeat("x", width-count)
			escapes -= count
		}
		if escapes != 0 {
			t.Fatal("fixture capacity insufficient")
		}
		out, err := method.Handle(context.Background(), envelope.Request{
			RequestID: request,
			Body:      json.RawMessage(identityBody),
		})
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := json.Marshal(wire.Response{
			Jsonrpc: "2.0",
			Id:      &request,
			Result: &wire.Outcome{
				Status:    out.Status,
				RequestId: request,
				Context:   testPeer,
				Data:      out.Data,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return out, len(encoded)
	}
	_, base := frame(0)
	room := (ipc.MaxFrameBytes - base) / 5
	if out, size := frame(room); out.Status != "ok" || size > ipc.MaxFrameBytes || size+5 <= ipc.MaxFrameBytes || len(out.Data)+5 >= ipc.MaxFrameBytes {
		t.Fatalf("the largest answer: %s in %d bytes", out.Status, size)
	}
	if out, _ := frame(room + 1); out.Status != "refused" || out.Code != "output_bound" || bytes.Contains(out.Data, []byte(`\u003c`)) {
		t.Fatalf("an answer over the frame: %s %s", out.Status, out.Code)
	}
}

func TestDiscoveryKeepsAnUnknownOutcomeOnThePipe(t *testing.T) {
	for _, found := range discoveries(t) {
		if !wire.KnownMethod(found.name) || wire.RequiresOperationID(found.name) {
			t.Fatal("discovery method is not a canonical read")
		}
		calls := 0
		method := found.serve(func(context.Context) (workspaces, error) {
			calls++
			return nil, errors.New("private unknown factory error")
		}, testPeer)
		ask := func(operation *string, peer wire.Context) wire.Request {
			return wire.Request{
				Method: found.name,
				Params: wire.Call{
					Context:     &peer,
					OperationId: operation,
					Body:        json.RawMessage(found.body),
				},
			}
		}
		if got := converse(t, nil, ask(nil, testPeer)); got[0].Result.Status != "unavailable" {
			t.Fatal("unregistered method was dispatched")
		}
		operation, stale := "operation", testPeer
		stale.BackendGeneration = "other"
		got := converse(t, map[string]envelope.Method{found.name: method}, ask(nil, testPeer), ask(&operation, testPeer), ask(nil, stale))
		if unknown := got[0].Result; unknown == nil || unknown.Status != "unknown" || unknown.RequestId != seq(2) || unknown.Context != testPeer || unknown.OperationId != nil || len(unknown.Data) != 0 {
			t.Fatalf("unknown outcome/correlation lost: %+v", got[0])
		}
		if got[1].Error == nil || got[2].Error == nil || calls != 1 {
			t.Fatalf("an operation ID or a stale context reached the factory: %d", calls)
		}
	}
}

// converse asks a server of methods one request after another.
func converse(t *testing.T, methods map[string]envelope.Method, requests ...wire.Request) []wire.Response {
	t.Helper()
	server, err := desktopserver.New(desktopserver.Config{
		BuildID:    "build",
		ProfileID:  testPeer.ProfileId,
		Generation: testPeer.BackendGeneration,
		Methods:    methods,
	})
	if err != nil {
		t.Fatal(err)
	}
	hello := wire.Request{
		Method: "core.handshake",
		Params: wire.Call{Body: json.RawMessage(`{"protocolMajor":2,"protocolMinor":0,"buildId":"build","profileId":"test"}`)},
	}
	var input, output bytes.Buffer
	for i, request := range append([]wire.Request{hello}, requests...) {
		request.Jsonrpc, request.Id = "2.0", seq(uint64(i+1))
		encoded, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		if err := ipc.WriteFrame(&input, encoded); err != nil {
			t.Fatal(err)
		}
	}
	if err := server.Serve(context.Background(), io.NopCloser(&input), readWriter{Writer: &output}); err != nil {
		t.Fatal(err)
	}
	answers := make([]wire.Response, len(requests)+1)
	for i := range answers {
		raw, err := ipc.ReadFrame(&output)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &answers[i]); err != nil {
			t.Fatal(err)
		}
	}
	return answers[1:]
}

// A service without a lease refuses: valid correlation on the wire makes none.
func TestDiscoveryDoesNotCreateAnExecutionLease(t *testing.T) {
	route := &workspacefixture.Route{}
	unleased := workspacesvc.New(workspacesvc.Deps{
		Clock: fake.Clock{},
		Route: computerfixture.Route(route.Current),
	})
	for _, found := range discoveries(t) {
		calls := 0
		out, err := found.serve(func(context.Context) (workspaces, error) { calls++; return unleased, nil }, testPeer).
			Handle(context.Background(), envelope.Request{
				RequestID: "r",
				Body:      json.RawMessage(found.body),
			})
		if err != nil || out.Status != "refused" || out.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || calls != 1 {
			t.Fatal("wire manufactured an execution lease")
		}
		var refused struct {
			Source string
			Retry  string
		}
		if json.Unmarshal(out.Data, &refused) != nil || refused.Source != "authority-store" || refused.Retry != "never" {
			t.Fatal("lease prerequisite refusal lost")
		}
	}
}

// A contract that came with a failure, or for a caller that left, is not asked.
func TestDiscoveryAsksNoContractOfAFailedSelection(t *testing.T) {
	for _, found := range discoveries(t) {
		contract, native := discoveryContract(t)
		sentinel := errors.New("selection outcome unknown despite nonnil result")
		request := envelope.Request{
			RequestID: "r",
			Body:      json.RawMessage(found.body),
		}
		out, err := found.serve(func(context.Context) (workspaces, error) { return contract, sentinel }, testPeer).Handle(context.Background(), request)
		if out != nil || !errors.Is(err, sentinel) || native.reads != 0 || native.lists != 0 {
			t.Fatal("factory failure invoked Computer")
		}
		ctx, cancel := context.WithCancel(context.Background())
		out, err = found.serve(func(context.Context) (workspaces, error) { cancel(); return contract, nil }, testPeer).Handle(ctx, request)
		if err != nil || out.Code != "WORKSPACE_REQUEST_CANCELLED" || native.reads != 0 || native.lists != 0 {
			t.Fatal("cancelled selection invoked Computer")
		}
	}
}

// discoveryWitness is the live root a port double reports for every open.
var discoveryWitness = workspace.Root{
	Path:   "/work",
	Device: "1",
	Inode:  "2",
}
