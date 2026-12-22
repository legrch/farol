package source_test

import (
	"encoding/json"
	"reflect"
	"testing"

	app "github.com/legrch/farol/modules/task/app/services/source"
)

// The saved-source answer: every name and order, the omitted effort and
// follow-up, and the omitted source and read of an absent answer.
func TestResolveResultGoldenBytes(t *testing.T) {
	effort := "high"
	root := app.Root{Path: "/fixture/a<b>&c\u2028ж", Device: "1", Inode: "18446744073709551615", GitCommonDirectory: "/fixture/git"}
	full := app.CodexSource{ProjectID: "project", WorkspaceID: "writer", Project: root, Writer: root, ModelAlias: "alias", Model: "model", Effort: &effort, ConfigDigest: "config", ExecutablePath: "/fixture/bin", ExecutableSHA256: "executable", Protocol: "protocol", BaseSchemaSHA256: "base", HandoffSchemaSHA256: "handoff", Followup: &app.Followup{Kind: "kind", Protocol: "follow", BaseSchemaSHA256: "follow-base", SchemaSHA256: "schema"}, SocketPath: "/fixture/socket", ExpectedCodexHome: "/fixture/home", Sandbox: "workspace-write", ApprovalPolicy: "on-request", GrantedAt: "2026-10-04T09:50:00.000Z", ExpiresAt: "2026-10-05T09:50:00.000Z", HostGeneration: "9007199254740993", ComputerGeneration: "11", GrantHostGeneration: "7", GrantComputerGeneration: "11", VerifiedWorkspaceID: "writer", VerifiedComputerGeneration: "11", Access: "write", ProjectBoundCreateStatus: true}
	short := full
	short.Effort, short.Followup, short.ProjectBoundCreateStatus = nil, nil, false
	for _, tc := range []struct {
		name  string
		value app.ResolveResult
		want  string
	}{
		{"SourceFull", app.ResolveResult{Status: app.Available, Source: &full, Read: &app.ReadReference{ThreadID: "thread", TurnID: "turn"}}, `{"status":"available","source":{"projectId":"project","workspaceId":"writer","project":{"path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","device":"1","inode":"18446744073709551615","gitCommonDirectory":"/fixture/git"},"writer":{"path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","device":"1","inode":"18446744073709551615","gitCommonDirectory":"/fixture/git"},"modelAlias":"alias","model":"model","effort":"high","configDigest":"config","executablePath":"/fixture/bin","executableSha256":"executable","protocol":"protocol","baseSchemaSha256":"base","handoffSchemaSha256":"handoff","followup":{"kind":"kind","protocol":"follow","baseSchemaSha256":"follow-base","schemaSha256":"schema"},"socketPath":"/fixture/socket","expectedCodexHome":"/fixture/home","sandbox":"workspace-write","approvalPolicy":"on-request","grantedAt":"2026-10-04T09:50:00.000Z","expiresAt":"2026-10-05T09:50:00.000Z","hostGeneration":"9007199254740993","computerGeneration":"11","grantHostGeneration":"7","grantComputerGeneration":"11","verifiedWorkspaceId":"writer","verifiedComputerGeneration":"11","access":"write","projectBoundCreateStatus":true},"read":{"threadId":"thread","turnId":"turn"}}`},
		{"SourceShort", app.ResolveResult{Status: app.Available, Source: &short}, `{"status":"available","source":{"projectId":"project","workspaceId":"writer","project":{"path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","device":"1","inode":"18446744073709551615","gitCommonDirectory":"/fixture/git"},"writer":{"path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","device":"1","inode":"18446744073709551615","gitCommonDirectory":"/fixture/git"},"modelAlias":"alias","model":"model","configDigest":"config","executablePath":"/fixture/bin","executableSha256":"executable","protocol":"protocol","baseSchemaSha256":"base","handoffSchemaSha256":"handoff","socketPath":"/fixture/socket","expectedCodexHome":"/fixture/home","sandbox":"workspace-write","approvalPolicy":"on-request","grantedAt":"2026-10-04T09:50:00.000Z","expiresAt":"2026-10-05T09:50:00.000Z","hostGeneration":"9007199254740993","computerGeneration":"11","grantHostGeneration":"7","grantComputerGeneration":"11","verifiedWorkspaceId":"writer","verifiedComputerGeneration":"11","access":"write","projectBoundCreateStatus":false}}`},
		{"SourceAbsent", app.ResolveResult{Status: app.Absent}, `{"status":"absent"}`},
	} {
		got, err := json.Marshal(tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("GOLDEN %s %s GOLDEND %v", tc.name, got, err)
		}
		var read app.ResolveResult
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}
