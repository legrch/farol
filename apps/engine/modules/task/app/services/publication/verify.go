package publication

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const (
	protocol      = "codex-app-server/v2"
	followupKind  = "codex-followup-schema/v1"
	messageKind   = "codex-message-schema/v1"
	interruptKind = "codex-interrupt-schema/v1"
	maxEffort     = 40
)

var (
	namePattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	digestPattern   = regexp.MustCompile(`^[a-f0-9]{64}$`)
	identityPattern = regexp.MustCompile(`^[0-9]{1,20}$`)
	decimalPattern  = regexp.MustCompile(`^(0|[1-9][0-9]{0,19})$`)
	// instantPattern spells an instant in UTC alone, never with an offset.
	instantPattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?Z$`)
)

// verifySource reports a source whose every value has the form Task publishes.
// What the values say of each other and of the grant is the join's to judge, and
// so are the paths and the instants themselves.
func verifySource(in peer.TaskPublicationSource) bool {
	for _, name := range []string{in.ProjectID, in.WorkspaceID, in.VerifiedWorkspaceID, in.ModelAlias, in.Model} {
		if !namePattern.MatchString(name) {
			return false
		}
	}
	for _, digest := range []string{in.ConfigDigest, in.ExecutableSHA256, in.BaseSchemaSHA256, in.HandoffSchemaSHA256} {
		if !digestPattern.MatchString(digest) {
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
func verifyControls(in *peer.TaskPublicationControls) bool {
	if in == nil {
		return true
	}
	for _, control := range []*peer.TaskPublicationControl{in.Message, in.Interrupt} {
		// Either kind stands in either place: the join leaves out a crossed one.
		if control != nil && (control.Kind != messageKind && control.Kind != interruptKind ||
			!verifyWitness(control.Protocol, control.BaseSchemaSHA256, control.SchemaSHA256)) {
			return false
		}
	}
	return digestPattern.MatchString(in.ExecutableSHA256)
}

func verifyWitness(spoken, base, schema string) bool {
	return spoken == protocol && digestPattern.MatchString(base) && digestPattern.MatchString(schema)
}
