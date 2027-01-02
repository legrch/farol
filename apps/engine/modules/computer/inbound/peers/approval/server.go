// Package approval publishes the part of one Computer approval a neighbor joins
// its own selection with. It is a copy of saved metadata, never a grant of
// execution.
package approval

import (
	"context"
	"time"

	executioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Workspace is one approved workspace. GitCommonDirectory is empty without
// approved Git metadata.
type Workspace struct {
	WorkspaceID        string
	Root               string
	Access             string
	GitCommonDirectory string
	HistoryApproved    bool
}

type Response struct {
	FullShell   bool
	JournalOnly bool
	Generation  uint64
	ExpiresAt   time.Time
	Workspaces  []Workspace
	// Excluded names each workspace that carries an excluded path.
	Excluded []string
}

// saved is one saved approval, which hands out its own copy.
type saved interface {
	Clone() authority.Approval
}

// Project copies one approval, keeping its order and its duplicates.
func Project(approval saved) Response {
	in := approval.Clone()
	out := Response{
		FullShell:   in.FullShell(),
		JournalOnly: in.Commands == authority.NoCommands,
		Generation:  in.Generation,
		ExpiresAt:   in.ExpiresAt,
	}
	for _, w := range in.Workspaces {
		git := ""
		if w.GitMetadata != nil {
			git = w.GitMetadata.CommonDirectory
		}
		out.Workspaces = append(out.Workspaces, Workspace{
			WorkspaceID:        w.WorkspaceID,
			Root:               w.Root,
			Access:             string(w.Access),
			GitCommonDirectory: git,
			HistoryApproved:    w.GitHistoryApproved,
		})
	}
	for _, x := range in.ExcludedPaths {
		out.Excluded = append(out.Excluded, x.WorkspaceID)
	}
	return out
}

type reader interface {
	Agent(context.Context, executioncap.AgentQuery) (*executioncap.AgentResult, error)
}

// Server is bound to the connector participant by composition.
type Server struct {
	reader reader
}

func New(r reader) Server {
	return Server{reader: r}
}

type Request struct {
	OwnerID     string
	WorkspaceID string
	Root        string
}
type Decision struct {
	Generation         uint64
	GitCommonDirectory string
	Commands           string
	Allowed            bool
	Read               bool
	Write              bool
	Excluded           bool
	// Stored lets what is stored of work in the folder be told.
	Stored bool
}

func (c Server) Current(ctx context.Context, q Request) (Decision, error) {
	if c.reader == nil || q.OwnerID == "" || q.WorkspaceID == "" || q.Root == "" {
		return Decision{}, authority.Fail("AUTHORITY_PATH_DENIED", "computer-policy")
	}
	answer, err := c.reader.Agent(ctx, executioncap.AgentQuery{
		OwnerID:     q.OwnerID,
		WorkspaceID: q.WorkspaceID,
		Root:        q.Root,
	})
	if err != nil {
		return Decision{}, err
	}
	if answer == nil {
		return Decision{}, authority.Fail("AUTHORITY_PATH_DENIED", "computer-policy")
	}
	d := answer.Access
	return Decision{
		Generation:         answer.Generation,
		GitCommonDirectory: answer.GitCommonDirectory,
		Commands:           string(d.Commands),
		Allowed:            d.Allowed(),
		Read:               d.Access == authority.ReadAccess || d.Access == authority.WriteAccess,
		Write:              d.Access == authority.WriteAccess,
		Excluded:           d.Excluded,
		Stored:             d.Stored,
	}, nil
}
