package publication

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// A source with a value of another form is refused before the join, which reads
// some of these forms as valid.
func TestDeriveRefusesEachMalformedSourceValue(t *testing.T) {
	short, upper := strings.Repeat("a", 63), strings.Repeat("A", 64)
	for name, change := range map[string]func(*peer.TaskPublicationSource){
		"no project":          func(s *peer.TaskPublicationSource) { s.ProjectID = "" },
		"spaced model":        func(s *peer.TaskPublicationSource) { s.Model = "a model" },
		"long alias":          func(s *peer.TaskPublicationSource) { s.ModelAlias = strings.Repeat("a", 129) },
		"dashed workspace":    func(s *peer.TaskPublicationSource) { s.WorkspaceID, s.VerifiedWorkspaceID = "-a", "-a" },
		"short config":        func(s *peer.TaskPublicationSource) { s.ConfigDigest = short },
		"upper executable":    func(s *peer.TaskPublicationSource) { s.ExecutableSHA256 = upper },
		"short base":          func(s *peer.TaskPublicationSource) { s.BaseSchemaSHA256 = short },
		"short handoff":       func(s *peer.TaskPublicationSource) { s.HandoffSchemaSHA256, s.Followup = short, nil },
		"padded generation":   func(s *peer.TaskPublicationSource) { s.HostGeneration = "03" },
		"offset grant":        func(s *peer.TaskPublicationSource) { s.GrantedAt = "2030-01-02T04:04:05+01:00" },
		"offset expiry":       func(s *peer.TaskPublicationSource) { s.ExpiresAt = "2030-01-02T05:04:05+01:00" },
		"year zero":           func(s *peer.TaskPublicationSource) { s.GrantedAt = "0000-01-02T03:04:05Z" },
		"no project device":   func(s *peer.TaskPublicationSource) { s.Project.Device = "" },
		"text writer inode":   func(s *peer.TaskPublicationSource) { s.Writer.Inode = "x" },
		"long effort":         func(s *peer.TaskPublicationSource) { s.Effort = strings.Repeat("a", 41) },
		"broken effort":       func(s *peer.TaskPublicationSource) { s.Effort = "hi\ngh" },
		"other protocol":      func(s *peer.TaskPublicationSource) { s.Protocol, s.Followup = "codex-app-server/v3", nil },
		"other sandbox":       func(s *peer.TaskPublicationSource) { s.Sandbox = "danger-full-access" },
		"other approval":      func(s *peer.TaskPublicationSource) { s.ApprovalPolicy = "never" },
		"other access":        func(s *peer.TaskPublicationSource) { s.Access = "execute" },
		"other followup kind": func(s *peer.TaskPublicationSource) { s.Followup.Kind = "kind" },
		"followup protocol":   func(s *peer.TaskPublicationSource) { s.Followup.Protocol = "other" },
		"short followup":      func(s *peer.TaskPublicationSource) { s.Followup.SchemaSHA256 = short },
	} {
		in := formed()
		if _, _, err := derive(t.Context(), answering(in.Source, in.Read), &peer.TaskPublicationFacts{}, in.Grant); err != nil {
			t.Fatal("unedited source refused", err)
		}
		change(in.Source)
		// The grant follows the source: only the form is at fault.
		in.Grant.Workspaces[0].WorkspaceID, in.Grant.Workspaces[0].Access = in.Source.WorkspaceID, in.Source.Access
		if got, read, err := derive(t.Context(), answering(in.Source, in.Read), &peer.TaskPublicationFacts{}, in.Grant); err != task.ErrUnavailable || got != nil || read != nil {
			t.Error(name, got, read, err)
		}
	}
}

// A malformed measurement refuses the publication, of whatever executable it
// speaks. Beside an absent source it is not looked at.
func TestDeriveRefusesAMalformedMeasurement(t *testing.T) {
	for name, change := range map[string]func(*peer.TaskPublicationControls){
		"executable": func(c *peer.TaskPublicationControls) { c.ExecutableSHA256 = "x" },
		"kind":       func(c *peer.TaskPublicationControls) { c.Message.Kind = "codex-followup-schema/v1" },
		"protocol":   func(c *peer.TaskPublicationControls) { c.Interrupt.Protocol = "" },
		"base":       func(c *peer.TaskPublicationControls) { c.Message.BaseSchemaSHA256 = "x" },
		"schema":     func(c *peer.TaskPublicationControls) { c.Interrupt.SchemaSHA256 = "" },
	} {
		in := formed()
		proof := peer.TaskPublicationControl{Kind: "codex-message-schema/v1", Protocol: "codex-app-server/v2", BaseSchemaSHA256: strings.Repeat("b", 64), SchemaSHA256: strings.Repeat("9", 64)}
		message, interrupt := proof, proof
		controls := &peer.TaskPublicationControls{ExecutableSHA256: strings.Repeat("0", 64), Message: &message, Interrupt: &interrupt}
		facts := &peer.TaskPublicationFacts{Controls: controls}
		if _, _, err := derive(t.Context(), answering(in.Source, nil), facts, in.Grant); err != nil {
			t.Fatal("unedited measurement refused", err)
		}
		change(controls)
		if got, _, err := derive(t.Context(), answering(in.Source, nil), facts, in.Grant); err != task.ErrUnavailable || got != nil {
			t.Error(name, got, err)
		}
		if got, _, err := derive(t.Context(), answering(nil, nil), facts, in.Grant); err != nil || got != nil {
			t.Error(name, "beside an absent source", got, err)
		}
	}
}
