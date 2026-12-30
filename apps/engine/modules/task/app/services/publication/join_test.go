package publication

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

var granted = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

func query() JoinQuery {
	writer := task.Root{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/project/.git"}
	return JoinQuery{ProfileID: "profile",
		Source: &publication.Source{
			ProjectID: "project", WorkspaceID: "workspace",
			Project: task.Root{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/project/.git"}, Writer: writer,
			ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: "config",
			ExecutablePath: "/bin/codex", ExecutableSHA256: "executable-sha", SocketPath: "/run/socket", ExpectedCodexHome: "/home/codex",
			Protocol: "codex-app-server/v2", BaseSchemaSHA256: "base", HandoffSchemaSHA256: "handoff",
			Sandbox: "workspace-write", ApprovalPolicy: "on-request",
			GrantedAt: granted.Format(time.RFC3339Nano), ExpiresAt: granted.Add(time.Hour).Format(time.RFC3339Nano),
			HostGeneration: "3", ComputerGeneration: "7", GrantHostGeneration: "3", GrantComputerGeneration: "7",
			VerifiedWorkspaceID: "workspace", VerifiedComputerGeneration: "7", Access: "write", ProjectBoundCreateStatus: true,
			Followup: &publication.Followup{Kind: "kind", Protocol: "codex-app-server/v2", BaseSchemaSHA256: "handoff", SchemaSHA256: "followup"},
		},
		Read: &publication.Read{ThreadID: "thread", TurnID: "turn"},
		Grant: publication.Grant{Generation: 7, ExpiresAt: granted.Add(2 * time.Hour), Workspaces: []publication.GrantWorkspace{
			{WorkspaceID: "workspace", Root: "/writer", Access: "write", GitCommonDirectory: "/project/.git", HistoryApproved: true},
		}},
	}
}

func TestJoinReturnsOwnedExactValues(t *testing.T) {
	in := query()
	out, err := New(nil).Join(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	want := &publication.Publication{
		Binding: task.Binding{Provider: task.Codex, ProfileID: "profile", ProjectID: "project", WorkspaceID: "workspace",
			Project: in.Source.Project, Writer: in.Source.Writer, ModelAlias: "alias", Model: "model", Effort: "high", ConfigDigest: "config"},
		ExecutablePath: "/bin/codex", ExecutableSHA256: "executable-sha", SocketPath: "/run/socket", ExpectedCodexHome: "/home/codex",
		Protocol: "codex-app-server/v2", SchemaSHA256: "handoff", Sandbox: "workspace-write", ApprovalPolicy: "on-request",
		GrantedAt: granted, ExpiresAt: granted.Add(time.Hour),
		HostGeneration: 3, ComputerGeneration: 7, GrantHostGeneration: 3, GrantComputerGeneration: 7,
		VerifiedComputerGeneration: 7, VerifiedWorkspaceID: "workspace", Access: "write",
		Followup: &publication.Followup{Kind: "kind", Protocol: "codex-app-server/v2", BaseSchemaSHA256: "handoff", SchemaSHA256: "followup"},
	}
	if !reflect.DeepEqual(out.Selection, want) || *out.Read != (publication.Read{ThreadID: "thread", TurnID: "turn"}) {
		t.Fatalf("joined %+v %+v", out.Selection, out.Read)
	}
	in.Source.Followup.SchemaSHA256, in.Read.TurnID = "changed", "changed"
	if out.Selection.Followup.SchemaSHA256 != "followup" || out.Read.TurnID != "turn" {
		t.Fatal("result aliases the query")
	}
}

func TestJoinWithoutTaskMetadataIsEmpty(t *testing.T) {
	out, err := New(nil).Join(context.Background(), JoinQuery{})
	if err != nil || out == nil || out.Selection != nil || out.Read != nil {
		t.Fatal(out, err)
	}
}

func TestJoinRefusesEachBrokenFact(t *testing.T) {
	instant := func(d time.Duration) string { return granted.Add(d).Format(time.RFC3339Nano) }
	cases := map[string]func(*JoinQuery){
		"unbound create status":  func(q *JoinQuery) { q.Source.ProjectBoundCreateStatus = false },
		"base is handoff schema": func(q *JoinQuery) { q.Source.BaseSchemaSHA256 = "handoff" },
		"zero generation":        func(q *JoinQuery) { q.Source.HostGeneration, q.Source.GrantHostGeneration = "0", "0" },
		"unsafe generation": func(q *JoinQuery) {
			q.Source.HostGeneration, q.Source.GrantHostGeneration = "9007199254740992", "9007199254740992"
		},
		"text generation":        func(q *JoinQuery) { q.Source.HostGeneration, q.Source.GrantHostGeneration = "x", "x" },
		"crossed host grant":     func(q *JoinQuery) { q.Source.GrantHostGeneration = "4" },
		"crossed computer grant": func(q *JoinQuery) { q.Source.GrantComputerGeneration = "8" },
		"crossed verified":       func(q *JoinQuery) { q.Source.VerifiedComputerGeneration = "8" },
		"crossed approval":       func(q *JoinQuery) { q.Grant.Generation = 8 },
		"unverified workspace":   func(q *JoinQuery) { q.Source.VerifiedWorkspaceID = "other" },
		"crossed git directory":  func(q *JoinQuery) { q.Source.Project.GitCommonDirectory = "/other/.git" },
		"relative project":       func(q *JoinQuery) { q.Source.Project.Path = "project" },
		"root executable":        func(q *JoinQuery) { q.Source.ExecutablePath = "/" },
		"parent socket segment":  func(q *JoinQuery) { q.Source.SocketPath = "/a/../socket" },
		"dot socket segment":     func(q *JoinQuery) { q.Source.SocketPath = "/a/./socket" },
		"trailing home":          func(q *JoinQuery) { q.Source.ExpectedCodexHome = "/home/" },
		"doubled home segment":   func(q *JoinQuery) { q.Source.ExpectedCodexHome = "/a//home" },
		"nul socket":             func(q *JoinQuery) { q.Source.SocketPath = "/a\x00b" },
		"long socket":            func(q *JoinQuery) { q.Source.SocketPath = "/" + strings.Repeat("a", 4096) },
		"empty writer path":      func(q *JoinQuery) { q.Source.Writer.Path = "" },
		"unparsed grant":         func(q *JoinQuery) { q.Source.GrantedAt = "yesterday" },
		"unparsed expiry":        func(q *JoinQuery) { q.Source.ExpiresAt = "tomorrow" },
		"sub-millisecond grant":  func(q *JoinQuery) { q.Source.GrantedAt = instant(time.Microsecond) },
		"sub-millisecond expiry": func(q *JoinQuery) { q.Source.ExpiresAt = instant(time.Hour + time.Microsecond) },
		"expiry at grant":        func(q *JoinQuery) { q.Source.ExpiresAt = q.Source.GrantedAt },
		"grant beyond twelve hours": func(q *JoinQuery) {
			q.Source.ExpiresAt, q.Grant.ExpiresAt = instant(12*time.Hour+time.Millisecond), granted.Add(24*time.Hour)
		},
		"expiry beyond approval": func(q *JoinQuery) { q.Grant.ExpiresAt = granted.Add(time.Minute) },
		"unapproved workspace":   func(q *JoinQuery) { q.Grant.Workspaces[0].WorkspaceID = "other" },
		"second workspace match": func(q *JoinQuery) { q.Grant.Workspaces = append(q.Grant.Workspaces, q.Grant.Workspaces[0]) },
		"other writer root":      func(q *JoinQuery) { q.Grant.Workspaces[0].Root = "/other" },
		"long writer device":     func(q *JoinQuery) { q.Source.Writer.Device = strings.Repeat("1", 21) },
		"long writer inode":      func(q *JoinQuery) { q.Source.Writer.Inode = strings.Repeat("1", 21) },
		"no git metadata":        func(q *JoinQuery) { q.Grant.Workspaces[0].GitCommonDirectory = "" },
		"other git metadata":     func(q *JoinQuery) { q.Grant.Workspaces[0].GitCommonDirectory = "/other/.git" },
		"no history approval":    func(q *JoinQuery) { q.Grant.Workspaces[0].HistoryApproved = false },
		"other access":           func(q *JoinQuery) { q.Grant.Workspaces[0].Access = "read" },
		"write sandbox without write access": func(q *JoinQuery) {
			q.Source.Access, q.Grant.Workspaces[0].Access = "read", "read"
		},
		"excluded path":       func(q *JoinQuery) { q.Grant.Excluded = []string{"other", "workspace"} },
		"followup protocol":   func(q *JoinQuery) { q.Source.Followup.Protocol = "other" },
		"followup base":       func(q *JoinQuery) { q.Source.Followup.BaseSchemaSHA256 = "other" },
		"followup is handoff": func(q *JoinQuery) { q.Source.Followup.SchemaSHA256 = "handoff" },
		"followup is base":    func(q *JoinQuery) { q.Source.Followup.SchemaSHA256 = "base" },
		"read without source": func(q *JoinQuery) { q.Source = nil },
		"empty thread":        func(q *JoinQuery) { q.Read.ThreadID = "" },
		"empty turn":          func(q *JoinQuery) { q.Read.TurnID = "" },
		"long thread":         func(q *JoinQuery) { q.Read.ThreadID = strings.Repeat("a", 121) },
		"spaced turn":         func(q *JoinQuery) { q.Read.TurnID = "turn " },
		"separated thread":    func(q *JoinQuery) { q.Read.ThreadID = "thread/other" },
		"wide thread":         func(q *JoinQuery) { q.Read.ThreadID = "é" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			q := query()
			change(&q)
			if out, err := New(nil).Join(context.Background(), q); !errors.Is(err, task.ErrUnavailable) || out != nil {
				t.Fatal("broken fact joined", out, err)
			}
		})
	}
}

func TestJoinAcceptsItsBoundaries(t *testing.T) {
	q := query()
	q.Source.ExpiresAt = granted.Add(12 * time.Hour).Format(time.RFC3339Nano)
	q.Source.GrantedAt = granted.In(time.FixedZone("", 3600)).Format(time.RFC3339Nano)
	q.Grant.ExpiresAt = granted.Add(12 * time.Hour)
	q.Source.HostGeneration, q.Source.GrantHostGeneration = "9007199254740991", "9007199254740991"
	q.Source.Writer.Device, q.Source.Writer.Inode = strings.Repeat("9", 20), strings.Repeat("8", 20)
	q.Source.Access, q.Source.Sandbox, q.Grant.Workspaces[0].Access = "read", "read-only", "read"
	q.Source.Followup = nil
	q.Grant.Workspaces = append(q.Grant.Workspaces, publication.GrantWorkspace{WorkspaceID: "other"})
	q.Grant.Excluded = []string{"other"}
	q.Read = &publication.Read{ThreadID: strings.Repeat("A", 120), TurnID: "AZaz09_-"}
	out, err := New(nil).Join(context.Background(), q)
	if err != nil || out.Selection.Followup != nil || out.Selection.GrantedAt != granted || out.Selection.Access != "read" || *out.Read != *q.Read {
		t.Fatal("boundary query refused", out, err)
	}
}

func TestJoinKeepsReadsWithoutGrantingBroadCommands(t *testing.T) {
	for _, full := range []bool{false, true} {
		for _, excluded := range [][]string{nil, {"other"}} {
			q := query()
			q.Grant.FullShell, q.Grant.Excluded = full, excluded
			out, err := New(nil).Join(context.Background(), q)
			if err != nil || out.Read == nil || out.Selection.FullShell != (full && len(excluded) == 0) {
				t.Fatal(full, excluded, out, err)
			}
		}
	}
}
