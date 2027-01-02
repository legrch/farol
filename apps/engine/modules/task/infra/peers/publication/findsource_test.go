package publication

import (
	"context"
	"errors"
	"reflect"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
)

type resolverFunc func(context.Context, sourcepeer.Request) (*sourcepeer.Response, error)

func (f resolverFunc) Resolve(ctx context.Context, in sourcepeer.Request) (*sourcepeer.Response, error) {
	return f(ctx, in)
}

func derivedResponse() *sourcepeer.Response {
	effort := "effort"
	return &sourcepeer.Response{
		Status: "available",
		Source: &sourcepeer.CodexSource{
			ProjectID:   "project-id",
			WorkspaceID: "workspace-id",
			Project: sourcepeer.Root{
				Path:               "/project",
				Device:             "1",
				Inode:              "2",
				GitCommonDirectory: "/project-git",
			},
			Writer: sourcepeer.Root{
				Path:               "/writer",
				Device:             "3",
				Inode:              "4",
				GitCommonDirectory: "/writer-git",
			},
			ModelAlias:          "alias",
			Model:               "model",
			Effort:              &effort,
			ConfigDigest:        "config",
			ExecutablePath:      "/executable",
			ExecutableSHA256:    "executable-sha",
			Protocol:            "protocol",
			BaseSchemaSHA256:    "base",
			HandoffSchemaSHA256: "handoff",
			Followup: &sourcepeer.Followup{
				Kind:             "kind",
				Protocol:         "followup-protocol",
				BaseSchemaSHA256: "followup-base",
				SchemaSHA256:     "followup-schema",
			},
			SocketPath:                 "/socket",
			ExpectedCodexHome:          "/home",
			Sandbox:                    "sandbox",
			ApprovalPolicy:             "policy",
			GrantedAt:                  "granted",
			ExpiresAt:                  "expires",
			HostGeneration:             "5",
			ComputerGeneration:         "6",
			GrantHostGeneration:        "7",
			GrantComputerGeneration:    "8",
			VerifiedWorkspaceID:        "verified",
			VerifiedComputerGeneration: "9",
			Access:                     "access",
			ProjectBoundCreateStatus:   true,
		},
	}
}

func TestSourceMapsEveryFieldOfTheOwnersAnswer(t *testing.T) {
	response := derivedResponse()
	var asked sourcepeer.Request
	sources := Sources{Owner: resolverFunc(func(_ context.Context, in sourcepeer.Request) (*sourcepeer.Response, error) {
		asked = in
		return response, nil
	})}
	src, err := sources.FindSource(t.Context(), capabilityport.FindSourceParams{
		Snapshot:    []byte("snapshot"),
		NowMillis:   -9007199254740991,
		JournalOnly: false,
	})
	if err != nil || string(asked.Settings) != "snapshot" || asked.NowMillis != -9007199254740991 {
		t.Fatal("owner was not asked with the given facts", asked, err)
	}
	want := &publication.Source{
		ProjectID:   "project-id",
		WorkspaceID: "workspace-id",
		Project: task.Root{
			Path:               "/project",
			Device:             "1",
			Inode:              "2",
			GitCommonDirectory: "/project-git",
		},
		Writer: task.Root{
			Path:               "/writer",
			Device:             "3",
			Inode:              "4",
			GitCommonDirectory: "/writer-git",
		},
		ModelAlias:          "alias",
		Model:               "model",
		Effort:              "effort",
		ConfigDigest:        "config",
		ExecutablePath:      "/executable",
		ExecutableSHA256:    "executable-sha",
		Protocol:            "protocol",
		BaseSchemaSHA256:    "base",
		HandoffSchemaSHA256: "handoff",
		Followup: &publication.Control{
			Kind:             "kind",
			Protocol:         "followup-protocol",
			BaseSchemaSHA256: "followup-base",
			SchemaSHA256:     "followup-schema",
		},
		SocketPath:                 "/socket",
		ExpectedCodexHome:          "/home",
		Sandbox:                    "sandbox",
		ApprovalPolicy:             "policy",
		GrantedAt:                  "granted",
		ExpiresAt:                  "expires",
		HostGeneration:             "5",
		ComputerGeneration:         "6",
		GrantHostGeneration:        "7",
		GrantComputerGeneration:    "8",
		VerifiedWorkspaceID:        "verified",
		VerifiedComputerGeneration: "9",
		Access:                     "access",
		ProjectBoundCreateStatus:   true,
	}
	if !reflect.DeepEqual(src, want) {
		t.Fatalf("source = %+v", src)
	}
	*response.Source.Effort, response.Source.Followup.Kind = "changed", "changed"
	if src.Effort != "effort" || src.Followup.Kind != "kind" {
		t.Fatal("the source aliases the owner's response")
	}
	response.Source.Effort, response.Source.Followup = nil, nil
	src, err = sources.FindSource(t.Context(), capabilityport.FindSourceParams{
		Snapshot:    nil,
		NowMillis:   0,
		JournalOnly: false,
	})
	if err != nil || src.Effort != "" || src.Followup != nil {
		t.Fatal("absent optional values were invented", src, err)
	}
}

func TestSourceRefusesAnIncoherentOwnerAnswer(t *testing.T) {
	answer := func(r *sourcepeer.Response) resolverFunc {
		return func(context.Context, sourcepeer.Request) (*sourcepeer.Response, error) { return r, nil }
	}
	available := derivedResponse()
	for name, owner := range map[string]Resolver{
		"no owner":     nil,
		"nil response": answer(nil),
		"absent source": answer(&sourcepeer.Response{
			Status: "absent",
			Source: available.Source,
		}),
		"available bare": answer(&sourcepeer.Response{Status: "available"}),
		"unknown status": answer(&sourcepeer.Response{
			Status: "other",
			Source: available.Source,
		}),
		"owner error": resolverFunc(func(context.Context, sourcepeer.Request) (*sourcepeer.Response, error) {
			return derivedResponse(), errors.New("owner")
		}),
	} {
		src, err := Sources{Owner: owner}.FindSource(t.Context(), capabilityport.FindSourceParams{
			Snapshot:    nil,
			NowMillis:   0,
			JournalOnly: false,
		})
		if !errors.Is(err, domain.ErrUnavailable) || src != nil {
			t.Fatal(name, "incoherent answer derived metadata", src, err)
		}
	}
	if src, err := (Sources{Owner: answer(&sourcepeer.Response{Status: "absent"})}).FindSource(t.Context(), capabilityport.FindSourceParams{
		Snapshot:    nil,
		NowMillis:   0,
		JournalOnly: false,
	}); err != nil || src != nil {
		t.Fatal("absence was not empty", src, err)
	}
}
