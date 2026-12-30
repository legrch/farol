package publication

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// DeriveQuery is what one publication says for Task: its facts, nil for one that
// says nothing of Task, and the grant of the approval published with them.
type DeriveQuery struct {
	ProfileID string
	Facts     *publication.Facts
	Grant     publication.Grant
}

// DeriveResult is what the publication carries for Task. Neither value is an
// absent source, which clears an earlier one.
type DeriveResult struct {
	Selection *publication.Publication
	Read      *publication.Read
}

// Derive asks the source's owner for the source of the facts, adds what was
// measured beside them and joins it with the grant. Every failure is a refusal:
// there is no fallback to an earlier source.
func (s *Service) Derive(ctx context.Context, query DeriveQuery) (*DeriveResult, error) {
	facts := query.Facts
	if facts == nil {
		return &DeriveResult{}, nil
	}
	if s.sources == nil || ctx == nil || ctx.Err() != nil || facts.NowMillis < -int64(maxGeneration) || facts.NowMillis > int64(maxGeneration) {
		return nil, task.ErrUnavailable
	}
	source, read, err := s.sources.Source(ctx, facts.Snapshot, facts.NowMillis, query.Grant.JournalOnly)
	if ctx.Err() != nil || err != nil {
		return nil, task.ErrUnavailable
	}
	if source != nil {
		// Nothing of the controls is saved: they come beside the saved facts.
		if !verifySource(*source, query.Grant.JournalOnly) || !verifyControls(facts.Controls) {
			return nil, task.ErrUnavailable
		}
		source = measured(*source, facts.Controls)
	}
	joined, err := s.Join(ctx, JoinQuery{ProfileID: query.ProfileID, Source: source, Read: read, Grant: query.Grant})
	if err != nil {
		return nil, err
	}
	return &DeriveResult{Selection: joined.Selection, Read: joined.Read}, nil
}

// measured is source with what was measured of its own executable. A measurement
// of another one says nothing of this.
func measured(source publication.Source, controls *publication.Controls) *publication.Source {
	if controls != nil && controls.ExecutableSHA256 == source.ExecutableSHA256 {
		// Only a Codex that was read and lacks the proof: a witness that is
		// missing for another reason says nothing of it.
		source.Measured = controls.MessageLacking
		source.Message, source.Interrupt = controls.Message, controls.Interrupt
	}
	return &source
}

const (
	protocol      = "codex-app-server/v2"
	followupKind  = "codex-followup-schema/v1"
	messageKind   = "codex-message-schema/v1"
	interruptKind = "codex-interrupt-schema/v1"
	maxEffort     = 40
)

var (
	namePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	identityPattern = regexp.MustCompile(`^[0-9]{1,20}$`)
	decimalPattern  = regexp.MustCompile(`^(0|[1-9][0-9]{0,19})$`)
	// instantPattern spells an instant in UTC alone, never with an offset.
	instantPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$`)
)

// verifySource reports a source whose every value has the form Task publishes.
// What the values say of each other and of the grant is the join's to judge, and
// so are the paths and the instants themselves.
func verifySource(in publication.Source, journalOnly bool) bool {
	if !journalOnly && !namePattern.MatchString(in.VerifiedWorkspaceID) {
		return false
	}
	for _, name := range []string{in.ProjectID, in.WorkspaceID, in.ModelAlias, in.Model} {
		if !namePattern.MatchString(name) {
			return false
		}
	}
	for _, digest := range []string{in.ConfigDigest, in.ExecutableSHA256, in.BaseSchemaSHA256, in.HandoffSchemaSHA256} {
		if !hexdigest.Valid(digest) {
			return false
		}
	}
	for _, number := range []string{in.HostGeneration, in.ComputerGeneration, in.GrantHostGeneration, in.GrantComputerGeneration, in.VerifiedComputerGeneration} {
		if _, err := strconv.ParseUint(number, 10, 64); err != nil || !decimalPattern.MatchString(number) {
			return false
		}
	}
	for _, instant := range []string{in.GrantedAt, in.ExpiresAt} {
		if !instantPattern.MatchString(instant) || strings.HasPrefix(instant, "0000") {
			return false
		}
	}
	return verifyRoot(in.Project) && verifyRoot(in.Writer) &&
		len(in.Effort) <= maxEffort && !strings.ContainsAny(in.Effort, "\x00\r\n") &&
		in.Protocol == protocol &&
		slices.Contains([]string{"read-only", writableSandbox}, in.Sandbox) &&
		slices.Contains([]string{"untrusted", "on-request"}, in.ApprovalPolicy) &&
		slices.Contains([]string{"read", writeAccess}, in.Access) &&
		(in.Followup == nil || in.Followup.Kind == followupKind &&
			verifyWitness(in.Followup.Protocol, in.Followup.BaseSchemaSHA256, in.Followup.SchemaSHA256))
}

func verifyRoot(root task.Root) bool {
	return identityPattern.MatchString(root.Device) && identityPattern.MatchString(root.Inode)
}

// verifyControls reports a measurement in the form a check of the host gives it,
// also one of another executable. No measurement is well formed.
func verifyControls(in *publication.Controls) bool {
	if in == nil {
		return true
	}
	for _, control := range []*publication.Control{in.Message, in.Interrupt} {
		// Either kind stands in either place: the join leaves out a crossed one.
		if control != nil && (control.Kind != messageKind && control.Kind != interruptKind ||
			!verifyWitness(control.Protocol, control.BaseSchemaSHA256, control.SchemaSHA256)) {
			return false
		}
	}
	return hexdigest.Valid(in.ExecutableSHA256)
}

func verifyWitness(spoken, base, schema string) bool {
	return spoken == protocol && hexdigest.Valid(base) && hexdigest.Valid(schema)
}
