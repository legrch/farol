package documentfixture

import (
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The folder, its root and the time that Rich states.
const (
	Folder = "00000000-0000-4000-8000-000000000002"
	Root   = "/Users/fixture/alpha"
	Time   = "2026-10-04T09:00:00.000Z"
)

// Rich is a document in which a folder, a connector and a host have each proved
// everything, so that no invalidation has anything to do.
func Rich(t *testing.T) *document.Object {
	t.Helper()
	text := strings.NewReplacer(
		"#A", strings.Repeat("a", 64), "#B", strings.Repeat("b", 64), "#C", strings.Repeat("c", 64),
		"#D", strings.Repeat("d", 64), "#E", strings.Repeat("e", 64), "#ROOT", Root, "#R", strings.Repeat("3", 64),
		"#W", Folder, "#T", Time,
	).Replace(`{
"schema":1,"revision":10,
"general":{"openAtLaunch":"home","sidebarDefault":"full","activityDetail":"summary"},
"computer":{"computerId":"00000000-0000-4000-8000-000000000001","generation":4,"name":"This Mac","commands":"workspace",
 "filePolicy":"approved-roots-v1","workspaces":[{"workspaceId":"#W","root":"#ROOT","label":"Alpha","access":"write",
 "excludedPaths":[],"rootIdentity":{"device":"1","inode":"11"},
 "gitMetadata":{"gitDirectory":"#ROOT/.git","commonDirectory":"#ROOT/.git"},"gitHistoryApproved":true,
 "accessCheck":{"buildId":"#C","computerGeneration":4,"verifiedAt":"#T","rootIdentity":{"device":"1","inode":"11"}}}],
 "pendingEdit":null},
"nativeHosts":{"generation":2,"codex":{"executablePath":"/opt/codex","executableSha256":"#A","version":"0.153.4",
 "protocol":"codex-app-server/v2","schemaSha256":"#B","verifiedAt":"#T",
 "localVerification":{"executableSha256":"#A","schemaSha256":"#B","buildId":"#C","verifiedAt":"#T"},
 "taskSource":{"hostGeneration":2,"localVerification":{"executableSha256":"#A","schemaSha256":"#B","buildId":"#C","verifiedAt":"#T"},
  "evidence":{"handoff":{"executablePath":"/opt/codex","executableSha256":"#A","baseSchemaSha256":"#B","status":"supported",
    "contract":{"version":"0.153.4","protocol":"codex-app-server/v2","schemaSha256":"#D","projectBoundCreateStatus":true}},
   "followup":{"executablePath":"/opt/codex","executableSha256":"#A","baseSchemaSha256":"#B","status":"supported",
    "contract":{"kind":"codex-followup-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"#D","schemaSha256":"#E"}}}},
 "liveVerification":{"model":"gpt-6-astra","executableSha256":"#A","schemaSha256":"#B","buildId":"#C","dynamicTool":"farol_ping","verifiedAt":"#T"},
 "agentVerification":{"model":"gpt-6-astra","executableSha256":"#A","schemaSha256":"#B","buildId":"#C","workspaceId":"#W",
  "computerGeneration":4,"transport":"codex-native-agent/spawn-prompt-sha256-v1","authorityRole":"agent","hostRole":null,
  "delegationDigest":"#D","parentThreadSha256":"#D","childThreadSha256":"#E","boundedRunning":true,"modelTurnsSubmitted":1,
  "fallbackAllowed":false,"descendantCount":0,"resultRefProtocol":"codex-app-server","resultRetention":"durable",
  "parentDelivery":"acknowledged","workspaceEnforcement":"not_verified","verifiedAt":"#T"}},
 "taskRoute":{"transport":"codex-shared-proxy/v1","socketPath":"/opt/codex.sock","expectedCodexHome":"/opt/home",
  "workspaceId":"#W","projectId":"00000000-0000-4000-8000-000000000009","projectRoot":"#ROOT",
  "projectIdentity":{"device":"1","inode":"11"},"gitCommonDirectory":"#ROOT/.git",
  "execution":{"sandbox":"read-only","approvalPolicy":"on-request"},"harness":"codex","computerGeneration":4,
  "hostGeneration":2,"approvedAt":"#T","expiresAt":1791104400000}},
"connectors":{"secureMcp":{"generation":3,"profile":"farol","tunnelId":"tunnel_fixture","tunnelClient":{
  "executablePath":"/opt/tunnel","executableSha256":"#D","version":"1.4.0","protocol":"openai-tunnel-client/v1","verifiedAt":"#T"},
 "credential":"stored","chatgptApp":{"name":"Farol","tunnelId":"tunnel_fixture","connectorGeneration":3},
 "runtime":{"state":"ready","connectorGeneration":3,"runtimeGeneration":"#R","computerGeneration":4,"buildId":"#C","observedAt":"#T"},
 "confirmed":{"tunnelId":"tunnel_fixture","connectorGeneration":3,"confirmedAt":"#T"}}},
"setup":{"journey":{"currentStep":"verify","dismissed":false},
 "chatgpt":{"visited":true,"skipped":false,"configured":false,"reachable":"unknown","verified":null,"needsAction":"Sign in.","unavailable":null,"outcomeUnknown":false},
 "computer":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","verified":{"profile":"readonly-computer/1","configRevision":4,"workspaceId":"#W","runtimeGeneration":"#R","buildId":"#C","protocol":"mcp/2025-06-18","verifiedAt":"#T"},"needsAction":null,"unavailable":null,"outcomeUnknown":false},
 "connect":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","needsAction":null,"unavailable":null,"outcomeUnknown":false},
 "hosts":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false},
 "verify":{"visited":true,"skipped":false,"configured":true,"reachable":"reachable","verified":null,"needsAction":null,"unavailable":null,"outcomeUnknown":false}}}`)
	d, err := document.Read([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Made is the answer of a change that must be admitted.
func Made(t *testing.T, change func(*document.Object) (*document.Object, error), before *document.Object) *document.Object {
	t.Helper()
	next, err := change(before)
	if err != nil {
		t.Fatal(err)
	}
	checked, err := document.Parse(next)
	if err != nil {
		t.Fatalf("%v: %s", err, document.Compact(next))
	}
	return checked
}

// Refolded is d with its one folder changed.
func Refolded(d *document.Object, path string, value any) *document.Object {
	folder, _ := d.List("computer.workspaces")[0].(*document.Object)
	return d.With("computer.workspaces", []any{folder.With(path, value)})
}

// Takings are documents made of Rich, by what each of them does to it.
type Takings struct {
	D         *document.Object
	Renamed   *document.Object
	Removed   *document.Object
	Empty     *document.Object
	Read      *document.Object
	Silent    *document.Object
	Fewer     *document.Object
	Forgotten *document.Object
	Another   *document.Object
	Updated   *document.Object
	Unnamed   *document.Object
	Unchecked *document.Object
	Broken    *document.Object
}

// TakingsOf makes them. clearHost is the change that forgets the chosen Codex.
func TakingsOf(t *testing.T, clearHost func(*document.Object) (*document.Object, error)) Takings {
	t.Helper()
	d := Rich(t)
	forgotten, err := clearHost(d)
	if err != nil {
		t.Fatal(err)
	}
	folder, _ := d.List("computer.workspaces")[0].(*document.Object)
	return Takings{
		D:       d,
		Renamed: d.With("computer.name", "Desk"),
		// Another folder stays beside the commands.
		Removed:   d.With("computer.workspaces", []any{folder.With("workspaceId", "00000000-0000-4000-8000-0000000000bb").With("root", "/other")}),
		Empty:     d.With("computer.workspaces", []any{}),
		Read:      Refolded(d, "access", "read"),
		Silent:    d.With("computer.commands", "none"),
		Fewer:     d.With("computer.commands", "verification"),
		Forgotten: forgotten,
		Another:   d.With("nativeHosts.codex.executablePath", "/opt/another"),
		Updated:   d.With("nativeHosts.codex.version", "0.154.0"),
		Unnamed:   Refolded(d, "rootIdentity", nil),
		// A rename ends a check, which is nothing that the owner chose.
		Unchecked: d.With("computer.name", "Desk").With("setup.computer.verified", nil),
		// Not a settings document, so no reduction can be laid over it.
		Broken: d.With("schema", 2.0),
	}
}

// Crowded has more exclusions than one narrowing holds.
func Crowded(d *document.Object) *document.Object {
	paths := []any{}
	for i := range 33 {
		paths = append(paths, Root+"/"+strconv.Itoa(i))
	}
	return Refolded(d, "excludedPaths", paths)
}
