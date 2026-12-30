package publication

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

type resolverFunc func(context.Context, sourcect.Request) (*sourcect.Response, error)

func (f resolverFunc) Resolve(ctx context.Context, in sourcect.Request) (*sourcect.Response, error) {
	return f(ctx, in)
}

func derivedResponse() *sourcect.Response {
	effort := "effort"
	return &sourcect.Response{Status: "available", Source: &sourcect.CodexSource{
		ProjectID: "project-id", WorkspaceID: "workspace-id",
		Project:    sourcect.Root{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/project-git"},
		Writer:     sourcect.Root{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/writer-git"},
		ModelAlias: "alias", Model: "model", Effort: &effort, ConfigDigest: "config",
		ExecutablePath: "/executable", ExecutableSHA256: "executable-sha", Protocol: "protocol",
		BaseSchemaSHA256: "base", HandoffSchemaSHA256: "handoff",
		Followup:   &sourcect.Followup{Kind: "kind", Protocol: "followup-protocol", BaseSchemaSHA256: "followup-base", SchemaSHA256: "followup-schema"},
		SocketPath: "/socket", ExpectedCodexHome: "/home", Sandbox: "sandbox", ApprovalPolicy: "policy",
		GrantedAt: "granted", ExpiresAt: "expires", HostGeneration: "5", ComputerGeneration: "6",
		GrantHostGeneration: "7", GrantComputerGeneration: "8", VerifiedWorkspaceID: "verified", VerifiedComputerGeneration: "9",
		Access: "access", ProjectBoundCreateStatus: true,
	}, Read: &sourcect.ReadReference{ThreadID: "thread", TurnID: "turn"}}
}

func TestSourceMapsEveryFieldOfTheOwnersAnswer(t *testing.T) {
	response := derivedResponse()
	var asked sourcect.Request
	sources := Sources{Owner: resolverFunc(func(_ context.Context, in sourcect.Request) (*sourcect.Response, error) {
		asked = in
		return response, nil
	})}
	source, read, err := sources.Source(t.Context(), []byte("snapshot"), -9007199254740991, false)
	if err != nil || string(asked.Settings) != "snapshot" || asked.NowMillis != -9007199254740991 {
		t.Fatal("owner was not asked with the given facts", asked, err)
	}
	want := &publication.Source{
		ProjectID: "project-id", WorkspaceID: "workspace-id",
		Project:    task.Root{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/project-git"},
		Writer:     task.Root{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/writer-git"},
		ModelAlias: "alias", Model: "model", Effort: "effort", ConfigDigest: "config",
		ExecutablePath: "/executable", ExecutableSHA256: "executable-sha", Protocol: "protocol",
		BaseSchemaSHA256: "base", HandoffSchemaSHA256: "handoff",
		Followup:   &publication.Followup{Kind: "kind", Protocol: "followup-protocol", BaseSchemaSHA256: "followup-base", SchemaSHA256: "followup-schema"},
		SocketPath: "/socket", ExpectedCodexHome: "/home", Sandbox: "sandbox", ApprovalPolicy: "policy",
		GrantedAt: "granted", ExpiresAt: "expires", HostGeneration: "5", ComputerGeneration: "6",
		GrantHostGeneration: "7", GrantComputerGeneration: "8", VerifiedWorkspaceID: "verified", VerifiedComputerGeneration: "9",
		Access: "access", ProjectBoundCreateStatus: true,
	}
	if !reflect.DeepEqual(source, want) || read == nil || *read != (publication.Read{ThreadID: "thread", TurnID: "turn"}) {
		t.Fatalf("source = %+v read = %+v", source, read)
	}
	*response.Source.Effort, response.Source.Followup.Kind, response.Read.ThreadID = "changed", "changed", "changed"
	if source.Effort != "effort" || source.Followup.Kind != "kind" || read.ThreadID != "thread" {
		t.Fatal("the source aliases the owner's response")
	}
	response.Source.Effort, response.Source.Followup, response.Read = nil, nil, nil
	source, read, err = sources.Source(t.Context(), nil, 0, false)
	if err != nil || source.Effort != "" || source.Followup != nil || read != nil {
		t.Fatal("absent optional values were invented", source, read, err)
	}
}

func TestSourceRefusesAnIncoherentOwnerAnswer(t *testing.T) {
	answer := func(r *sourcect.Response) resolverFunc {
		return func(context.Context, sourcect.Request) (*sourcect.Response, error) { return r, nil }
	}
	available := derivedResponse()
	for name, owner := range map[string]Resolver{
		"no owner":       nil,
		"nil response":   answer(nil),
		"absent source":  answer(&sourcect.Response{Status: "absent", Source: available.Source}),
		"absent read":    answer(&sourcect.Response{Status: "absent", Read: available.Read}),
		"available bare": answer(&sourcect.Response{Status: "available"}),
		"unknown status": answer(&sourcect.Response{Status: "other", Source: available.Source}),
		"owner error": resolverFunc(func(context.Context, sourcect.Request) (*sourcect.Response, error) {
			return derivedResponse(), errors.New("owner")
		}),
	} {
		source, read, err := Sources{Owner: owner}.Source(t.Context(), nil, 0, false)
		if !errors.Is(err, task.ErrUnavailable) || source != nil || read != nil {
			t.Fatal(name, "incoherent answer derived metadata", source, read, err)
		}
	}
	if source, read, err := (Sources{Owner: answer(&sourcect.Response{Status: "absent"})}).Source(t.Context(), nil, 0, false); err != nil || source != nil || read != nil {
		t.Fatal("absence was not empty", source, read, err)
	}
}
