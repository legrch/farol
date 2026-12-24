package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	settings "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	log "github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/evidence"
	"github.com/legrch/farol/transport/desktop"
)

const writer = "1790000000000-00000000-0000-4000-8000-000000000001"

func body(change func(map[string]any)) []byte {
	digest := strings.Repeat("a", 64)
	in := map[string]any{"target": "/chosen/support.json", "generatedAt": "2026-12-23T11:00:00.000Z",
		"build": map[string]any{"schema": 1, "product": "Farol", "version": "0.2.7", "bundleId": "io.github.legrch.farol",
			"updateChannel": "local-preview-only", "builtAt": "2026-12-20T09:00:00.000Z", "sourceCommit": strings.Repeat("b", 40),
			"sourceTreeDigest": digest, "sourceDirty": true, "buildId": digest},
		"runtimeState": "ready", "nativeFilesystem": true, "nativeAgent": false, "liveProvider": true, "node": "24.20.0",
		"electron": "44.4.1", "tasksTotal": 4, "tasksRunning": 3, "tasksWaiting": 2, "tasksFailed": 1, "writer": writer,
		"unmappedCodes": 1, "writeFailures": 2, "droppedEntries": 3, "unrecordedUncertainEntries": 4, "rejectedMetadata": 5,
		"recentRejections": []any{map[string]any{"kind": "general.update", "issues": []any{map[string]any{"path": "target", "code": "custom"}}}},
		"activeLifecycles": []any{map[string]any{"id": "00000001-0000-4000-8000-000000000001"}}}
	if change != nil {
		change(in)
	}
	raw, _ := json.Marshal(in)
	return raw
}

type publisher struct {
	err  error
	seen []service.PublishCommand
}

func (p *publisher) Publish(_ context.Context, cmd service.PublishCommand) (*service.PublishResult, error) {
	p.seen = append(p.seen, cmd)
	if p.err != nil {
		return nil, p.err
	}
	return &service.PublishResult{FileName: "support.json", Bytes: 7, SHA256: strings.Repeat("c", 64)}, nil
}

func call(t *testing.T, methods map[string]desktop.Method, operation string, raw []byte) (string, string, string) {
	t.Helper()
	method := methods["computer.support.export"]
	if len(methods) != 1 || !method.Concurrent {
		t.Fatal(methods)
	}
	out, err := method.Handle(context.Background(), desktop.Request{RequestID: "r", OperationID: operation, Body: raw})
	if err != nil {
		t.Fatal(err)
	}
	return out.Status, out.Code, string(out.Data)
}

func once() func(string) error {
	claimed := fence.New()
	return claimed.Claim
}

func TestTheCommandCarriesTheDesktopsFacts(t *testing.T) {
	p := &publisher{}
	status, code, data := call(t, Methods(p, once()), "operation-1", body(nil))
	if status != "ok" || code != "" || data != `{"fileName":"support.json","bytes":7,"sha256":"`+strings.Repeat("c", 64)+`"}` {
		t.Fatal(status, code, data)
	}
	got := p.seen[0]
	if got.Target != "/chosen/support.json" || got.Writer != writer || got.Facts.Build.Schema != 1 || !got.Facts.Build.SourceDirty ||
		got.Facts.Build.BuildVersion != nil || got.Facts.Runtime.State != "ready" || got.Facts.Runtime.Identity != nil ||
		!got.Facts.Capabilities.LiveProvider || got.Facts.Capabilities.NativeAgent || got.Facts.Embedded.Chrome != nil ||
		*got.Facts.Embedded.Electron != "44.4.1" || got.Facts.Tasks.Total != 4 || got.Facts.Tasks.Running != 3 ||
		got.Facts.Tasks.Waiting != 2 || got.Facts.Tasks.Failed != 1 {
		t.Fatalf("%+v", got)
	}
	counters := log.Counters{UnmappedCodes: 1, WriteFailures: 2, DroppedEntries: 3, UnrecordedUncertainEntries: 4, RejectedMetadata: 5,
		RecentRejections: []log.Rejection{{Kind: "general.update", Issues: []log.Issue{{Path: "target", Code: "custom"}}}}}
	if !reflect.DeepEqual(got.Counters, counters) || len(got.Active) != 1 {
		t.Fatalf("%+v %v", got.Counters, got.Active)
	}
}

func TestARefusedCommandPublishesNothing(t *testing.T) {
	p := &publisher{}
	methods := Methods(p, once())
	for name, raw := range map[string][]byte{
		"extra field":  body(func(in map[string]any) { in["diagnostics"] = "x" }),
		"extra build":  body(func(in map[string]any) { in["build"].(map[string]any)["token"] = "x" }),
		"no target":    body(func(in map[string]any) { delete(in, "target") }),
		"long node":    body(func(in map[string]any) { in["node"] = strings.Repeat("1", 200) }),
		"bad writer":   body(func(in map[string]any) { in["writer"] = "another" }),
		"six rejected": body(func(in map[string]any) { in["recentRejections"] = make([]any, 6) }),
	} {
		if status, code, _ := call(t, methods, "operation-"+name[:4], raw); status != "refused" || code != "invalid_ingress_request" {
			t.Fatal(name, status, code)
		}
	}
	if status, code, _ := call(t, methods, "", body(nil)); status != "refused" || code != "invalid_ingress_request" || len(p.seen) != 0 {
		t.Fatal("without an operation", status, code)
	}
}

func TestARepeatedOperationWritesNothing(t *testing.T) {
	p := &publisher{}
	methods := Methods(p, once())
	call(t, methods, "operation-1", body(nil))
	if status, code, _ := call(t, methods, "operation-1", body(nil)); status != "unknown" || code != codeUnknown || len(p.seen) != 1 {
		t.Fatal(status, code, len(p.seen))
	}
}

func TestAFailureKeepsItsClass(t *testing.T) {
	for _, each := range []struct {
		err          error
		status, code string
	}{
		{failure.New(failure.Refused, "SUPPORT_EXPORT_TOO_LARGE"), "refused", "SUPPORT_EXPORT_TOO_LARGE"},
		{failure.New(failure.Refused, "SUPPORT_EXPORT_UNSAFE"), "refused", "SUPPORT_EXPORT_UNSAFE"},
		{failure.New(failure.Unknown, codeUnknown), "unknown", codeUnknown},
		{errors.New("/private/path"), "unknown", codeUnknown},
	} {
		status, code, data := call(t, Methods(&publisher{err: each.err}, once()), "operation-1", body(nil))
		if status != each.status || code != each.code || data != "" {
			t.Fatal(each.err, status, code, data)
		}
	}
}

type owner struct {
	result *settings.SnapshotResult
	err    error
}

func (o owner) Snapshot(context.Context, settings.SnapshotQuery) (*settings.SnapshotResult, error) {
	return o.result, o.err
}

func TestSettingsAreTheOwners(t *testing.T) {
	d := document.New()
	got, code, err := Settings{owner{result: &settings.SnapshotResult{Document: d, Error: "SETTINGS_UNSAFE"}}}.Shown(context.Background())
	if got != d || code != "SETTINGS_UNSAFE" || err != nil {
		t.Fatal(got, code, err)
	}
	if got, code, err := (Settings{owner{err: errors.New("closed")}}).Shown(context.Background()); got != nil || code != "" || err == nil {
		t.Fatal(got, code, err)
	}
}

// A log that cannot be read is the report's to say.
func TestAnUnavailableLogIsAnError(t *testing.T) {
	read, err := Log{}.Retained(context.Background(), writer, nil)
	if err == nil || read.Entries != nil {
		t.Fatal(read, err)
	}
}

// The desktop alone knows what ended and why, where the updater and the tunnel
// stand and what Farol runs on. A core that is gone left none of it in the log.
func TestTheReportSaysWhatEndedAndWhatItRunsOn(t *testing.T) {
	cmd, ok := Read(body(func(in map[string]any) {
		in["osVersion"] = "15.1.0"
		in["engineSha256"] = strings.Repeat("d", 64)
		in["update"] = map[string]any{"phase": "failed", "code": "UPDATE_NETWORK_FAILURE"}
		in["tunnel"] = map[string]any{"current": false, "wasRunning": true, "unresolved": true, "exited": true, "exitCode": 1}
		in["ends"] = []any{map[string]any{"at": "2026-12-23T10:00:00.000Z", "source": "go-backend", "phase": "active",
			"event": "child-close", "code": "backend_child_closed", "state": "observed", "signal": "SIGKILL", "forced": false}}
	}))
	if !ok {
		t.Fatal("refused")
	}
	content, err := evidence.Report(cmd.Facts, nil, evidence.Settings{})
	if err != nil {
		t.Fatal(err)
	}
	var report map[string]any
	if err := json.Unmarshal(content, &report); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{
		"system": map[string]any{"osVersion": "15.1.0"},
		"engine": map[string]any{"sha256": strings.Repeat("d", 64)},
		"update": map[string]any{"phase": "failed", "code": "UPDATE_NETWORK_FAILURE"},
		"tunnel": map[string]any{"current": false, "wasRunning": true, "unresolved": true, "exited": true, "exitCode": 1.0},
		"ends": []any{map[string]any{"at": "2026-12-23T10:00:00.000Z", "source": "go-backend", "phase": "active",
			"event": "child-close", "code": "backend_child_closed", "state": "observed", "signal": "SIGKILL", "forced": false}},
	} {
		if !reflect.DeepEqual(report[key], want) {
			t.Error(key, report[key])
		}
	}
}

// What is not a closed word refuses the request whole, whoever sends it.
func TestPlantedFactsAreNoRequest(t *testing.T) {
	const canary = "CANARY /Users/owner --token x"
	end := map[string]any{"at": "2026-12-23T10:00:00.000Z", "source": "go-backend", "phase": "active",
		"event": "child-close", "code": canary, "state": "observed", "forced": false}
	for key, value := range map[string]any{
		"osVersion": canary, "engineSha256": canary, "ends": []any{end},
		"update": map[string]any{"phase": "failed", "code": canary},
		"tunnel": map[string]any{"current": true, "running": false, "unresolved": false, "signal": canary},
	} {
		if _, ok := Read(body(func(in map[string]any) { in[key] = value })); ok {
			t.Error(key)
		}
	}
}
