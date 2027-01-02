package evidence

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/evidence"
)

const writer = "1790000000000-00000000-0000-4000-8000-000000000001"

func body(change func(map[string]any)) []byte {
	digest := strings.Repeat("a", 64)
	in := map[string]any{
		"target":      "/chosen/support.json",
		"generatedAt": "2026-12-23T11:00:00.000Z",
		"build": map[string]any{
			"schema":           1,
			"product":          "Farol",
			"version":          "0.2.7",
			"bundleId":         "io.github.legrch.farol",
			"updateChannel":    "local-preview-only",
			"builtAt":          "2026-12-20T09:00:00.000Z",
			"sourceCommit":     strings.Repeat("b", 40),
			"sourceTreeDigest": digest,
			"sourceDirty":      true,
			"buildId":          digest,
		},
		"runtimeState":               "ready",
		"nativeFilesystem":           true,
		"nativeAgent":                false,
		"liveProvider":               true,
		"node":                       "24.20.0",
		"electron":                   "44.4.1",
		"tasksTotal":                 4,
		"tasksRunning":               3,
		"tasksWaiting":               2,
		"tasksFailed":                1,
		"writer":                     writer,
		"unmappedCodes":              1,
		"writeFailures":              2,
		"droppedEntries":             3,
		"unrecordedUncertainEntries": 4,
		"rejectedMetadata":           5,
		"recentRejections": []any{map[string]any{
			"kind": "general.update",
			"issues": []any{map[string]any{
				"path": "target",
				"code": "custom",
			}},
		}},
		"activeLifecycles": []any{map[string]any{"id": "00000001-0000-4000-8000-000000000001"}},
	}
	if change != nil {
		change(in)
	}
	raw, _ := json.Marshal(in)
	return raw
}

// The desktop knows what ended, the tunnel state and the host platform.
func TestTheReportSaysWhatEndedAndWhatItRunsOn(t *testing.T) {
	cmd, ok := read(body(func(in map[string]any) {
		in["osVersion"] = "15.1.0"
		in["engineSha256"] = strings.Repeat("d", 64)
		in["tunnel"] = map[string]any{
			"current":    false,
			"wasRunning": true,
			"unresolved": true,
			"exited":     true,
			"exitCode":   1,
		}
		in["ends"] = []any{map[string]any{
			"at":     "2026-12-23T10:00:00.000Z",
			"source": "go-backend",
			"phase":  "active",
			"event":  "child-close",
			"code":   "backend_child_closed",
			"state":  "observed",
			"signal": "SIGKILL",
			"forced": false,
		}}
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
		"tunnel": map[string]any{"current": false, "wasRunning": true, "unresolved": true, "exited": true, "exitCode": 1.0},
		"ends": []any{map[string]any{
			"at":     "2026-12-23T10:00:00.000Z",
			"source": "go-backend",
			"phase":  "active",
			"event":  "child-close",
			"code":   "backend_child_closed",
			"state":  "observed",
			"signal": "SIGKILL",
			"forced": false,
		}},
	} {
		if !reflect.DeepEqual(report[key], want) {
			t.Error(key, report[key])
		}
	}
}

// What is not a closed word refuses the request whole, whoever sends it.
func TestPlantedFactsAreNoRequest(t *testing.T) {
	const canary = "CANARY /Users/owner --token x"
	end := map[string]any{
		"at":     "2026-12-23T10:00:00.000Z",
		"source": "go-backend",
		"phase":  "active",
		"event":  "child-close",
		"code":   canary,
		"state":  "observed",
		"forced": false,
	}
	for key, value := range map[string]any{
		"osVersion":    canary,
		"engineSha256": canary,
		"ends":         []any{end},
		"tunnel":       map[string]any{"current": true, "running": false, "unresolved": false, "signal": canary},
	} {
		if _, ok := read(body(func(in map[string]any) { in[key] = value })); ok {
			t.Error(key)
		}
	}
}
