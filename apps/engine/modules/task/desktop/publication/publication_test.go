package publication

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/contracts/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func publicationFixture() (wire.TaskCodexSource, peer.TaskGrant) {
	granted := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	effort := "high"
	root := wire.TaskSourceRoot{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/project/.git"}
	project := wire.TaskSourceRoot{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/project/.git"}
	source := wire.TaskCodexSource{
		ProjectId: "project", WorkspaceId: "workspace", Project: project, Writer: root,
		ModelAlias: "alias", Model: "model", Effort: &effort, ConfigDigest: strings.Repeat("c", 64),
		ExecutablePath: "/bin/codex", ExecutableSha256: strings.Repeat("a", 64), Protocol: "codex-app-server/v2",
		BaseSchemaSha256: strings.Repeat("e", 64), HandoffSchemaSha256: strings.Repeat("b", 64),
		Followup:   &wire.TaskSourceFollowup{Kind: "codex-followup-schema/v1", Protocol: "codex-app-server/v2", BaseSchemaSha256: strings.Repeat("b", 64), SchemaSha256: strings.Repeat("d", 64)},
		SocketPath: "/run/socket", ExpectedCodexHome: "/home/codex", Sandbox: "workspace-write", ApprovalPolicy: "on-request",
		GrantedAt: granted.Format(time.RFC3339Nano), ExpiresAt: granted.Add(time.Hour).Format(time.RFC3339Nano),
		HostGeneration: "3", ComputerGeneration: "7", GrantHostGeneration: "3", GrantComputerGeneration: "7",
		VerifiedWorkspaceId: "workspace", VerifiedComputerGeneration: "7", Access: "write", ProjectBoundCreateStatus: true,
	}
	grant := peer.TaskGrant{Generation: 7, ExpiresAt: granted.Add(2 * time.Hour), Workspaces: []peer.TaskGrantWorkspace{
		{WorkspaceID: "workspace", Root: "/writer", Access: "write", GitCommonDirectory: "/project/.git", HistoryApproved: true},
	}}
	return source, grant
}

func TestJoinMapsTheWireSourceAndCopiesTheReadPair(t *testing.T) {
	source, grant := publicationFixture()
	read := wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}
	got, exact, err := Join(context.Background(), &source, &read, "profile", grant)
	if err != nil || got == nil || exact == nil || *exact != (peer.TaskPublicationRead{ThreadID: "thread", TurnID: "turn"}) {
		t.Fatal(got, exact, err)
	}
	b := got.Binding
	if b.Provider != task.Codex || b.ProfileID != "profile" || b.ProjectID != "project" || b.WorkspaceID != "workspace" ||
		b.Project != (task.Root{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/project/.git"}) ||
		b.Writer != (task.Root{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/project/.git"}) ||
		b.ModelAlias != "alias" || b.Model != "model" || b.Effort != "high" || b.ConfigDigest != source.ConfigDigest ||
		got.ExecutablePath != source.ExecutablePath || got.ExecutableSHA256 != source.ExecutableSha256 ||
		got.SocketPath != source.SocketPath || got.ExpectedCodexHome != source.ExpectedCodexHome || got.Protocol != source.Protocol ||
		got.SchemaSHA256 != source.HandoffSchemaSha256 || got.Sandbox != source.Sandbox || got.ApprovalPolicy != source.ApprovalPolicy ||
		got.ExpiresAt.Sub(got.GrantedAt) != time.Hour || got.HostGeneration != 3 || got.ComputerGeneration != 7 ||
		got.VerifiedWorkspaceID != "workspace" || got.Access != "write" || got.Followup == nil ||
		*got.Followup != (peer.TaskPublicationFollowup{Kind: source.Followup.Kind, Protocol: source.Followup.Protocol, BaseSchemaSHA256: source.Followup.BaseSchemaSha256, SchemaSHA256: source.Followup.SchemaSha256}) {
		t.Fatalf("joined %+v", got)
	}
	source.Effort, source.Followup = nil, nil
	got, exact, err = Join(context.Background(), &source, nil, "profile", grant)
	if err != nil || exact != nil || got.Binding.Effort != "" || got.Followup != nil {
		t.Fatal("absent values were invented", got, exact, err)
	}
	got, exact, err = Join(context.Background(), nil, nil, "profile", grant)
	if err != nil || got != nil || exact != nil {
		t.Fatal("absent metadata was joined", got, exact, err)
	}
}

func TestJoinRefusesInvalidWireAndUnjoinedRead(t *testing.T) {
	source, grant := publicationFixture()
	read := wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}
	// The offset spelling passes the join's own parse; only the wire refuses it.
	offset := source
	offset.GrantedAt = "2030-01-02T04:04:05+01:00"
	unnamed := source
	unnamed.ProjectId = ""
	crossed := grant
	crossed.Generation = 8
	for name, call := range map[string]func() (*peer.TaskPublication, *peer.TaskPublicationRead, error){
		"offset instant": func() (*peer.TaskPublication, *peer.TaskPublicationRead, error) {
			return Join(context.Background(), &offset, nil, "profile", grant)
		},
		"invalid id": func() (*peer.TaskPublication, *peer.TaskPublicationRead, error) {
			return Join(context.Background(), &unnamed, nil, "profile", grant)
		},
		"owner refusal": func() (*peer.TaskPublication, *peer.TaskPublicationRead, error) {
			return Join(context.Background(), &source, &read, "profile", crossed)
		},
		"read without source": func() (*peer.TaskPublication, *peer.TaskPublicationRead, error) {
			return Join(context.Background(), nil, &read, "profile", grant)
		},
	} {
		if got, exact, err := call(); !errors.Is(err, task.ErrUnavailable) || got != nil || exact != nil {
			t.Fatal(name, got, exact, err)
		}
	}
}

func TestJoinedDerivesThenJoinsForItsProfile(t *testing.T) {
	ctx := context.Background()
	_, grant := publicationFixture()
	absent := resolverFunc(func(context.Context, sourcect.Request) (*sourcect.Response, error) {
		return &sourcect.Response{Status: "absent"}, nil
	})
	join := Joined(absent, "profile")
	for name, facts := range map[string]*wire.TaskCurrentSourceFacts{"computer-only": nil, "absent": {Snapshot: "{}", NowMillis: "0"}} {
		if got, read, err := join(ctx, facts, grant); err != nil || got != nil || read != nil {
			t.Fatal(name, got, read, err)
		}
	}
	// A refused derivation is never joined as an absent source.
	if got, read, err := join(ctx, &wire.TaskCurrentSourceFacts{Snapshot: "{}", NowMillis: "-0"}, grant); err != task.ErrUnavailable || got != nil || read != nil {
		t.Fatal("refused facts were joined", got, read, err)
	}
	// The resolver's answer is joined under this grant and for this profile.
	source, _ := publicationFixture()
	raw, err := json.Marshal(map[string]any{"status": "available", "source": source, "read": map[string]string{"threadId": "thread", "turnId": "turn"}})
	if err != nil {
		t.Fatal(err)
	}
	var answer sourcect.Response
	if err := json.Unmarshal(raw, &answer); err != nil {
		t.Fatal(err)
	}
	available := resolverFunc(func(context.Context, sourcect.Request) (*sourcect.Response, error) { return &answer, nil })
	got, read, err := Joined(available, "profile")(ctx, &wire.TaskCurrentSourceFacts{Snapshot: "{}", NowMillis: "0"}, grant)
	if err != nil || got == nil || got.Binding.ProfileID != "profile" || read == nil || *read != (peer.TaskPublicationRead{ThreadID: "thread", TurnID: "turn"}) {
		t.Fatal(got, read, err)
	}
	grant.Generation = 8
	if got, read, err := Joined(available, "profile")(ctx, &wire.TaskCurrentSourceFacts{Snapshot: "{}", NowMillis: "0"}, grant); err != task.ErrUnavailable || got != nil || read != nil {
		t.Fatal("crossed grant joined", got, read, err)
	}
}

// The controls are measured and saved nowhere. One that was not measured over the
// published schema of this executable proves nothing, and costs the publication
// nothing.
func TestJoinKeepsOnlyControlsMeasuredOverThePublishedSchema(t *testing.T) {
	proof := func(kind string) *wire.TaskSourceControl {
		return &wire.TaskSourceControl{Kind: kind, Protocol: "codex-app-server/v2", BaseSchemaSha256: strings.Repeat("b", 64), SchemaSha256: strings.Repeat("9", 64)}
	}
	message, interrupt := "codex-message-schema/v1", "codex-interrupt-schema/v1"
	for name, tc := range map[string]struct {
		change             func(*wire.TaskSourceControls)
		message, interrupt bool
		lacks              bool
	}{
		"both":               {change: func(*wire.TaskSourceControls) {}, message: true, interrupt: true},
		"message only":       {change: func(c *wire.TaskSourceControls) { c.Interrupt = nil }, message: true},
		"another executable": {change: func(c *wire.TaskSourceControls) { c.ExecutableSha256 = strings.Repeat("0", 64) }},
		"another schema":     {change: func(c *wire.TaskSourceControls) { c.Message.BaseSchemaSha256 = strings.Repeat("0", 64) }, interrupt: true},
		"the schema itself":  {change: func(c *wire.TaskSourceControls) { c.Interrupt.SchemaSha256 = strings.Repeat("b", 64) }, message: true},
		"in the wrong place": {change: func(c *wire.TaskSourceControls) { c.Message, c.Interrupt = proof(interrupt), proof(message) }},
		// Only a Codex that was read and has no proof lacks it: a witness that did
		// not come, or that covers nothing, says nothing.
		"read and lacking": {change: func(c *wire.TaskSourceControls) { c.Message, c.MessageLacking = nil, new(true) }, interrupt: true, lacks: true},
		"not read":         {change: func(c *wire.TaskSourceControls) { c.Message = nil }, interrupt: true},
		"another's lacking": {change: func(c *wire.TaskSourceControls) {
			c.ExecutableSha256, c.Message, c.MessageLacking = strings.Repeat("0", 64), nil, new(true)
		}},
	} {
		source, grant := publicationFixture()
		source.Controls = &wire.TaskSourceControls{ExecutableSha256: source.ExecutableSha256, Message: proof(message), Interrupt: proof(interrupt)}
		tc.change(source.Controls)
		got, _, err := Join(context.Background(), &source, nil, "profile", grant)
		if err != nil || got == nil || got.Followup == nil || (got.Message != nil) != tc.message || (got.Interrupt != nil) != tc.interrupt {
			t.Fatal(name, got, err)
		}
		if got.Measured != tc.lacks {
			t.Fatal(name, "measured", got.Measured)
		}
		if tc.message && *got.Message != (peer.TaskPublicationControl{Kind: message, Protocol: "codex-app-server/v2", BaseSchemaSHA256: strings.Repeat("b", 64), SchemaSHA256: strings.Repeat("9", 64)}) {
			t.Fatal(name, *got.Message)
		}
	}
}

// The publication request has no field a caller could name a Task selection in.
func TestTaskCurrentSourcePublicationRequestRejectsLegacySelection(t *testing.T) {
	for _, field := range []string{"taskCodex", "taskCodexRead"} {
		body := map[string]any{"fence": "1", "expectedStoreRevision": "1", "settingsRevision": "1",
			"approval": map[string]any{}, "taskCurrentSettings": map[string]any{"snapshot": "{}", "nowMillis": "0"}}
		raw, _ := json.Marshal(body)
		if err := wire.Validate("ComputerAuthorityPublishRequest", raw); err != nil {
			t.Fatal("the request without it is refused", field, err)
		}
		body[field] = map[string]any{}
		raw, _ = json.Marshal(body)
		if wire.Validate("ComputerAuthorityPublishRequest", raw) == nil {
			t.Fatal("legacy positive source field admitted", field)
		}
	}
}
