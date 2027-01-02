package publication

import (
	"slices"
	"strconv"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const (
	maxGrant        = 12 * time.Hour
	readAccess      = "read"
	writeAccess     = "write"
	writableSandbox = "workspace-write"
)

// Join joins the Task values of one publication; source is absent for a
// publication without Task metadata. Nothing of the answer aliases it.
// Join issues no Task admission or physical qualification. The selected metadata
// is tied to this SAME Computer publication; restricted native scopes which the
// existing Codex Selection cannot enforce stay unavailable instead of widening.
func Join(profileID string, source *Source, grant Grant) (*Publication, error) {
	if source == nil {
		return nil, nil
	}
	return join(profileID, *source, grant)
}

func join(profile string, in Source, grant Grant) (*Publication, error) {
	if !in.ProjectBoundCreateStatus || in.BaseSchemaSHA256 == in.HandoffSchemaSHA256 {
		return nil, domain.ErrUnavailable
	}
	var generations [5]uint64
	for i, v := range []string{in.HostGeneration, in.ComputerGeneration, in.GrantHostGeneration, in.GrantComputerGeneration, in.VerifiedComputerGeneration} {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil || n == 0 && !(grant.JournalOnly && i == 4) || n > MaxGeneration {
			return nil, domain.ErrUnavailable
		}
		generations[i] = n
	}
	if generations[0] != generations[2] || generations[1] != grant.Generation || in.Project.GitCommonDirectory != in.Writer.GitCommonDirectory {
		return nil, domain.ErrUnavailable
	}
	if grant.JournalOnly {
		if grant.FullShell || generations[3] >= grant.Generation || generations[4] != 0 || in.VerifiedWorkspaceID != "" {
			return nil, domain.ErrUnavailable
		}
	} else if generations[1] != generations[3] || generations[1] != generations[4] || in.WorkspaceID != in.VerifiedWorkspaceID {
		return nil, domain.ErrUnavailable
	}
	for _, p := range []string{in.Project.Path, in.Writer.Path, in.Project.GitCommonDirectory, in.Writer.GitCommonDirectory, in.ExecutablePath, in.SocketPath, in.ExpectedCodexHome} {
		if !task.Text(p, 4096) || !task.CleanAbsolutePath(p) {
			return nil, domain.ErrUnavailable
		}
	}
	// The explicit UTC reference keeps the host's zone out of the parse.
	granted, e1 := time.ParseInLocation(time.RFC3339Nano, in.GrantedAt, time.UTC)
	expires, e2 := time.ParseInLocation(time.RFC3339Nano, in.ExpiresAt, time.UTC)
	if e1 != nil || e2 != nil || granted.Nanosecond()%1000000 != 0 || expires.Nanosecond()%1000000 != 0 || !expires.After(granted) || expires.Sub(granted) > maxGrant || expires.After(grant.ExpiresAt) {
		return nil, domain.ErrUnavailable
	}
	matched := 0
	for _, w := range grant.Workspaces {
		if w.WorkspaceID != in.WorkspaceID {
			continue
		}
		matched++
		// Path-bound approval: join by workspace ID, path, access and Git
		// metadata. The published writer tuple is the live witness frozen at
		// route setup; native dispatch verifies it, not the saved pair.
		if w.Root != in.Writer.Path || !task.Text(in.Writer.Device, 20) || !task.Text(in.Writer.Inode, 20) || w.GitCommonDirectory != in.Writer.GitCommonDirectory || (!grant.JournalOnly && !w.HistoryApproved) || w.Access != in.Access || (in.Sandbox == writableSandbox && w.Access != writeAccess) {
			return nil, domain.ErrUnavailable
		}
	}
	if matched != 1 || slices.Contains(grant.Excluded, in.WorkspaceID) {
		return nil, domain.ErrUnavailable
	}
	// A saved record remains readable when command permission is withdrawn.
	// Broad provider reads cannot honor an exclusion in another workspace.
	out := &Publication{
		JournalOnly: grant.JournalOnly,
		FullShell:   grant.FullShell && len(grant.Excluded) == 0,
		Binding: task.Binding{
			Provider:     task.Codex,
			ProfileID:    profile,
			ProjectID:    in.ProjectID,
			WorkspaceID:  in.WorkspaceID,
			Project:      in.Project,
			Writer:       in.Writer,
			ModelAlias:   in.ModelAlias,
			Model:        in.Model,
			Effort:       in.Effort,
			ConfigDigest: in.ConfigDigest,
		},
		ExecutablePath:             in.ExecutablePath,
		ExecutableSHA256:           in.ExecutableSHA256,
		SocketPath:                 in.SocketPath,
		ExpectedCodexHome:          in.ExpectedCodexHome,
		Protocol:                   in.Protocol,
		SchemaSHA256:               in.HandoffSchemaSHA256,
		Sandbox:                    in.Sandbox,
		ApprovalPolicy:             in.ApprovalPolicy,
		GrantedAt:                  granted.UTC(),
		ExpiresAt:                  expires.UTC(),
		HostGeneration:             generations[0],
		ComputerGeneration:         generations[1],
		GrantHostGeneration:        generations[2],
		GrantComputerGeneration:    generations[3],
		VerifiedComputerGeneration: generations[4],
		VerifiedWorkspaceID:        in.VerifiedWorkspaceID,
		Access:                     in.Access,
	}
	if grant.JournalOnly {
		return out, nil
	}
	if q := in.Followup; q != nil {
		if q.Protocol != in.Protocol || q.BaseSchemaSHA256 != in.HandoffSchemaSHA256 || q.SchemaSHA256 == in.HandoffSchemaSHA256 || q.SchemaSHA256 == in.BaseSchemaSHA256 {
			return nil, domain.ErrUnavailable
		}
		witness := *q
		out.Followup = &witness
	}
	out.Measured = in.Measured
	out.Message = covering(in, in.Message, messageKind)
	out.Interrupt = covering(in, in.Interrupt, interruptKind)
	return out, nil
}

// covering keeps the witness of a further control that was measured over the
// published schema. One that was not proves nothing and is left out: the
// publication itself stands.
func covering(in Source, q *Control, kind string) *Control {
	if q == nil || q.Kind != kind || q.Protocol != in.Protocol || q.BaseSchemaSHA256 != in.HandoffSchemaSHA256 || q.SchemaSHA256 == in.HandoffSchemaSHA256 {
		return nil
	}
	witness := *q
	return &witness
}
