package publication

import (
	"context"
	"errors"
	"reflect"
	"testing"

	sourcect "github.com/legrch/farol/apps/engine/modules/task/contracts/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

type resolverFunc func(context.Context, sourcect.Request) (*sourcect.Response, error)

func (f resolverFunc) Resolve(ctx context.Context, in sourcect.Request) (*sourcect.Response, error) {
	return f(ctx, in)
}

func TestDeriveTransportsCanonicalFactsAndMapsTheAnswer(t *testing.T) {
	effort := "effort"
	answer := &sourcect.Response{Status: "available", Source: &sourcect.CodexSource{
		ProjectID: "project", Writer: sourcect.Root{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/git"},
		Effort: &effort, Followup: &sourcect.Followup{Kind: "kind", Protocol: "p", BaseSchemaSHA256: "base", SchemaSHA256: "schema"},
	}, Read: &sourcect.ReadReference{ThreadID: "thread", TurnID: "turn"}}
	var asked sourcect.Request
	resolver := resolverFunc(func(_ context.Context, in sourcect.Request) (*sourcect.Response, error) {
		asked = in
		return answer, nil
	})
	source, read, err := Derive(context.Background(), resolver, &wire.TaskCurrentSourceFacts{Snapshot: "snapshot", NowMillis: "9007199254740991"})
	if err != nil || string(asked.Settings) != "snapshot" || asked.NowMillis != 9007199254740991 {
		t.Fatal(asked, err)
	}
	if source.ProjectId != "project" || source.Writer != (wire.TaskSourceRoot{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/git"}) ||
		*source.Effort != "effort" || source.Effort == answer.Source.Effort ||
		*source.Followup != (wire.TaskSourceFollowup{Kind: "kind", Protocol: "p", BaseSchemaSha256: "base", SchemaSha256: "schema"}) ||
		*read != (wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}) {
		t.Fatalf("source %+v read %+v", source, read)
	}
}

func TestDeriveRefusesBeforeAndAfterTheOwner(t *testing.T) {
	facts := &wire.TaskCurrentSourceFacts{Snapshot: "{}", NowMillis: "0"}
	calls := 0
	absent := resolverFunc(func(context.Context, sourcect.Request) (*sourcect.Response, error) {
		calls++
		return &sourcect.Response{Status: "absent"}, nil
	})
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, millis := range []string{"", "01", "-0", "1.0", "9007199254740992", "-9007199254740992"} {
		if _, _, err := Derive(context.Background(), absent, &wire.TaskCurrentSourceFacts{NowMillis: millis}); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal(millis, err)
		}
	}
	for name, ctx := range map[string]context.Context{"nil": nil, "canceled": canceled} {
		if _, _, err := Derive(ctx, absent, facts); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal(name, err)
		}
	}
	if _, _, err := Derive(context.Background(), nil, facts); !errors.Is(err, task.ErrUnavailable) || calls != 0 {
		t.Fatal("owner was asked for refused facts", calls, err)
	}
	if source, read, err := Derive(canceled, nil, nil); source != nil || read != nil || err != nil {
		t.Fatal("omitted facts needed an owner", err)
	}
	if source, read, err := Derive(context.Background(), absent, facts); source != nil || read != nil || err != nil {
		t.Fatal("absence was not empty", err)
	}
	found := &sourcect.CodexSource{}
	for name, answer := range map[string]*sourcect.Response{
		"nil": nil, "absent source": {Status: "absent", Source: found}, "absent read": {Status: "absent", Read: &sourcect.ReadReference{}},
		"available bare": {Status: "available"}, "unknown": {Status: "other", Source: found},
	} {
		resolver := resolverFunc(func(context.Context, sourcect.Request) (*sourcect.Response, error) { return answer, nil })
		if source, read, err := Derive(context.Background(), resolver, facts); !errors.Is(err, task.ErrUnavailable) || source != nil || read != nil {
			t.Fatal(name, source, read, err)
		}
	}
	for name, answer := range map[string]func(context.CancelFunc) (*sourcect.Response, error){
		"owner error": func(context.CancelFunc) (*sourcect.Response, error) {
			return &sourcect.Response{Status: "absent"}, errors.New("owner")
		},
		"canceled during": func(stop context.CancelFunc) (*sourcect.Response, error) {
			stop()
			return &sourcect.Response{Status: "absent"}, nil
		},
	} {
		ctx, stop := context.WithCancel(context.Background())
		asked := 0
		resolver := resolverFunc(func(context.Context, sourcect.Request) (*sourcect.Response, error) { asked++; return answer(stop) })
		if _, _, err := Derive(ctx, resolver, facts); !errors.Is(err, task.ErrUnavailable) || asked != 1 {
			t.Fatal(name, asked, err)
		}
		stop()
	}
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

func TestTaskCurrentSourceDerivationMapsEveryWireField(t *testing.T) {
	response := derivedResponse()
	var asked sourcect.Request
	resolver := resolverFunc(func(_ context.Context, in sourcect.Request) (*sourcect.Response, error) {
		asked = in
		return response, nil
	})
	facts := &wire.TaskCurrentSourceFacts{Snapshot: "snapshot", NowMillis: "-9007199254740991"}
	source, read, err := Derive(context.Background(), resolver, facts)
	if err != nil || string(asked.Settings) != "snapshot" || asked.NowMillis != -9007199254740991 {
		t.Fatal("owner was not asked with the transported facts", asked, err)
	}
	effort := "effort"
	want := &wire.TaskCodexSource{
		ProjectId: "project-id", WorkspaceId: "workspace-id",
		Project:    wire.TaskSourceRoot{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/project-git"},
		Writer:     wire.TaskSourceRoot{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/writer-git"},
		ModelAlias: "alias", Model: "model", Effort: &effort, ConfigDigest: "config",
		ExecutablePath: "/executable", ExecutableSha256: "executable-sha", Protocol: "protocol",
		BaseSchemaSha256: "base", HandoffSchemaSha256: "handoff",
		Followup:   &wire.TaskSourceFollowup{Kind: "kind", Protocol: "followup-protocol", BaseSchemaSha256: "followup-base", SchemaSha256: "followup-schema"},
		SocketPath: "/socket", ExpectedCodexHome: "/home", Sandbox: "sandbox", ApprovalPolicy: "policy",
		GrantedAt: "granted", ExpiresAt: "expires", HostGeneration: "5", ComputerGeneration: "6",
		GrantHostGeneration: "7", GrantComputerGeneration: "8", VerifiedWorkspaceId: "verified", VerifiedComputerGeneration: "9",
		Access: "access", ProjectBoundCreateStatus: true,
	}
	if !reflect.DeepEqual(source, want) || read == nil || *read != (wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}) {
		t.Fatalf("source = %+v read = %+v", source, read)
	}
	*response.Source.Effort, response.Source.Followup.Kind, response.Read.ThreadID = "changed", "changed", "changed"
	if *source.Effort != "effort" || source.Followup.Kind != "kind" || read.ThreadId != "thread" {
		t.Fatal("wire value aliases the owner's response")
	}
	response.Source.Effort, response.Source.Followup, response.Read = nil, nil, nil
	source, read, err = Derive(context.Background(), resolver, facts)
	if err != nil || source.Effort != nil || source.Followup != nil || read != nil {
		t.Fatal("absent optional values were invented", source, read, err)
	}
}

func TestTaskCurrentSourceDerivationRefusesAnIncoherentOwnerAnswer(t *testing.T) {
	answer := func(r *sourcect.Response) resolverFunc {
		return func(context.Context, sourcect.Request) (*sourcect.Response, error) { return r, nil }
	}
	available := derivedResponse()
	cases := map[string]resolverFunc{
		"nil response":   answer(nil),
		"absent source":  answer(&sourcect.Response{Status: "absent", Source: available.Source}),
		"absent read":    answer(&sourcect.Response{Status: "absent", Read: available.Read}),
		"available bare": answer(&sourcect.Response{Status: "available"}),
		"unknown status": answer(&sourcect.Response{Status: "other", Source: available.Source}),
		"owner error": func(context.Context, sourcect.Request) (*sourcect.Response, error) {
			return derivedResponse(), errors.New("owner")
		},
	}
	facts := &wire.TaskCurrentSourceFacts{Snapshot: "{}", NowMillis: "0"}
	for name, resolver := range cases {
		t.Run(name, func(t *testing.T) {
			source, read, err := Derive(context.Background(), resolver, facts)
			if !errors.Is(err, task.ErrUnavailable) || source != nil || read != nil {
				t.Fatal("incoherent answer derived metadata", source, read, err)
			}
		})
	}
	empty := answer(&sourcect.Response{Status: "absent"})
	if source, read, err := Derive(context.Background(), empty, facts); err != nil || source != nil || read != nil {
		t.Fatal("absence was not empty", source, read, err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{"nil": nil, "canceled": canceled} {
		if _, _, err := Derive(ctx, empty, facts); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal(name, "context admitted", err)
		}
	}
	if source, read, err := Derive(canceled, nil, nil); err != nil || source != nil || read != nil {
		t.Fatal("omitted facts asked for an owner", err)
	}
}
