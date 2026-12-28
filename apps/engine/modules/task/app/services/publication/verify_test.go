package publication

import (
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// A source with a value of another form is refused before the join, which reads
// some of these forms as valid.
func TestDeriveRefusesEachMalformedSourceValue(t *testing.T) {
	short, upper := strings.Repeat("a", 63), strings.Repeat("A", 64)
	for name, change := range map[string]func(*publication.Source){
		"no project":          func(s *publication.Source) { s.ProjectID = "" },
		"spaced model":        func(s *publication.Source) { s.Model = "a model" },
		"long alias":          func(s *publication.Source) { s.ModelAlias = strings.Repeat("a", 129) },
		"dashed workspace":    func(s *publication.Source) { s.WorkspaceID, s.VerifiedWorkspaceID = "-a", "-a" },
		"short config":        func(s *publication.Source) { s.ConfigDigest = short },
		"upper executable":    func(s *publication.Source) { s.ExecutableSHA256 = upper },
		"short base":          func(s *publication.Source) { s.BaseSchemaSHA256 = short },
		"short handoff":       func(s *publication.Source) { s.HandoffSchemaSHA256, s.Followup = short, nil },
		"padded generation":   func(s *publication.Source) { s.HostGeneration = "03" },
		"offset grant":        func(s *publication.Source) { s.GrantedAt = "2030-01-02T04:04:05+01:00" },
		"offset expiry":       func(s *publication.Source) { s.ExpiresAt = "2030-01-02T05:04:05+01:00" },
		"year zero":           func(s *publication.Source) { s.GrantedAt = "0000-01-02T03:04:05Z" },
		"no project device":   func(s *publication.Source) { s.Project.Device = "" },
		"text writer inode":   func(s *publication.Source) { s.Writer.Inode = "x" },
		"long effort":         func(s *publication.Source) { s.Effort = strings.Repeat("a", 41) },
		"broken effort":       func(s *publication.Source) { s.Effort = "hi\ngh" },
		"other protocol":      func(s *publication.Source) { s.Protocol, s.Followup = "codex-app-server/v3", nil },
		"other sandbox":       func(s *publication.Source) { s.Sandbox = "danger-full-access" },
		"other approval":      func(s *publication.Source) { s.ApprovalPolicy = "never" },
		"other access":        func(s *publication.Source) { s.Access = "execute" },
		"other followup kind": func(s *publication.Source) { s.Followup.Kind = "kind" },
		"followup protocol":   func(s *publication.Source) { s.Followup.Protocol = "other" },
		"short followup":      func(s *publication.Source) { s.Followup.SchemaSHA256 = short },
	} {
		in := formed()
		if _, _, err := derive(t.Context(), answering(in.Source, in.Read), &publication.Facts{}, in.Grant); err != nil {
			t.Fatal("unedited source refused", err)
		}
		change(in.Source)
		// The grant follows the source: only the form is at fault.
		in.Grant.Workspaces[0].WorkspaceID, in.Grant.Workspaces[0].Access = in.Source.WorkspaceID, in.Source.Access
		if got, read, err := derive(t.Context(), answering(in.Source, in.Read), &publication.Facts{}, in.Grant); err != task.ErrUnavailable || got != nil || read != nil {
			t.Error(name, got, read, err)
		}
	}
}

// A malformed measurement refuses the publication, of whatever executable it
// speaks. Beside an absent source it is not looked at.
func TestDeriveRefusesAMalformedMeasurement(t *testing.T) {
	for name, change := range map[string]func(*publication.Controls){
		"executable": func(c *publication.Controls) { c.ExecutableSHA256 = "x" },
		"kind":       func(c *publication.Controls) { c.Message.Kind = "codex-followup-schema/v1" },
		"protocol":   func(c *publication.Controls) { c.Interrupt.Protocol = "" },
		"base":       func(c *publication.Controls) { c.Message.BaseSchemaSHA256 = "x" },
		"schema":     func(c *publication.Controls) { c.Interrupt.SchemaSHA256 = "" },
	} {
		in := formed()
		proof := publication.Control{Kind: "codex-message-schema/v1", Protocol: "codex-app-server/v2", BaseSchemaSHA256: strings.Repeat("b", 64), SchemaSHA256: strings.Repeat("9", 64)}
		message, interrupt := proof, proof
		controls := &publication.Controls{ExecutableSHA256: strings.Repeat("0", 64), Message: &message, Interrupt: &interrupt}
		facts := &publication.Facts{Controls: controls}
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
