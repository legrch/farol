package publication

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// formed is the query whose every value has the form Task publishes.
func formed() saved {
	q := query()
	q.Source.ConfigDigest, q.Source.ExecutableSHA256 = strings.Repeat("c", 64), strings.Repeat("a", 64)
	q.Source.BaseSchemaSHA256, q.Source.HandoffSchemaSHA256 = strings.Repeat("e", 64), strings.Repeat("b", 64)
	q.Source.Followup = &publication.Control{
		Kind:             "codex-followup-schema/v1",
		Protocol:         "codex-app-server/v2",
		BaseSchemaSHA256: strings.Repeat("b", 64),
		SchemaSHA256:     strings.Repeat("d", 64),
	}
	return q
}

func TestDeriveRefusesBeforeAndAfterTheOwner(t *testing.T) {
	facts := &publication.Facts{Snapshot: []byte("{}")}
	calls := 0
	absent := sourcesFunc(func(context.Context, []byte, int64) (*publication.Source, error) {
		calls++
		return nil, nil
	})
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, now := range []int64{9007199254740992, -9007199254740992} {
		if _, err := derive(t.Context(), absent, &publication.Facts{NowMillis: now}, publication.Grant{}); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal(now, err)
		}
	}
	for name, ctx := range map[string]context.Context{
		"nil":      nil,
		"canceled": canceled,
	} {
		if _, err := derive(ctx, absent, facts, publication.Grant{}); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal(name, err)
		}
	}
	if _, err := New(nil, "").FindPublication(t.Context(), capabilityport.FindPublicationParams{
		Facts: facts,
		Grant: publication.Grant{},
	}); !errors.Is(err, domain.ErrUnavailable) || calls != 0 {
		t.Fatal("owner was asked for refused facts", calls, err)
	}
	// Omitted facts need no owner and no live call.
	if out, err := New(nil, "").FindPublication(canceled, capabilityport.FindPublicationParams{
		Facts: nil,
		Grant: publication.Grant{},
	}); err != nil || out != nil {
		t.Fatal("omitted facts needed an owner", out, err)
	}
	if got, err := derive(t.Context(), absent, facts, publication.Grant{}); got != nil || err != nil {
		t.Fatal("absence was not empty", got, err)
	}
	in := formed()
	for name, answer := range map[string]func(context.CancelFunc) error{
		"owner error":     func(context.CancelFunc) error { return errors.New("owner") },
		"canceled during": func(stop context.CancelFunc) error { stop(); return nil },
	} {
		ctx, stop := context.WithCancel(t.Context())
		asked := 0
		owner := sourcesFunc(func(context.Context, []byte, int64) (*publication.Source, error) {
			asked++
			return in.Source, answer(stop)
		})
		if got, err := derive(ctx, owner, facts, in.Grant); err != domain.ErrUnavailable || got != nil || asked != 1 {
			t.Fatal(name, asked, err)
		}
		stop()
	}
}

// The controls are measured and saved nowhere. One that was not measured over the
// published schema of this executable proves nothing, and costs the publication
// nothing.
func TestDeriveKeepsOnlyControlsMeasuredOverThePublishedSchema(t *testing.T) {
	proof := func(kind string) *publication.Control {
		return &publication.Control{
			Kind:             kind,
			Protocol:         "codex-app-server/v2",
			BaseSchemaSHA256: strings.Repeat("b", 64),
			SchemaSHA256:     strings.Repeat("9", 64),
		}
	}
	message, interrupt := "codex-message-schema/v1", "codex-interrupt-schema/v1"
	for name, tc := range map[string]struct {
		change    func(*publication.Controls)
		message   bool
		interrupt bool
		lacks     bool
	}{
		"both":               {change: func(*publication.Controls) {}, message: true, interrupt: true},
		"message only":       {change: func(c *publication.Controls) { c.Interrupt = nil }, message: true},
		"another executable": {change: func(c *publication.Controls) { c.ExecutableSHA256 = strings.Repeat("0", 64) }},
		"another schema": {
			change:    func(c *publication.Controls) { c.Message.BaseSchemaSHA256 = strings.Repeat("0", 64) },
			interrupt: true,
		},
		"the schema itself": {
			change:  func(c *publication.Controls) { c.Interrupt.SchemaSHA256 = strings.Repeat("b", 64) },
			message: true,
		},
		"in the wrong place": {change: func(c *publication.Controls) { c.Message, c.Interrupt = proof(interrupt), proof(message) }},
		// Only a Codex that was read and has no proof lacks it: a witness that did
		// not come, or that covers nothing, says nothing.
		"read and lacking": {
			change:    func(c *publication.Controls) { c.Message, c.MessageLacking = nil, true },
			interrupt: true,
			lacks:     true,
		},
		"not read": {change: func(c *publication.Controls) { c.Message = nil }, interrupt: true},
		"another's lacking": {change: func(c *publication.Controls) {
			c.ExecutableSHA256, c.Message, c.MessageLacking = strings.Repeat("0", 64), nil, true
		}},
	} {
		in := formed()
		controls := &publication.Controls{
			ExecutableSHA256: in.Source.ExecutableSHA256,
			Message:          proof(message),
			Interrupt:        proof(interrupt),
		}
		tc.change(controls)
		got, err := derive(t.Context(), answering(in.Source), &publication.Facts{Controls: controls}, in.Grant)
		if err != nil || got == nil || got.Followup == nil || (got.Message != nil) != tc.message || (got.Interrupt != nil) != tc.interrupt {
			t.Fatal(name, got, err)
		}
		if got.Measured != tc.lacks {
			t.Fatal(name, "measured", got.Measured)
		}
		if tc.message && (*got.Message != *proof(message) || got.Message == controls.Message) {
			t.Fatal(name, *got.Message)
		}
	}
}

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
		if _, err := derive(t.Context(), answering(in.Source), &publication.Facts{}, in.Grant); err != nil {
			t.Fatal("unedited source refused", err)
		}
		change(in.Source)
		// The grant follows the source: only the form is at fault.
		in.Grant.Workspaces[0].WorkspaceID, in.Grant.Workspaces[0].Access = in.Source.WorkspaceID, in.Source.Access
		if got, err := derive(t.Context(), answering(in.Source), &publication.Facts{}, in.Grant); err != domain.ErrUnavailable || got != nil {
			t.Error(name, got, err)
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
		proof := publication.Control{
			Kind:             "codex-message-schema/v1",
			Protocol:         "codex-app-server/v2",
			BaseSchemaSHA256: strings.Repeat("b", 64),
			SchemaSHA256:     strings.Repeat("9", 64),
		}
		message, interrupt := proof, proof
		controls := &publication.Controls{
			ExecutableSHA256: strings.Repeat("0", 64),
			Message:          &message,
			Interrupt:        &interrupt,
		}
		facts := &publication.Facts{Controls: controls}
		if _, err := derive(t.Context(), answering(in.Source), facts, in.Grant); err != nil {
			t.Fatal("unedited measurement refused", err)
		}
		change(controls)
		if got, err := derive(t.Context(), answering(in.Source), facts, in.Grant); err != domain.ErrUnavailable || got != nil {
			t.Error(name, got, err)
		}
		if got, err := derive(t.Context(), answering(nil), facts, in.Grant); err != nil || got != nil {
			t.Error(name, "beside an absent source", got, err)
		}
	}
}

func TestDeriveAsksWithTheFactsAndJoinsTheAnswer(t *testing.T) {
	in := formed()
	var asked string
	var at int64
	owner := sourcesFunc(func(_ context.Context, snapshot []byte, now int64) (*publication.Source, error) {
		asked, at = string(snapshot), now
		return in.Source, nil
	})
	for _, now := range []int64{9007199254740991, -9007199254740991, 0} {
		got, err := derive(t.Context(), owner, &publication.Facts{
			Snapshot:  []byte("snapshot"),
			NowMillis: now,
		}, in.Grant)
		if err != nil || asked != "snapshot" || at != now {
			t.Fatal(asked, at, err)
		}
		if got.Binding.ProfileID != "profile" || got.Binding.ProjectID != "project" || got.Binding.Effort != "high" || *got.Followup != *in.Source.Followup {
			t.Fatalf("%+v", got)
		}
	}
	crossed := in.Grant
	crossed.Generation = 8
	if got, err := derive(t.Context(), owner, &publication.Facts{}, crossed); err != domain.ErrUnavailable || got != nil {
		t.Fatal("crossed grant joined", got, err)
	}
}

var granted = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

// saved is one publication that joins.
type saved struct {
	Source *publication.Source
	Grant  publication.Grant
}

func query() saved {
	writer := task.Root{
		Path:               "/writer",
		Device:             "3",
		Inode:              "4",
		GitCommonDirectory: "/project/.git",
	}
	return saved{
		Source: &publication.Source{
			ProjectID:   "project",
			WorkspaceID: "workspace",
			Project: task.Root{
				Path:               "/project",
				Device:             "1",
				Inode:              "2",
				GitCommonDirectory: "/project/.git",
			},
			Writer:                     writer,
			ModelAlias:                 "alias",
			Model:                      "model",
			Effort:                     "high",
			ConfigDigest:               "config",
			ExecutablePath:             "/bin/codex",
			ExecutableSHA256:           "executable-sha",
			SocketPath:                 "/run/socket",
			ExpectedCodexHome:          "/home/codex",
			Protocol:                   "codex-app-server/v2",
			BaseSchemaSHA256:           "base",
			HandoffSchemaSHA256:        "handoff",
			Sandbox:                    "workspace-write",
			ApprovalPolicy:             "on-request",
			GrantedAt:                  granted.Format(time.RFC3339Nano),
			ExpiresAt:                  granted.Add(time.Hour).Format(time.RFC3339Nano),
			HostGeneration:             "3",
			ComputerGeneration:         "7",
			GrantHostGeneration:        "3",
			GrantComputerGeneration:    "7",
			VerifiedWorkspaceID:        "workspace",
			VerifiedComputerGeneration: "7",
			Access:                     "write",
			ProjectBoundCreateStatus:   true,
			Followup: &publication.Control{
				Kind:             "kind",
				Protocol:         "codex-app-server/v2",
				BaseSchemaSHA256: "handoff",
				SchemaSHA256:     "followup",
			},
		},
		Grant: publication.Grant{
			Generation: 7,
			ExpiresAt:  granted.Add(2 * time.Hour),
			Workspaces: []publication.GrantWorkspace{
				{
					WorkspaceID:        "workspace",
					Root:               "/writer",
					Access:             "write",
					GitCommonDirectory: "/project/.git",
					HistoryApproved:    true,
				},
			},
		},
	}
}

// sourcesFunc answers as the owner of the saved source.
type sourcesFunc func(context.Context, []byte, int64) (*publication.Source, error)

func (f sourcesFunc) FindSource(ctx context.Context, input capabilityport.FindSourceParams) (*publication.Source, error) {
	snapshot, now := input.Snapshot, input.NowMillis

	return f(ctx, snapshot, now)
}

// answering is an owner that always gives this source.
func answering(source *publication.Source) sourcesFunc {
	return func(context.Context, []byte, int64) (*publication.Source, error) {
		return source, nil
	}
}

func derive(ctx context.Context, sources sourcesFunc, facts *publication.Facts, grant publication.Grant) (*publication.Publication, error) {
	return New(sources, "profile").FindPublication(ctx, capabilityport.FindPublicationParams{
		Facts: facts,
		Grant: grant,
	})
}
