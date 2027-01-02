package approval

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	approvalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
)

func TestGrantMapsEveryValueInOrder(t *testing.T) {
	expires := time.Unix(1900000000, 7)
	in := approvalpeer.Response{
		Generation: 9,
		ExpiresAt:  expires,
		Workspaces: []approvalpeer.Workspace{{
			WorkspaceID: "plain",
			Root:        "/plain",
			Access:      "read",
		}, {
			WorkspaceID:        "git",
			Root:               "/git",
			Access:             "write",
			GitCommonDirectory: "/common",
			HistoryApproved:    true,
		}},
		Excluded: []string{"git", "plain", "git"},
	}
	want := publication.Grant{
		Generation: 9,
		ExpiresAt:  expires,
		Workspaces: []publication.GrantWorkspace{{
			WorkspaceID: "plain",
			Root:        "/plain",
			Access:      "read",
		}, {
			WorkspaceID:        "git",
			Root:               "/git",
			Access:             "write",
			GitCommonDirectory: "/common",
			HistoryApproved:    true,
		}},
		Excluded: []string{"git", "plain", "git"},
	}
	got := Grant(in)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("grant %+v", got)
	}
	in.Excluded[0] = "changed"
	if got.Excluded[0] != "git" {
		t.Fatal("grant aliases the published exclusions")
	}
	if empty := Grant(approvalpeer.Response{}); !reflect.DeepEqual(empty, publication.Grant{}) {
		t.Fatalf("empty approval %+v", empty)
	}
}

func TestProjectFailsClosedWithoutTheBoundSlot(t *testing.T) {
	if _, err := Project(approvalpeer.Server{})(context.Background(), publication.AgentProject{
		OwnerID:     "owner",
		WorkspaceID: "work",
		Root:        "/work",
		Sandbox:     "read-only",
	}); err != domain.ErrUnavailable {
		t.Fatal(err)
	}
}

type issued struct {
	answer executioncap.AgentResult
	err    error
}

func (i issued) Agent(context.Context, executioncap.AgentQuery) (*executioncap.AgentResult, error) {
	return &i.answer, i.err
}

// Only a folder that the current approval does not let be read is refused as
// that folder alone.
func TestAFolderThatMayNotBeReadIsRefusedAsItsOwn(t *testing.T) {
	const git = "/work/.git"
	readable := authority.AgentAccess{
		Commands:      authority.FullCommands,
		ShellVerified: true,
		Access:        authority.WriteAccess,
	}
	excluded := readable
	excluded.Excluded = true
	for name, c := range map[string]struct {
		issuer issued
		want   error
	}{
		"excluded": {issued{answer: executioncap.AgentResult{
			Generation:         1,
			GitCommonDirectory: git,
			Access:             excluded,
		}}, domain.ErrAgentWorkspace},
		"not allowed": {issued{answer: executioncap.AgentResult{
			Generation:         1,
			GitCommonDirectory: git,
		}}, domain.ErrAgentWorkspace},
		"another generation": {issued{answer: executioncap.AgentResult{
			Generation:         2,
			GitCommonDirectory: git,
			Access:             excluded,
		}}, domain.ErrUnavailable},
		"another git": {issued{answer: executioncap.AgentResult{
			Generation:         1,
			GitCommonDirectory: "/other/.git",
			Access:             excluded,
		}}, domain.ErrIdentity},
		"no issuer": {issued{err: errors.New("gone")}, domain.ErrUnavailable},
	} {
		_, err := Project(approvalpeer.New(c.issuer))(context.Background(), publication.AgentProject{
			OwnerID:            "owner",
			Generation:         1,
			WorkspaceID:        "work",
			Root:               "/work",
			GitCommonDirectory: git,
			Sandbox:            "read-only",
		})
		if err != c.want {
			t.Error(name, err)
		}
	}
}
