package publication

import (
	"context"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

var granted = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

// saved is one publication that joins.
type saved struct {
	Source *publication.Source
	Read   *publication.Read
	Grant  publication.Grant
}

func query() saved {
	writer := task.Root{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/project/.git"}
	return saved{
		Source: &publication.Source{
			ProjectID: "project", WorkspaceID: "workspace",
			Project: task.Root{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/project/.git"}, Writer: writer,
			ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: "config",
			ExecutablePath: "/bin/codex", ExecutableSHA256: "executable-sha", SocketPath: "/run/socket", ExpectedCodexHome: "/home/codex",
			Protocol: "codex-app-server/v2", BaseSchemaSHA256: "base", HandoffSchemaSHA256: "handoff",
			Sandbox: "workspace-write", ApprovalPolicy: "on-request",
			GrantedAt: granted.Format(time.RFC3339Nano), ExpiresAt: granted.Add(time.Hour).Format(time.RFC3339Nano),
			HostGeneration: "3", ComputerGeneration: "7", GrantHostGeneration: "3", GrantComputerGeneration: "7",
			VerifiedWorkspaceID: "workspace", VerifiedComputerGeneration: "7", Access: "write", ProjectBoundCreateStatus: true,
			Followup: &publication.Followup{Kind: "kind", Protocol: "codex-app-server/v2", BaseSchemaSHA256: "handoff", SchemaSHA256: "followup"},
		},
		Read: &publication.Read{ThreadID: "thread", TurnID: "turn"},
		Grant: publication.Grant{Generation: 7, ExpiresAt: granted.Add(2 * time.Hour), Workspaces: []publication.GrantWorkspace{
			{WorkspaceID: "workspace", Root: "/writer", Access: "write", GitCommonDirectory: "/project/.git", HistoryApproved: true},
		}},
	}
}

// sourcesFunc answers as the owner of the saved source.
type sourcesFunc func(context.Context, []byte, int64) (*publication.Source, *publication.Read, error)

func (f sourcesFunc) Source(ctx context.Context, snapshot []byte, now int64, _ bool) (*publication.Source, *publication.Read, error) {
	return f(ctx, snapshot, now)
}

// answering is an owner that always gives this source and read.
func answering(source *publication.Source, read *publication.Read) sourcesFunc {
	return func(context.Context, []byte, int64) (*publication.Source, *publication.Read, error) {
		return source, read, nil
	}
}

func TestDeriveAsksWithTheFactsAndJoinsTheAnswer(t *testing.T) {
	in := formed()
	var asked string
	var at int64
	owner := sourcesFunc(func(_ context.Context, snapshot []byte, now int64) (*publication.Source, *publication.Read, error) {
		asked, at = string(snapshot), now
		return in.Source, in.Read, nil
	})
	for _, now := range []int64{9007199254740991, -9007199254740991, 0} {
		got, read, err := derive(t.Context(), owner, &publication.Facts{Snapshot: []byte("snapshot"), NowMillis: now}, in.Grant)
		if err != nil || asked != "snapshot" || at != now {
			t.Fatal(asked, at, err)
		}
		if got.Binding.ProfileID != "profile" || got.Binding.ProjectID != "project" || got.Binding.Effort != "high" || *got.Followup != *in.Source.Followup ||
			*read != (publication.Read{ThreadID: "thread", TurnID: "turn"}) {
			t.Fatalf("%+v %+v", got, read)
		}
	}
	crossed := in.Grant
	crossed.Generation = 8
	if got, read, err := derive(t.Context(), owner, &publication.Facts{}, crossed); err != task.ErrUnavailable || got != nil || read != nil {
		t.Fatal("crossed grant joined", got, read, err)
	}
}
