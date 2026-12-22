package container

// Real Go source owner -> existing framed publication -> same Computer/Task
// metadata owner. Persistence and native/provider boundaries remain controlled
// CPU fixtures; this does not qualify an installed host or enable Task lifecycle.
import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/task/app/ports/capability"
	modelapp "github.com/legrch/farol/modules/task/app/services/policy"
	sourcect "github.com/legrch/farol/modules/task/contracts/source"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	"github.com/legrch/farol/modules/task/domain/task"
	modelnative "github.com/legrch/farol/modules/task/infra/policy"
)

const sourceFixtureNow = int64(1791108000000)

func currentSourcePublicationFixture(t *testing.T) (*taskPublicationFixture, *wire.TaskCurrentSourceFacts) {
	t.Helper()
	p := newTaskPublicationFixture(t)
	p.ingress.taskCurrentSource = newTaskCurrentSource()
	p.store.clock.now = time.UnixMilli(sourceFixtureNow)
	// Frozen shared synthetic facts from Task's owning-service fixture. No live
	// settings/profile/process evidence or positive source DTO is supplied here.
	raw, err := os.ReadFile("testdata/task-current-source.json")
	if err != nil {
		t.Fatal(err)
	}
	var facts map[string]any
	if err := json.Unmarshal(raw, &facts); err != nil {
		t.Fatal(err)
	}
	route := facts["nativeHosts"].(map[string]any)["route"].(map[string]any)
	route["observeThreadId"] = "10000000-0000-4000-8000-000000000004"
	route["observeTurnId"] = "turn-exact"
	raw, err = json.Marshal(facts)
	if err != nil {
		t.Fatal(err)
	}
	workspace := facts["computer"].(map[string]any)["workspaces"].([]any)[0].(map[string]any)
	approvedWorkspace := make(map[string]any)
	for _, key := range []string{"workspaceId", "root", "access", "rootIdentity", "gitMetadata", "gitHistoryApproved"} {
		approvedWorkspace[key] = workspace[key]
	}
	workspaces := []any{approvedWorkspace}
	p.approval, err = json.Marshal(map[string]any{
		"ownerId": "owner", "computerId": "computer", "generation": 11,
		"workspaces": workspaces, "excludedPaths": []any{},
		"capabilities": []string{"workspace.list", "workspace.read", "workspace.write"},
		"network":      "none", "commands": "none", "expiresAt": sourceFixtureNow + 2*60*60*1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p, &wire.TaskCurrentSourceFacts{Snapshot: string(raw), NowMillis: strconv.FormatInt(sourceFixtureNow, 10)}
}

func sourcePublicationRequest(t *testing.T, p *taskPublicationFixture, facts *wire.TaskCurrentSourceFacts) wire.ComputerAuthorityPublishRequest {
	t.Helper()
	p.sequence++
	d, err := p.ingress.Deactivate(context.Background(), "source-withdraw-"+strconv.Itoa(p.sequence))
	if err != nil {
		t.Fatal(err)
	}
	return wire.ComputerAuthorityPublishRequest{Fence: d.Fence, ExpectedStoreRevision: d.StoreRevision, SettingsRevision: strconv.Itoa(p.sequence), Approval: p.approval, TaskCurrentSettings: facts}
}

func TestTaskCurrentSourceRealOwnerInOriginalFramedPublication(t *testing.T) {
	p, facts := currentSourcePublicationFixture(t)
	request := sourcePublicationRequest(t, p, facts)
	peer := taskWireTestConnectMethods(t, p.ingress.Methods(), p.f.profile.peer)
	raw, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	receipt := taskWireTestData[wire.ComputerAuthorityPublication](t, peer.call("computer.authority.publish", "source-publish", string(raw)), "ComputerAuthorityPublication")
	if receipt.Fence != request.Fence || receipt.SettingsRevision != request.SettingsRevision || receipt.PublishOperationId != "source-publish" || p.store.updates != 1 {
		t.Fatal("original publication correlation lost", receipt)
	}
	selected, read, err := p.ingress.currentCodexPublication(context.Background(), p.input.HostID, p.input.ScratchRoot)
	if err != nil || read == nil || read.ThreadID != "10000000-0000-4000-8000-000000000004" || read.TurnID != "turn-exact" ||
		selected.Selection.Binding.ModelAlias != "preferred" || selected.Selection.Binding.Model != "fixture-model-v4" || selected.Selection.Binding.Effort != "high" ||
		selected.Selection.Binding.Project.Path != "/fixture/project" || selected.Selection.Binding.Writer.Path != "/fixture/writer" ||
		selected.Selection.Binding.Writer.Device != "18446744073709551615" || selected.Selection.Binding.Writer.Inode != "9007199254740993" ||
		selected.HostGeneration != 7 || selected.ComputerGeneration != 11 || selected.Selection.Binding.ConfigDigest == "" || selected.Followup.Witness.SchemaSHA256 != strings.Repeat("d", 64) {
		t.Fatal("real Task derivation was not joined intact", selected, read, err)
	}
	assertTaskReadMetadataHasNoEffects(t, p)
}

func TestTaskCurrentSourceMalformedOrUnavailableNeverFallsBack(t *testing.T) {
	for _, fault := range []string{"json", "empty", "clock-leading", "clock-negative-zero", "clock-fraction", "clock-unsafe", "clock-too-long", "unavailable", "canceled-after-resolve", "withdrawn-during-resolve", "approval-generation", "approval-root"} {
		t.Run(fault, func(t *testing.T) {
			p, facts := currentSourcePublicationFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch fault {
			case "json":
				facts.Snapshot = "{"
			case "empty":
				facts.Snapshot = ""
			case "clock-leading":
				facts.NowMillis = "01791108000000"
			case "clock-negative-zero":
				facts.NowMillis = "-0"
			case "clock-fraction":
				facts.NowMillis = "1791108000000.0"
			case "clock-unsafe":
				facts.NowMillis = "9007199254740992"
			case "clock-too-long":
				facts.NowMillis = "-90071992547409910"
			case "unavailable":
				p.ingress.taskCurrentSource = nil
			case "canceled-after-resolve", "withdrawn-during-resolve":
				p.ingress.taskCurrentSource = sourceResolverFunc(func(c context.Context, in sourcect.Request) (*sourcect.Response, error) {
					result, err := newTaskCurrentSource().Resolve(c, in)
					if fault == "canceled-after-resolve" {
						cancel()
					} else if _, e := p.ingress.Deactivate(c, "source-reentrant-withdraw"); e != nil {
						t.Fatal(e)
					}
					return result, err
				})
			case "approval-generation", "approval-root":
				var approval map[string]any
				if err := json.Unmarshal(p.approval, &approval); err != nil {
					t.Fatal(err)
				}
				if fault == "approval-generation" {
					approval["generation"] = 12
				} else {
					approval["workspaces"].([]any)[0].(map[string]any)["root"] = "/other/writer"
				}
				p.approval, _ = json.Marshal(approval)
			}
			request := sourcePublicationRequest(t, p, facts)
			claims, revision := p.ingress.claims().Len(), p.store.revision
			result, err := p.ingress.Publish(ctx, "refused-source-publish", request)
			if result != nil || err == nil || p.store.updates != 0 || p.store.revision != revision || p.ingress.known() != nil || p.ingress.rootState().Active() {
				t.Fatal("failed derivation published or changed approval", result, err)
			}
			if fault != "withdrawn-during-resolve" && p.ingress.claims().Len() != claims {
				t.Fatal("failed derivation consumed an effect claim")
			}
			assertTaskReadMetadataHasNoEffects(t, p)
		})
	}
}

type sourceResolverFunc func(context.Context, sourcect.Request) (*sourcect.Response, error)

func (f sourceResolverFunc) Resolve(ctx context.Context, in sourcect.Request) (*sourcect.Response, error) {
	return f(ctx, in)
}

func TestTaskCurrentSourceAbsenceClearsPreviousPair(t *testing.T) {
	for _, absent := range []string{"omitted-computer-only", "settings-invalid", "expired", "missing-policy"} {
		t.Run(absent, func(t *testing.T) {
			p, facts := currentSourcePublicationFixture(t)
			request := sourcePublicationRequest(t, p, facts)
			if _, err := p.ingress.Publish(context.Background(), "initial-source-publish", request); err != nil {
				t.Fatal(err)
			}
			switch absent {
			case "omitted-computer-only":
				facts = nil
			case "settings-invalid":
				facts.Snapshot = `{"status":"settings-invalid"}`
			case "expired":
				facts.NowMillis = "1791111000000"
			case "missing-policy":
				var parsed map[string]any
				_ = json.Unmarshal([]byte(facts.Snapshot), &parsed)
				parsed["tasks"] = nil
				raw, _ := json.Marshal(parsed)
				facts.Snapshot = string(raw)
			}
			request = sourcePublicationRequest(t, p, facts)
			if _, err := p.ingress.Publish(context.Background(), "absent-source-publish", request); err != nil {
				t.Fatal(err)
			}
			if p.ingress.task().Codex != nil || p.ingress.task().Read != nil || p.store.updates != 2 {
				t.Fatal("absence retained an old source or exact read")
			}
			if _, _, err := p.ingress.currentCodexPublication(context.Background(), p.input.HostID, p.input.ScratchRoot); !errors.Is(err, task.ErrUnavailable) {
				t.Fatal("absence invented Task authority", err)
			}
			assertTaskReadMetadataHasNoEffects(t, p)
		})
	}
}

func TestTaskCurrentSourceClosedIngressRejectsPositiveLegacySelection(t *testing.T) {
	for _, field := range []string{"taskCodex", "taskCodexRead"} {
		p, facts := currentSourcePublicationFixture(t)
		request := sourcePublicationRequest(t, p, facts)
		raw, _ := json.Marshal(request)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		body[field] = map[string]any{}
		raw, _ = json.Marshal(body)
		peer := taskWireTestConnectMethods(t, p.ingress.Methods(), p.f.profile.peer)
		response := peer.call("computer.authority.publish", "legacy-source-publish", string(raw))
		if response.Result == nil || response.Result.Status == "ok" || p.store.updates != 0 || p.ingress.known() != nil {
			t.Fatal("legacy positive source route admitted", field, response)
		}
	}
}

// derivedSource is the one call the derivation pins below make.
func derivedSource(ctx context.Context, p *taskPublicationFixture, facts *wire.TaskCurrentSourceFacts) (*wire.TaskCodexSource, *wire.TaskCodexReadSelection, error) {
	return taskpublication.Derive(ctx, p.ingress.taskCurrentSource, facts)
}

func derivedResponse() *sourcect.Response {
	effort := "effort"
	return &sourcect.Response{Status: "available", Source: &sourcect.CodexSource{
		ProjectID: "project-id", WorkspaceID: "workspace-id",
		Project:    sourcect.Root{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/project-git"},
		Writer:     sourcect.Root{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/writer-git"},
		ModelAlias: "alias", Model: "model", Effort: &effort, ConfigDigest: "config",
		ExecutablePath: "/executable", ExecutableSHA256: "executable-sha", Protocol: "protocol",
		BaseSchemaSHA256: "base", HandoffSchemaSHA256: "handoff",
		Followup:   &sourcect.Followup{Kind: "kind", Protocol: "followup-protocol", BaseSchemaSHA256: "followup-base", SchemaSHA256: "followup-schema"},
		SocketPath: "/socket", ExpectedCodexHome: "/home", Sandbox: "sandbox", ApprovalPolicy: "policy",
		GrantedAt: "granted", ExpiresAt: "expires", HostGeneration: "5", ComputerGeneration: "6",
		GrantHostGeneration: "7", GrantComputerGeneration: "8", VerifiedWorkspaceID: "verified", VerifiedComputerGeneration: "9",
		Access: "access", ProjectBoundCreateStatus: true,
	}, Read: &sourcect.ReadReference{ThreadID: "thread", TurnID: "turn"}}
}

func TestTaskCurrentSourceDerivationMapsEveryWireField(t *testing.T) {
	p := newTaskPublicationFixture(t)
	response := derivedResponse()
	var asked sourcect.Request
	p.ingress.taskCurrentSource = sourceResolverFunc(func(_ context.Context, in sourcect.Request) (*sourcect.Response, error) {
		asked = in
		return response, nil
	})
	facts := &wire.TaskCurrentSourceFacts{Snapshot: "snapshot", NowMillis: "-9007199254740991"}
	source, read, err := derivedSource(context.Background(), p, facts)
	if err != nil || string(asked.Settings) != "snapshot" || asked.NowMillis != -9007199254740991 {
		t.Fatal("owner was not asked with the transported facts", asked, err)
	}
	effort := "effort"
	want := &wire.TaskCodexSource{
		ProjectId: "project-id", WorkspaceId: "workspace-id",
		Project:    wire.TaskSourceRoot{Path: "/project", Device: "1", Inode: "2", GitCommonDirectory: "/project-git"},
		Writer:     wire.TaskSourceRoot{Path: "/writer", Device: "3", Inode: "4", GitCommonDirectory: "/writer-git"},
		ModelAlias: "alias", Model: "model", Effort: &effort, ConfigDigest: "config",
		ExecutablePath: "/executable", ExecutableSha256: "executable-sha", Protocol: "protocol",
		BaseSchemaSha256: "base", HandoffSchemaSha256: "handoff",
		Followup:   &wire.TaskSourceFollowup{Kind: "kind", Protocol: "followup-protocol", BaseSchemaSha256: "followup-base", SchemaSha256: "followup-schema"},
		SocketPath: "/socket", ExpectedCodexHome: "/home", Sandbox: "sandbox", ApprovalPolicy: "policy",
		GrantedAt: "granted", ExpiresAt: "expires", HostGeneration: "5", ComputerGeneration: "6",
		GrantHostGeneration: "7", GrantComputerGeneration: "8", VerifiedWorkspaceId: "verified", VerifiedComputerGeneration: "9",
		Access: "access", ProjectBoundCreateStatus: true,
	}
	if !reflect.DeepEqual(source, want) || read == nil || *read != (wire.TaskCodexReadSelection{ThreadId: "thread", TurnId: "turn"}) {
		t.Fatalf("source = %+v read = %+v", source, read)
	}
	*response.Source.Effort, response.Source.Followup.Kind, response.Read.ThreadID = "changed", "changed", "changed"
	if *source.Effort != "effort" || source.Followup.Kind != "kind" || read.ThreadId != "thread" {
		t.Fatal("wire value aliases the owner's response")
	}
	response.Source.Effort, response.Source.Followup, response.Read = nil, nil, nil
	source, read, err = derivedSource(context.Background(), p, facts)
	if err != nil || source.Effort != nil || source.Followup != nil || read != nil {
		t.Fatal("absent optional values were invented", source, read, err)
	}
}

func TestTaskCurrentSourceDerivationRefusesAnIncoherentOwnerAnswer(t *testing.T) {
	answer := func(r *sourcect.Response) sourceResolverFunc {
		return func(context.Context, sourcect.Request) (*sourcect.Response, error) { return r, nil }
	}
	available := derivedResponse()
	cases := map[string]sourceResolverFunc{
		"nil response":   answer(nil),
		"absent source":  answer(&sourcect.Response{Status: "absent", Source: available.Source}),
		"absent read":    answer(&sourcect.Response{Status: "absent", Read: available.Read}),
		"available bare": answer(&sourcect.Response{Status: "available"}),
		"unknown status": answer(&sourcect.Response{Status: "other", Source: available.Source}),
		"owner error": func(context.Context, sourcect.Request) (*sourcect.Response, error) {
			return derivedResponse(), errors.New("owner")
		},
	}
	p := newTaskPublicationFixture(t)
	facts := &wire.TaskCurrentSourceFacts{Snapshot: "{}", NowMillis: "0"}
	for name, resolver := range cases {
		t.Run(name, func(t *testing.T) {
			p.ingress.taskCurrentSource = resolver
			source, read, err := derivedSource(context.Background(), p, facts)
			if !errors.Is(err, task.ErrUnavailable) || source != nil || read != nil {
				t.Fatal("incoherent answer derived metadata", source, read, err)
			}
		})
	}
	p.ingress.taskCurrentSource = answer(&sourcect.Response{Status: "absent"})
	if source, read, err := derivedSource(context.Background(), p, facts); err != nil || source != nil || read != nil {
		t.Fatal("absence was not empty", source, read, err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, ctx := range map[string]context.Context{"nil": nil, "canceled": canceled} {
		if _, _, err := derivedSource(ctx, p, facts); !errors.Is(err, task.ErrUnavailable) {
			t.Fatal(name, "context admitted", err)
		}
	}
	p.ingress.taskCurrentSource = nil
	if source, read, err := derivedSource(canceled, p, nil); err != nil || source != nil || read != nil {
		t.Fatal("omitted facts asked for an owner", err)
	}
}

// lateCancel is live for the first observation only.
type lateCancel struct {
	context.Context
	seen int
}

func (c *lateCancel) Err() error {
	c.seen++
	if c.seen > 1 {
		return context.Canceled
	}
	return nil
}

func TestTaskSourceModelResolverMapsTheCodexSelection(t *testing.T) {
	policy := modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
	resolver := taskpublication.Models(policy)
	config := []byte(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`)
	identity, err := policy.Identity(context.Background(), modelapp.IdentityQuery{Config: config})
	if err != nil {
		t.Fatal(err)
	}
	digest := identity.ConfigSHA256
	got, err := resolver.ResolveTaskSourceModel(context.Background(), config)
	if err != nil || got.Status != "ready" || got.Selection == nil || got.Selection.Harness != "codex" || got.Selection.ModelAlias != "small" ||
		got.Selection.Model != "fixture-model" || got.Selection.ConfigSHA256 != digest || got.Selection.Effort == nil || *got.Selection.Effort != "high" {
		t.Fatal(got, err)
	}
	got, err = resolver.ResolveTaskSourceModel(context.Background(), nil)
	if err != nil || got.Status != "config-missing" || got.Selection != nil {
		t.Fatal(got, err)
	}
	for name, call := range map[string]func() (capability.TaskSourceModelResolution, error){
		"nil context": func() (capability.TaskSourceModelResolution, error) {
			return resolver.ResolveTaskSourceModel(nil, config)
		},
		"late cancel": func() (capability.TaskSourceModelResolution, error) {
			return resolver.ResolveTaskSourceModel(&lateCancel{Context: context.Background()}, config)
		},
		"absent owner": func() (capability.TaskSourceModelResolution, error) {
			return taskpublication.Models(nil).ResolveTaskSourceModel(context.Background(), config)
		},
	} {
		if got, err := call(); !errors.Is(err, task.ErrUnavailable) || got != (capability.TaskSourceModelResolution{}) {
			t.Fatal(name, got, err)
		}
	}
}
