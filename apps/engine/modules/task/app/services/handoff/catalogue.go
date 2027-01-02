package handoff

import (
	"context"
	"errors"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type CatalogueQuery struct{}

// CatalogueResult has the projects an agent may be started in now. Reason is the
// code of why there is none, and empty beside a project. Partial says that the
// list was full.
type CatalogueResult struct {
	Projects []Project
	Reason   string
	Partial  bool
}

func (s *Service) Catalogue(ctx context.Context, _ CatalogueQuery) (*CatalogueResult, error) {
	return seen(ctx, s, func(ctx context.Context, one call) (*CatalogueResult, error) {
		if err := asked(ctx, one.by.Caller); err != nil {
			return nil, err
		}
		// A launch that may not create starts no server to list anything.
		if !s.d.Rights.Creates() {
			return &CatalogueResult{Reason: domain.ErrUnsupported.Error()}, nil
		}
		listed, err := one.Projects.Projects(ctx)
		// What the publication refuses is why there is no project. Any other
		// failure is the call's, so that preparing never reads as none.
		for _, refusal := range []error{domain.ErrFullAccess, domain.ErrAgentWorkspace} {
			if errors.Is(err, refusal) {
				return &CatalogueResult{Reason: refusal.Error()}, nil
			}
		}
		if err != nil {
			return nil, err
		}
		out := &CatalogueResult{}
		for _, candidate := range listed.Candidates {
			covered, err := one.Access.Offers(ctx, capabilityport.OffersParams{
				Party:     one.by,
				Candidate: candidate,
			})
			// A folder that is refused for itself hides its project alone.
			if task.RowAlone(err) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if !covered {
				continue
			}
			// Only what this caller may work in fills the list.
			if out.Partial = len(out.Projects) == maximumProjects; out.Partial {
				break
			}
			out.Projects = append(out.Projects, s.project(ctx, candidate))
		}
		if len(out.Projects) == 0 {
			out.Reason = domain.ErrAgentProject.Error()
		}
		if err := one.by.Caller(ctx); err != nil {
			return nil, err
		}
		return out, nil
	})
}

// maximumProjects is what one answer may carry.
const maximumProjects = 100

// project is one candidate as it is told, at the revision its folder is at now.
func (s *Service) project(ctx context.Context, candidate publication.Candidate) Project {
	b := candidate.Binding
	revision, err := s.d.Revisions.Head(ctx, b.Writer)
	if err != nil {
		revision = ""
	}
	program := candidate.Program.Joined()
	offered := task.Proven(program.Message.Supported(), program.Followup.Supported(), program.Interrupt.Supported())
	offered.Create = offered.Create && revision != ""
	// A launch that may only create serves no other change.
	if !s.d.Rights.Controls() {
		offered = task.Capabilities{Create: offered.Create}
	}
	return Project{
		ProjectID:      candidate.ID(),
		WorkspaceID:    b.WorkspaceID,
		Folder:         b.Writer.Path,
		Revision:       revision,
		Provider:       b.Provider,
		Model:          b.Model,
		Effort:         b.Effort,
		Sandbox:        publication.AgentSandbox,
		ApprovalPolicy: publication.AgentApproval,
		ExpiresAt:      candidate.ExpiresAt,
		See:            true,
		Control:        true,
		Capabilities:   offered,
	}
}

// Project is one project that a task may be started in. Its ID is opaque.
// Revision is empty when it cannot be read.
type Project struct {
	ProjectID      string
	WorkspaceID    string
	Folder         string
	Revision       string
	Provider       task.Provider
	Model          string
	Effort         string
	Sandbox        string
	ApprovalPolicy string
	ExpiresAt      time.Time
	See            bool
	Control        bool
	Capabilities   task.Capabilities
}
