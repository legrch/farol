// Package publication derives the Task source of one Computer publication from
// its saved facts and joins it with the approval published with them. It is
// pure: no IO, ambient clock, host qualification or Task admission.
package publication

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const (
	maxGeneration   uint64 = 9007199254740991
	maxGrant               = 12 * time.Hour
	writeAccess            = "write"
	writableSandbox        = "workspace-write"
)

// JoinQuery carries one publication's Task values. Source and Read are absent
// for a publication without Task metadata.
type JoinQuery struct {
	ProfileID string
	Source    *peer.TaskPublicationSource
	Read      *peer.TaskPublicationRead
	Grant     peer.TaskGrant
}

// JoinResult owns its values: nothing aliases the query.
type JoinResult struct {
	Selection *peer.TaskPublication
	Read      *peer.TaskPublicationRead
}

// Service joins over the owner of the saved source.
type Service struct {
	sources capability.TaskPublicationSources
}

// New joins what sources derives. Without one every derivation is refused.
func New(sources capability.TaskPublicationSources) *Service { return &Service{sources: sources} }

// Join issues no Task admission or physical qualification. The selected metadata
// is tied to this SAME Computer publication; restricted native scopes which the
// existing Codex Selection cannot enforce stay unavailable instead of widening.
// An exact read needs a joined source and exact ASCII IDs; there is no
// normalization or inferred latest turn.
func (Service) Join(_ context.Context, query JoinQuery) (*JoinResult, error) {
	result := &JoinResult{}
	if query.Source != nil {
		selection, err := join(query.ProfileID, *query.Source, query.Grant)
		if err != nil {
			return nil, err
		}
		result.Selection = selection
	}
	if query.Read != nil {
		if result.Selection == nil || !readID(query.Read.ThreadID) || !readID(query.Read.TurnID) {
			return nil, task.ErrUnavailable
		}
		read := *query.Read
		result.Read = &read
	}
	return result, nil
}

func join(profile string, in peer.TaskPublicationSource, grant peer.TaskGrant) (*peer.TaskPublication, error) {
	if !in.ProjectBoundCreateStatus || in.BaseSchemaSHA256 == in.HandoffSchemaSHA256 {
		return nil, task.ErrUnavailable
	}
	var generations [5]uint64
	for i, v := range []string{in.HostGeneration, in.ComputerGeneration, in.GrantHostGeneration, in.GrantComputerGeneration, in.VerifiedComputerGeneration} {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil || n == 0 || n > maxGeneration {
			return nil, task.ErrUnavailable
		}
		generations[i] = n
	}
	if generations[0] != generations[2] || generations[1] != generations[3] || generations[1] != generations[4] || generations[1] != grant.Generation || in.WorkspaceID != in.VerifiedWorkspaceID || in.Project.GitCommonDirectory != in.Writer.GitCommonDirectory {
		return nil, task.ErrUnavailable
	}
	for _, p := range []string{in.Project.Path, in.Writer.Path, in.Project.GitCommonDirectory, in.Writer.GitCommonDirectory, in.ExecutablePath, in.SocketPath, in.ExpectedCodexHome} {
		if !task.Text(p, 4096) || !canonical(p) {
			return nil, task.ErrUnavailable
		}
	}
	// The explicit UTC reference keeps the host's zone out of the parse.
	granted, e1 := time.ParseInLocation(time.RFC3339Nano, in.GrantedAt, time.UTC)
	expires, e2 := time.ParseInLocation(time.RFC3339Nano, in.ExpiresAt, time.UTC)
	if e1 != nil || e2 != nil || granted.Nanosecond()%1000000 != 0 || expires.Nanosecond()%1000000 != 0 || !expires.After(granted) || expires.Sub(granted) > maxGrant || expires.After(grant.ExpiresAt) {
		return nil, task.ErrUnavailable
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
		if w.Root != in.Writer.Path || !task.Text(in.Writer.Device, 20) || !task.Text(in.Writer.Inode, 20) || w.GitCommonDirectory != in.Writer.GitCommonDirectory || !w.HistoryApproved || w.Access != in.Access || (in.Sandbox == writableSandbox && w.Access != writeAccess) {
			return nil, task.ErrUnavailable
		}
	}
	if matched != 1 || slices.Contains(grant.Excluded, in.WorkspaceID) {
		return nil, task.ErrUnavailable
	}
	out := &peer.TaskPublication{
		Binding: task.Binding{Provider: task.Codex, ProfileID: profile,
			ProjectID: in.ProjectID, WorkspaceID: in.WorkspaceID, Project: in.Project, Writer: in.Writer,
			ModelAlias: in.ModelAlias, Model: in.Model, Effort: in.Effort, ConfigDigest: in.ConfigDigest},
		ExecutablePath: in.ExecutablePath, ExecutableSHA256: in.ExecutableSHA256,
		SocketPath: in.SocketPath, ExpectedCodexHome: in.ExpectedCodexHome,
		Protocol: in.Protocol, SchemaSHA256: in.HandoffSchemaSHA256,
		Sandbox: in.Sandbox, ApprovalPolicy: in.ApprovalPolicy, GrantedAt: granted.UTC(), ExpiresAt: expires.UTC(),
		HostGeneration: generations[0], ComputerGeneration: generations[1],
		GrantHostGeneration: generations[2], GrantComputerGeneration: generations[3],
		VerifiedComputerGeneration: generations[4], VerifiedWorkspaceID: in.VerifiedWorkspaceID, Access: in.Access,
	}
	if q := in.Followup; q != nil {
		if q.Protocol != in.Protocol || q.BaseSchemaSHA256 != in.HandoffSchemaSHA256 || q.SchemaSHA256 == in.HandoffSchemaSHA256 || q.SchemaSHA256 == in.BaseSchemaSHA256 {
			return nil, task.ErrUnavailable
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
func covering(in peer.TaskPublicationSource, q *peer.TaskPublicationControl, kind string) *peer.TaskPublicationControl {
	if q == nil || q.Kind != kind || q.Protocol != in.Protocol || q.BaseSchemaSHA256 != in.HandoffSchemaSHA256 || q.SchemaSHA256 == in.HandoffSchemaSHA256 {
		return nil
	}
	witness := *q
	return &witness
}

// canonical accepts a clean absolute path below the root.
func canonical(p string) bool {
	if !strings.HasPrefix(p, "/") {
		return false
	}
	for _, segment := range strings.Split(p[1:], "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

func readID(id string) bool {
	if len(id) < 1 || len(id) > 120 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			return false
		}
	}
	return true
}
