package source

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	sourcesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type decoderFunc func([]byte) (clientport.TaskCurrentSettingsFacts, error)

func (f decoderFunc) Decode(b []byte) (clientport.TaskCurrentSettingsFacts, error) { return f(b) }

type modelFunc func(context.Context, []byte) (capabilityport.TaskSourceModelResolution, error)

func (f modelFunc) ResolveTaskSourceModel(c context.Context, b []byte) (capabilityport.TaskSourceModelResolution, error) {
	return f(c, b)
}
func sentinelService(d decoderFunc) sources {
	return sourcesvc.New(d, modelFunc(func(context.Context, []byte) (capabilityport.TaskSourceModelResolution, error) {
		panic("sentinel must not resolve policy")
	}))
}
func checkFailure(t *testing.T, out *Response, err error, want error) {
	t.Helper()
	if out != nil || !errors.Is(err, want) {
		t.Fatalf("response=%+v error=%v want=%v", out, err, want)
	}
}

func TestBoundaryErrorsAndAbsentShape(t *testing.T) {
	ctx := context.Background()
	req := Request{
		Settings:  []byte(`{"status":"settings-invalid"}`),
		NowMillis: 1,
	}
	d := decoderFunc(func(b []byte) (clientport.TaskCurrentSettingsFacts, error) {
		b[0] = '!'
		return clientport.TaskCurrentSettingsFacts{Status: "settings-invalid"}, nil
	})
	c := New(sentinelService(d))
	out, err := c.Resolve(ctx, req)
	if err != nil || out == nil || out.Status != sourcesvc.Absent || out.Source != nil {
		t.Fatalf("%+v %v", out, err)
	}
	if req.Settings[0] != '{' {
		t.Fatal("contract retained caller bytes")
	}
	b, _ := json.Marshal(out)
	if string(b) != `{"status":"absent"}` {
		t.Fatalf("absent shape %s", b)
	}
	var nilContract *Server
	out, err = nilContract.Resolve(ctx, req)
	checkFailure(t, out, err, ErrUnavailable)
	out, err = New(nil).Resolve(ctx, req)
	checkFailure(t, out, err, ErrUnavailable)
	out, err = c.Resolve(nil, req)
	checkFailure(t, out, err, ErrUnavailable)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	out, err = c.Resolve(canceled, req)
	checkFailure(t, out, err, ErrUnavailable)
	out, err = c.Resolve(ctx, Request{Settings: []byte(strings.Repeat(" ", sourcesvc.MaxSnapshotBytes+1))})
	checkFailure(t, out, err, ErrInvalid)
	out, err = c.Resolve(ctx, Request{
		Settings:  req.Settings,
		NowMillis: 9007199254740992,
	})
	checkFailure(t, out, err, ErrInvalid)
	broken := New(sentinelService(decoderFunc(func([]byte) (clientport.TaskCurrentSettingsFacts, error) {
		return clientport.TaskCurrentSettingsFacts{}, errors.New("invalid")
	})))
	out, err = broken.Resolve(ctx, req)
	checkFailure(t, out, err, ErrInvalid)
}

func TestExplicitMapperCopiesEveryFieldAndOptionalPointers(t *testing.T) {
	effort := "high"
	in := &source.CodexSource{
		ProjectID:   "project",
		WorkspaceID: "workspace",
		Project: task.Root{
			Path:               "/project",
			Device:             "1",
			Inode:              "2",
			GitCommonDirectory: "/git",
		},
		Writer: task.Root{
			Path:               "/writer",
			Device:             "3",
			Inode:              "4",
			GitCommonDirectory: "/git-writer",
		},
		ModelAlias:          "alias",
		Model:               "model",
		Effort:              &effort,
		ConfigDigest:        "config",
		ExecutablePath:      "/exe",
		ExecutableSHA256:    "exe-sha",
		Protocol:            "protocol",
		BaseSchemaSHA256:    "base",
		HandoffSchemaSHA256: "handoff",
		Followup: &publication.Control{
			Kind:             "kind",
			Protocol:         "follow-protocol",
			BaseSchemaSHA256: "follow-base",
			SchemaSHA256:     "follow-sha",
		},
		SocketPath:                 "/socket",
		ExpectedCodexHome:          "/home",
		Sandbox:                    "sandbox",
		ApprovalPolicy:             "approval",
		GrantedAt:                  "granted",
		ExpiresAt:                  "expires",
		HostGeneration:             "1",
		ComputerGeneration:         "2",
		GrantHostGeneration:        "3",
		GrantComputerGeneration:    "4",
		VerifiedWorkspaceID:        "verified",
		VerifiedComputerGeneration: "5",
		Access:                     "access",
		ProjectBoundCreateStatus:   true,
	}
	out := mapSource(in)
	want, _ := json.Marshal(out)
	// The published names match the source fields but for letter case, which
	// decoding ignores, so every field has to arrive in its own place.
	var arrived source.CodexSource
	if err := json.Unmarshal(want, &arrived); err != nil || !reflect.DeepEqual(&arrived, in) {
		t.Fatalf("mapper omitted/changed fields\n%+v\n%s", in, want)
	}
	effort = "changed"
	in.Project.Path = "/changed"
	in.Followup.SchemaSHA256 = "changed"
	got, _ := json.Marshal(out)
	if string(got) != string(want) {
		t.Fatal("mutable mapper alias")
	}
	in.Effort = nil
	in.Followup = nil
	out = mapSource(in)
	got, _ = json.Marshal(out)
	if strings.Contains(string(got), `"effort"`) || strings.Contains(string(got), `"followup"`) {
		t.Fatal("invented optional fields")
	}
}

func TestContractRefusesTypedNilService(t *testing.T) {
	missing := sourcesvc.New(nil, nil)
	missing = nil
	out, err := New(missing).Resolve(context.Background(), Request{
		Settings:  []byte(`{"status":"settings-invalid"}`),
		NowMillis: 1,
	})
	checkFailure(t, out, err, ErrUnavailable)
}

type resolved sourcesvc.ResolveSourceResult

func (r resolved) ResolveSource(context.Context, sourcesvc.ResolveSourceQuery) (*sourcesvc.ResolveSourceResult, error) {
	out := sourcesvc.ResolveSourceResult(r)
	return &out, nil
}
func answered(t *testing.T, value sourcesvc.ResolveSourceResult) *Response {
	t.Helper()
	out, err := New(resolved(value)).Resolve(context.Background(), Request{})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The saved-source answer: every name and order, the omitted effort and
// follow-up, and the omitted source of an absent answer.
func TestResponseGoldenBytes(t *testing.T) {
	effort := "high"
	root := task.Root{
		Path:               "/fixture/a<b>&c\u2028ж",
		Device:             "1",
		Inode:              "18446744073709551615",
		GitCommonDirectory: "/fixture/git",
	}
	full := source.CodexSource{
		ProjectID:           "project",
		WorkspaceID:         "writer",
		Project:             root,
		Writer:              root,
		ModelAlias:          "alias",
		Model:               "model",
		Effort:              &effort,
		ConfigDigest:        "config",
		ExecutablePath:      "/fixture/bin",
		ExecutableSHA256:    "executable",
		Protocol:            "protocol",
		BaseSchemaSHA256:    "base",
		HandoffSchemaSHA256: "handoff",
		Followup: &publication.Control{
			Kind:             "kind",
			Protocol:         "follow",
			BaseSchemaSHA256: "follow-base",
			SchemaSHA256:     "schema",
		},
		SocketPath:                 "/fixture/socket",
		ExpectedCodexHome:          "/fixture/home",
		Sandbox:                    "workspace-write",
		ApprovalPolicy:             "on-request",
		GrantedAt:                  "2026-10-04T09:50:00.000Z",
		ExpiresAt:                  "2026-10-05T09:50:00.000Z",
		HostGeneration:             "9007199254740993",
		ComputerGeneration:         "11",
		GrantHostGeneration:        "7",
		GrantComputerGeneration:    "11",
		VerifiedWorkspaceID:        "writer",
		VerifiedComputerGeneration: "11",
		Access:                     "write",
		ProjectBoundCreateStatus:   true,
	}
	short := full
	short.Effort, short.Followup, short.ProjectBoundCreateStatus = nil, nil, false
	for _, tc := range []struct {
		name  string
		value sourcesvc.ResolveSourceResult
		want  string
	}{
		{"SourceFull", sourcesvc.ResolveSourceResult{
			Status: sourcesvc.Available,
			Source: &full,
		}, `{"status":"available","source":{"projectId":"project","workspaceId":"writer","project":{"path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","device":"1","inode":"18446744073709551615","gitCommonDirectory":"/fixture/git"},"writer":{"path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","device":"1","inode":"18446744073709551615","gitCommonDirectory":"/fixture/git"},"modelAlias":"alias","model":"model","effort":"high","configDigest":"config","executablePath":"/fixture/bin","executableSha256":"executable","protocol":"protocol","baseSchemaSha256":"base","handoffSchemaSha256":"handoff","followup":{"kind":"kind","protocol":"follow","baseSchemaSha256":"follow-base","schemaSha256":"schema"},"socketPath":"/fixture/socket","expectedCodexHome":"/fixture/home","sandbox":"workspace-write","approvalPolicy":"on-request","grantedAt":"2026-10-04T09:50:00.000Z","expiresAt":"2026-10-05T09:50:00.000Z","hostGeneration":"9007199254740993","computerGeneration":"11","grantHostGeneration":"7","grantComputerGeneration":"11","verifiedWorkspaceId":"writer","verifiedComputerGeneration":"11","access":"write","projectBoundCreateStatus":true}}`},
		{"SourceShort", sourcesvc.ResolveSourceResult{
			Status: sourcesvc.Available,
			Source: &short,
		}, `{"status":"available","source":{"projectId":"project","workspaceId":"writer","project":{"path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","device":"1","inode":"18446744073709551615","gitCommonDirectory":"/fixture/git"},"writer":{"path":"/fixture/a\u003cb\u003e\u0026c\u2028ж","device":"1","inode":"18446744073709551615","gitCommonDirectory":"/fixture/git"},"modelAlias":"alias","model":"model","configDigest":"config","executablePath":"/fixture/bin","executableSha256":"executable","protocol":"protocol","baseSchemaSha256":"base","handoffSchemaSha256":"handoff","socketPath":"/fixture/socket","expectedCodexHome":"/fixture/home","sandbox":"workspace-write","approvalPolicy":"on-request","grantedAt":"2026-10-04T09:50:00.000Z","expiresAt":"2026-10-05T09:50:00.000Z","hostGeneration":"9007199254740993","computerGeneration":"11","grantHostGeneration":"7","grantComputerGeneration":"11","verifiedWorkspaceId":"writer","verifiedComputerGeneration":"11","access":"write","projectBoundCreateStatus":false}}`},
		{"SourceAbsent", sourcesvc.ResolveSourceResult{Status: sourcesvc.Absent}, `{"status":"absent"}`},
	} {
		got, err := json.Marshal(answered(t, tc.value))
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		var read Response
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(&read, answered(t, tc.value)) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}
