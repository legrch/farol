package settings

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/document"
)

func checked(d *document.Object) Host {
	return Host{
		ExecutablePath: "/opt/codex", ExecutableSHA256: strings.Repeat("a", 64), Version: "0.153.4",
		Protocol: "codex-app-server/v2", SchemaSHA256: strings.Repeat("b", 64), BuildID: strings.Repeat("c", 64),
		TaskSource: d.At("nativeHosts.codex.taskSource.evidence"),
	}
}

func TestCheckingTheSameHostKeepsWhatItProved(t *testing.T) {
	d := rich(t)
	host := checked(d)
	if !host.Matches() {
		t.Fatal("evidence of this host")
	}
	next := made(t, RecordHost(host, docTime), d)
	if next.Count("nativeHosts.generation") != 2 || next.At("nativeHosts.taskRoute") == nil ||
		next.At("nativeHosts.codex.agentVerification") == nil || next.Count("revision") != 11 {
		t.Fatalf("%s", document.Compact(next.At("nativeHosts")))
	}
	if _, moved := TaskSourceMoved(d, next); moved {
		t.Fatal("the source did not move")
	}
}

func TestAnotherBuildDropsWhatTheHostProved(t *testing.T) {
	d := rich(t)
	host := checked(d)
	host.BuildID = strings.Repeat("d", 64)
	next := made(t, RecordHost(host, docTime), d)
	if next.Count("nativeHosts.generation") != 3 || next.Get("nativeHosts.codex.liveVerification") != nil ||
		next.Get("nativeHosts.codex.agentVerification") != nil || next.Text("setup.hosts.needsAction") != "Run the live Codex host check." {
		t.Fatalf("%s", document.Compact(next.At("nativeHosts")))
	}
	if floor, moved := TaskSourceMoved(d, next); !moved || floor != 3 {
		t.Fatal(floor, moved)
	}
	host.Version = "0.154.0"
	if host.Matches() {
		t.Fatal("evidence of another version")
	}
}

func TestLiveAndAgentChecks(t *testing.T) {
	d := rich(t)
	host := d.At("nativeHosts.codex")
	live := Live{Model: "gpt-6-astra", ExecutableSHA256: host.Text("executableSha256"), SchemaSHA256: host.Text("schemaSha256"), BuildID: strings.Repeat("c", 64)}
	if !live.Names(d) || live.Names(d.With("nativeHosts.codex", nil)) {
		t.Fatal("names")
	}
	next := made(t, RecordLive(live, docTime), d)
	if next.Text("setup.hosts.verified.profile") != "codex.app-server.live/1" {
		t.Fatal(string(document.Compact(next.At("setup.hosts"))))
	}
	check := host.At("agentVerification").Without("verifiedAt")
	if !Lineage(d, check) || Lineage(d, check.With("buildId", "x")) || Lineage(d.With("setup.computer.outcomeUnknown", true), check) {
		t.Fatal("lineage")
	}
	next = made(t, RecordAgent(check, docTime), d)
	if next.Text("setup.verify.verified.profile") != "codex.native-agent.lineage/1" || next.Count("setup.verify.verified.configRevision") != 11 {
		t.Fatal(string(document.Compact(next.At("setup.verify"))))
	}
}

func TestFailedChecksSayWhatTheyLeaveUnknown(t *testing.T) {
	d := rich(t)
	for _, row := range []struct {
		change   Change
		step     string
		unknown  bool
		recovery string
	}{
		{AgentFailed("outcome_unknown"), "verify", true, "rejoin_agent"},
		{AgentFailed("running"), "verify", false, "rejoin_agent"},
		{AgentFailed("failed"), "verify", false, ""},
		{LiveFailed("outcome_unknown"), "hosts", true, ""},
		{LiveFailed("model_unavailable"), "hosts", false, ""},
		{HostFailed("unreachable"), "hosts", false, ""},
	} {
		next := made(t, row.change, d)
		if next.Flag("setup."+row.step+".outcomeUnknown") != row.unknown || next.Text("setup."+row.step+".recovery") != row.recovery ||
			next.Count("revision") != 11 {
			t.Errorf("%s", document.Compact(next.At("setup."+row.step)))
		}
	}
	cleared := made(t, ClearHost, d)
	if cleared.Get("nativeHosts.codex") != nil || cleared.Count("nativeHosts.generation") != 3 {
		t.Fatal("clear")
	}
	for _, change := range []Change{ClearHost, AgentFailed("failed"), LiveFailed("failed"), ClearRoute, RecordAgent(document.New(), docTime), RecordLive(Live{}, docTime)} {
		empty := cleared
		if same, err := change(empty); err != nil || same != empty {
			t.Fatal("without a host there is nothing to record", err)
		}
	}
}

func TestARouteIsOfThisExactApproval(t *testing.T) {
	d := rich(t)
	route := d.At("nativeHosts.taskRoute").With("expiresAt", uint64(1791104400000+60_000))
	now := "2026-10-04T09:00:00.000Z"
	// expiresAt is an hour after 2026-10-04T08:00Z, so this now is inside it.
	now = "2026-10-04T08:30:00.000Z"
	next := made(t, RecordRoute(route, 10, now), d)
	if next.Count("revision") != 11 {
		t.Fatal("revision")
	}
	for name, row := range map[string]struct {
		route    *document.Object
		revision uint64
		now      string
	}{
		"another revision": {route, 9, now},
		"expired":          {route, 10, "2026-10-05T09:00:00.000Z"},
		"too long":         {route, 10, "2026-10-03T09:00:00.000Z"},
		"another host":     {route.With("hostGeneration", uint64(1)), 10, now},
		"write a read":     {route.With("workspaceId", "x"), 10, now},
		"no time":          {route, 10, "today"},
	} {
		if _, err := RecordRoute(row.route, row.revision, row.now)(d); !errors.Is(err, InputInvalid) {
			t.Error(name, err)
		}
	}
	if cleared := made(t, ClearRoute, d); cleared.Get("nativeHosts.taskRoute") != nil {
		t.Fatal("clear")
	}
}
