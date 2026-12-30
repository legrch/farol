package publication

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// MaxGeneration bounds every generation and clock that one publication carries.
const MaxGeneration uint64 = 9007199254740991

// Facts is what one publication says beside its approval: the
// saved settings at one moment, and what was measured of its Codex, which is
// saved nowhere.
type Facts struct {
	Snapshot  []byte
	NowMillis int64
	Controls  *Controls
}

// Source is the derived Task source. Generations and instants
// keep their spelling; the join parses them.
type Source struct {
	ProjectID, WorkspaceID                                          string
	Project, Writer                                                 task.Root
	ModelAlias, Model, Effort, ConfigDigest                         string
	ExecutablePath, ExecutableSHA256, SocketPath, ExpectedCodexHome string
	Protocol, BaseSchemaSHA256, HandoffSchemaSHA256                 string
	Sandbox, ApprovalPolicy                                         string
	GrantedAt, ExpiresAt                                            string
	HostGeneration, ComputerGeneration                              string
	GrantHostGeneration, GrantComputerGeneration                    string
	VerifiedWorkspaceID, VerifiedComputerGeneration, Access         string
	ProjectBoundCreateStatus                                        bool
	Followup                                                        *Followup
	// Measured says that this run of the desktop read this executable's schema and
	// found no message proof. Without it a missing one is not known to be lacking.
	Measured           bool
	Message, Interrupt *Control
}

// Followup is the independent follow-up schema witness.
type Followup struct {
	Kind, Protocol, BaseSchemaSHA256, SchemaSHA256 string
}

// Read is the exact saved thread and turn a source may carry.
type Read struct{ ThreadID, TurnID string }

// With is the source with what was measured of its own executable. A measurement
// of another one says nothing of this.
func (source Source) With(controls *Controls) *Source {
	if controls != nil && controls.ExecutableSHA256 == source.ExecutableSHA256 {
		// Only a Codex that was read and lacks the proof: a witness that is
		// missing for another reason says nothing of it.
		source.Measured = controls.MessageLacking
		source.Message, source.Interrupt = controls.Message, controls.Interrupt
	}
	return &source
}

const (
	protocol     = "codex-app-server/v2"
	followupKind = "codex-followup-schema/v1"
	maxEffort    = 40
)

var (
	namePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	identityPattern = regexp.MustCompile(`^[0-9]{1,20}$`)
	decimalPattern  = regexp.MustCompile(`^(0|[1-9][0-9]{0,19})$`)
	// instantPattern spells an instant in UTC alone, never with an offset.
	instantPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$`)
)

// WellFormed reports a source whose every value has the form Task publishes.
// What the values say of each other and of the grant is the join's to judge, and
// so are the paths and the instants themselves.
func (in Source) WellFormed(journalOnly bool) bool {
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
