package browse

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

const (
	listMethod = "computer.settings.list"
	receipt    = `"publication":{"fence":"1","storeRevision":"4","settingsRevision":"8","generation":"3","approvalDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","publishOperationId":"publication"},"workspaceId":"work"`
	asked      = `{` + receipt + `,"relativePath":"."}`
)

// folders answers a listing as told and records what it was asked.
type folders struct {
	asked []browsesvc.ListFolderCommand
	out   browsesvc.ListFolderResult
	fails error
}

func (f *folders) ListFolder(_ context.Context, cmd browsesvc.ListFolderCommand) (*browsesvc.ListFolderResult, error) {
	f.asked = append(f.asked, cmd)
	if f.fails != nil {
		return nil, f.fails
	}
	return &f.out, nil
}

func listed() browsesvc.ListFolderResult {
	return browsesvc.ListFolderResult{
		WorkspaceID:  "work",
		RelativePath: ".",
		Root:         "/disposable",
		RootIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "2",
		},
		Entries:   []string{"note.md", "a & b/"},
		Truncated: true,
	}
}

// served is the desktop's method over owner, opened as boot does.
func served(t *testing.T, owner listings) envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(owner).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.BrowseServiceListSettingsProcedure)
	if err != nil {
		t.Fatal(err)
	}
	methods := Methods(opened)
	if len(methods) != 1 {
		t.Fatal(methods)
	}
	return methods[listMethod]
}

func call(ctx context.Context, method envelope.Method, operation, body string) (*envelope.Outcome, error) {
	return method.Handle(ctx, envelope.Request{
		RequestID:   "request",
		OperationID: operation,
		Body:        json.RawMessage(body),
	})
}

// A withdrawal must not wait for a disk, so the listing runs beside it.
func TestTheListingIsAReadBesideTheOtherCalls(t *testing.T) {
	if !served(t, &folders{}).Concurrent || wire.RequiresOperationID(listMethod) {
		t.Fatal("would block a withdrawal, or is an effect")
	}
}

func TestAnInvalidCallReachesNoOwner(t *testing.T) {
	owner := &folders{}
	method := served(t, owner)
	for name, row := range map[string][2]string{
		"effect key":     {"operation", asked},
		"empty":          {"", `{}`},
		"no publication": {"", `{"publication":null}`},
		"no path":        {"", `{` + receipt + `,"relativePath":""}`},
		"long path":      {"", `{` + receipt + `,"relativePath":"` + strings.Repeat("p", 4097) + `"}`},
		"unknown field":  {"", strings.Replace(asked, `{`, `{"text":"x",`, 1)},
		"duplicate key":  {"", strings.Replace(asked, `{`, `{"workspaceId":"other",`, 1)},
	} {
		out, err := call(t.Context(), method, row[0], row[1])
		if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || out.Data != nil || len(owner.asked) != 0 {
			t.Error(name, out, err, owner.asked)
		}
	}
}

func TestACallerThatLeftReachesNoOwner(t *testing.T) {
	owner := &folders{out: listed()}
	gone, leave := context.WithCancel(t.Context())
	leave()
	if out, err := call(gone, served(t, owner), "", asked); out != nil || !errors.Is(err, context.Canceled) || len(owner.asked) != 0 {
		t.Fatal(out, err, owner.asked)
	}
}
