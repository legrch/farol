package publication

import (
	"context"
	"strings"
	"testing"
	"time"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

type directory struct {
	opens int
	err   error
}

func (d *directory) Open(context.Context) (repoport.Scratch, error) {
	d.opens++
	return repoport.Scratch{
		Path:   "/private/scratch",
		Device: 3,
		Inode:  4,
	}, d.err
}

type verified struct {
	err error
}

func (v *verified) Verify(context.Context, selectionclient.Selection) error { return v.err }

func (v *verified) VerifyJournal(context.Context, selectionclient.Selection) error { return v.err }

// granting is a publication an owner approved, with the given policy.
func granting(policy string) (*scripted, *Selection) {
	root := task.Root{
		Path:               "/fixture/project",
		Device:             "1",
		Inode:              "2",
		GitCommonDirectory: "/fixture/project/.git",
	}
	snapshot := selectionclient.Published(&publication.Publication{
		FullShell: true,
		Binding: task.Binding{
			Provider:     task.Codex,
			ProfileID:    "profile",
			HostID:       "codex",
			ProjectID:    "project",
			WorkspaceID:  "workspace",
			Project:      root,
			Writer:       root,
			ModelAlias:   "alias",
			Model:        "model",
			Effort:       "high",
			ConfigDigest: strings.Repeat("a", 64),
		},
		ExecutablePath:             "/fixture/codex",
		ExecutableSHA256:           strings.Repeat("b", 64),
		SocketPath:                 "/fixture/socket",
		ExpectedCodexHome:          "/fixture/home",
		Protocol:                   "codex-app-server/v2",
		SchemaSHA256:               strings.Repeat("c", 64),
		Sandbox:                    "workspace-write",
		ApprovalPolicy:             policy,
		GrantedAt:                  time.Unix(900, 0),
		ExpiresAt:                  time.Unix(2000, 0),
		HostGeneration:             5,
		ComputerGeneration:         6,
		GrantHostGeneration:        5,
		GrantComputerGeneration:    6,
		Access:                     "write",
		VerifiedWorkspaceID:        "workspace",
		VerifiedComputerGeneration: 6,
	})
	carried := &Selection{Codex: snapshot}
	return &scripted{identity: publicationpeer.Identity{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
	},
		current: publicationpeer.Current{
			Published: true,
			Fence:     "3",
			Revision:  3,
			Carried:   carried,
		}}, carried
}

func grants(source *scripted) (Grants, *directory, *verified) {
	opened, verifier := &directory{}, &verified{}
	return Grants{
		Publication: New(source, admitted),
		HostID:      "host",
		Scratch:     opened.Open,
		Verifier:    func() selectionclient.SelectionVerifier { return verifier },
		Now:         func() time.Time { return time.Unix(1000, 0) },
		See:         true,
	}, opened, verifier
}

func TestAStartIsOfferedOnlyWithTheProofThatItCanBeFoundAgain(t *testing.T) {
	for name, c := range map[string]struct {
		message   bool
		followup  bool
		interrupt bool
		want      task.Capabilities
	}{
		"nothing proven":    {want: task.Capabilities{Message: true}},
		"a follow-up alone": {followup: true, want: task.Capabilities{Message: true}},
		"a stop": {
			interrupt: true,
			want: task.Capabilities{
				Message: true,
				Cancel:  true,
			},
		},
		"the message ID": {
			message: true,
			want: task.Capabilities{
				Create:  true,
				Message: true,
			},
		},
		"both proofs of a turn": {
			message:  true,
			followup: true,
			want: task.Capabilities{
				Create:   true,
				Continue: true,
				Message:  true,
			},
		},
	} {
		source, carried := granting("on-request")
		x := carried.Codex.Selection
		witness := func(kind string) selectionclient.FollowupSchemaWitness {
			return selectionclient.FollowupSchemaWitness{
				Kind:             kind,
				Protocol:         x.Protocol,
				BaseSchemaSHA256: x.SchemaSHA256,
				SchemaSHA256:     strings.Repeat("e", 64),
			}
		}
		if c.message {
			carried.Codex.Message = selectionclient.MessageQualification{
				Selection: x,
				Witness:   selectionclient.MessageSchemaWitness(witness(selectionclient.MessageSchemaKind)),
			}
		}
		if c.followup {
			carried.Codex.Followup = selectionclient.FollowupQualification{
				Selection: x,
				Witness:   witness(selectionclient.FollowupSchemaKind),
			}
		}
		if c.interrupt {
			carried.Codex.Interrupt = selectionclient.InterruptQualification{
				Selection: x,
				Witness:   selectionclient.InterruptSchemaWitness(witness(selectionclient.InterruptSchemaKind)),
			}
		}
		g, _, _ := grants(source)
		grant, err := g.Current(context.Background())
		if err != nil || grant.Capabilities != c.want {
			t.Fatal(name, grant, err)
		}
		g.Create = true
		start, err := g.Current(context.Background())
		if err != nil || start.Control != c.message || start.Capabilities != (task.Capabilities{Create: c.message}) {
			t.Fatal(name, "create must have its own proof and expose no other action", start, err)
		}
		// The clients opened under the grant hold the same proof.
		if got := selectionclient.SelectedProfile(grant.Selection); (got.Message != selectionclient.MessageQualification{}) != c.message {
			t.Fatal(name, "the selection lost the proof")
		}
	}
}
