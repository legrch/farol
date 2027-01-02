package computerroot_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	policyclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/policy"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

func TestComputerRootSearchUsesCurrentSelectedOwner(t *testing.T) {
	for _, mode := range []string{"allowed", "wrong-turn", "revoked", "late-revoke", "expired", "no-search"} {
		t.Run(mode, func(t *testing.T) {
			capability := authority.Search
			if mode == "no-search" {
				capability = authority.Read
			}
			route, access, current, native, clock, read := computerFixture(t, capability)
			body := wire.ComputerSearchRequest{
				OwnerId:       read.OwnerId,
				SessionId:     read.SessionId,
				TaskId:        read.TaskId,
				TaskEpoch:     read.TaskEpoch,
				ParticipantId: read.ParticipantId,
				TurnId:        read.TurnId,
				Generation:    read.Generation,
				CallId:        read.CallId,
				WorkspaceId:   read.WorkspaceId,
				RelativePath:  ".",
				Pattern:       "match",
			}
			switch mode {
			case "wrong-turn":
				body.TurnId = "other"
			case "revoked":
				current.binding = nil
			case "late-revoke":
				native.After = func() { access.RevokeParticipant("participant") }
			case "expired":
				native.After = func() { clock.now = clock.now.Add(16 * time.Second) }
			}
			method := workspaceCalls(route).Methods(wire.Context{
				ProfileId:         "profile",
				BackendGeneration: "backend",
			}, typedCalls(), true)["computer.workspace.search"]
			out := computerInvoke(t, method, body)
			if mode == "allowed" {
				if out.Status != "ok" || native.Calls != 1 {
					t.Fatalf("search unavailable: %+v", out)
				}
			} else {
				if out.Status != "refused" {
					t.Fatalf("invalid authority disclosed searching: %+v", out)
				}
				if mode != "late-revoke" && mode != "expired" && native.Calls != 0 {
					t.Fatal("invalid selected owner reached native searching")
				}
			}
		})
	}
}

func TestComputerConnectorSearchUsesOriginalOwner(t *testing.T) {
	for _, mode := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		t.Run(string(mode), func(t *testing.T) { testComputerConnectorSearchUsesFileOwners(t, mode) })
	}
}

func testComputerConnectorSearchUsesFileOwners(t *testing.T, mode authority.FilePolicy) {
	s, j, native, _, in := newConnectorFixture(t)
	unused := &workspacefixture.Settings{}
	owners := &policyclient.Client{
		LegacyRead: native,
		RootRead:   unused,
	}
	if mode == authority.RootScopedFiles {
		owners.LegacyRead, owners.RootRead = unused, native
	}
	s.root.native = owners
	j.approval.FilePolicy = mode
	j.approval.Capabilities = append(j.approval.Capabilities, authority.Search)
	j.PutApproval(j.approval)
	in.Publication = s.root.approve(j.approval)
	var methods map[string]envelope.Method
	original := s.Dial
	s.Dial = func(ctx context.Context, b wire.ComputerConnectorBinding, m map[string]envelope.Method) (connectorEndpoint, error) {
		methods = m
		return original(ctx, b, m)
	}
	opened, err := s.Open(context.Background(), "open-search", in)
	if err != nil {
		t.Fatal(err)
	}
	e := opened.Execution
	body := wire.ComputerSearchRequest{
		OwnerId:       e.OwnerId,
		SessionId:     e.SessionId,
		TaskId:        e.TaskId,
		TaskEpoch:     e.TaskEpoch,
		ParticipantId: e.ParticipantId,
		TurnId:        e.TurnId,
		Generation:    e.Generation,
		CallId:        "search",
		WorkspaceId:   "work",
		RelativePath:  ".",
		Pattern:       "match",
	}
	method, ok := methods["computer.workspace.search"]
	if !ok {
		t.Fatal("external endpoint omitted search")
	}
	result := computerInvoke(t, method, body)
	if result.Status != "ok" || native.Calls != 1 || unused.Calls != 0 || j.publications != 1 {
		t.Fatal("search bypassed original connector owner", result)
	}
	s.root.rootState().Withdraw()
	raw, _ := json.Marshal(body)
	result, err = method.Handle(context.Background(), envelope.Request{
		RequestID: "withdrawn",
		Body:      raw,
	})
	if (err == nil && (result == nil || result.Status == "ok")) || native.Calls != 1 {
		t.Fatal("withdrawn owner executed search")
	}
	if err := s.Shutdown(); err != nil {
		t.Fatal(err)
	}
	s.root.requireUnshared(t, e.TaskId, e.TurnId)
}
