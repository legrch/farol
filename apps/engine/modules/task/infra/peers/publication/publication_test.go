package publication

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	approvalpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// agentCase is a publication an owner approved for agents, with one project of
// it and the socket its Codex listens on.
type agentCase struct {
	t         *testing.T
	src       *scripted
	settings  []byte
	approval  approvalpeer.Response
	grants    *AgentGrants
	candidate publication.Candidate
	scratch   *scratchAt
	verifier  *verified
	made      int
	now       time.Time
	server    func(again bool)
}

type scratchAt struct {
	inode uint64
}

func (s *scratchAt) Open(context.Context) (repoport.Scratch, error) {
	if s.inode == 0 {
		return repoport.Scratch{}, domain.ErrUnavailable
	}
	return repoport.Scratch{
		Path:   "/private/scratch",
		Device: 3,
		Inode:  s.inode,
	}, nil
}

func agentGrants(t *testing.T) *agentCase {
	t.Helper()
	socket, replace := listening(t, "/app-server-control/app-server-control.sock")
	home := filepath.Dir(filepath.Dir(socket))
	root := task.Root{
		Path:               "/work/repo",
		Device:             "1",
		Inode:              "2",
		GitCommonDirectory: "/work/repo/.git",
	}
	witness := codex.Witness{
		BaseSchemaSHA256: strings.Repeat("c", 64),
		SchemaSHA256:     strings.Repeat("e", 64),
	}
	c := &agentCase{
		t:        t,
		server:   replace,
		scratch:  &scratchAt{inode: 4},
		verifier: &verified{},
		now:      time.Unix(1000, 0),
		settings: agentSettings(`{"a":1}`, agentHost),
		approval: agentApproval(),
	}
	c.approval.Excluded = nil
	c.approval.Workspaces[0].Root = "/work"
	c.src, _ = selected()
	c.publish()
	reader := agents(c.src)
	reader.Now = func() time.Time { return c.now }
	c.grants = &AgentGrants{
		Agents:   reader,
		HostID:   "host",
		Home:     home,
		Scratch:  c.scratch.Open,
		Verifier: func() selectionclient.SelectionVerifier { c.made++; return c.verifier },
		Now:      func() time.Time { return c.now },
	}
	c.candidate = publication.Candidate{
		Binding: task.Binding{
			Provider:     task.Codex,
			ProfileID:    "profile",
			HostID:       "host",
			ProjectID:    "project",
			WorkspaceID:  "work",
			Project:      root,
			Writer:       root,
			ModelAlias:   "default",
			Model:        "model",
			Effort:       "high",
			ConfigDigest: strings.Repeat("a", 64),
		},
		Program: codex.Probed{
			Path:     "/opt/codex",
			SHA256:   strings.Repeat("b", 64),
			Protocol: codex.Protocol,
			Handoff: codex.Witness{
				BaseSchemaSHA256: strings.Repeat("d", 64),
				SchemaSHA256:     strings.Repeat("c", 64),
			},
			Followup:   witness,
			Message:    witness,
			Interrupt:  witness,
			Unattended: witness,
		},
		Socket:             socket,
		Server:             boundaryclient.ServerOf(socket),
		HostGeneration:     4,
		ComputerGeneration: 9,
	}
	return c
}

// publish makes the publication of the settings and the approval as they are.
func (c *agentCase) publish() {
	c.t.Helper()
	carrier := Carrier{Join: joinFunc(func(context.Context, *publication.Facts, publication.Grant) (*publication.Publication, error) {
		return nil, nil
	})}
	carried, err := carrier.Carry(context.Background(), &sourcepeer.Facts{Settings: c.settings}, c.approval)
	if err != nil {
		c.t.Fatal(err)
	}
	c.src.current = publicationpeer.Current{
		Published: true,
		Fence:     "3",
		Revision:  3,
		Carried:   carried,
		ExpiresAt: c.approval.ExpiresAt,
	}
}
