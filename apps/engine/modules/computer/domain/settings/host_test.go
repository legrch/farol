package settings

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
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
		{HostFailed("unreachable", ""), "hosts", false, ""},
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

// unproven is the check of another binary at path whose handoff schema was
// refused.
func unproven(t *testing.T, d *document.Object, path string) Host {
	t.Helper()
	host := checked(d)
	host.ExecutablePath, host.Version, host.ExecutableSHA256 = path, "0.177.4", strings.Repeat("f", 64)
	witness := func(code string) *document.Object {
		return document.New(kv("executablePath", path), kv("executableSha256", host.ExecutableSHA256),
			kv("baseSchemaSha256", host.SchemaSHA256), kv("status", "unavailable"), kv("code", code))
	}
	host.TaskSource = document.New(kv("handoff", witness("CODEX_HOST_HANDOFF_UNAVAILABLE")),
		kv("followup", witness("CODEX_HOST_HANDOFF_UNAVAILABLE")))
	return host
}

// proven is the check of the binary d was saved for, under another path or
// digest.
func proven(d *document.Object, path, sha string) Host {
	host := checked(d)
	host.ExecutablePath, host.ExecutableSHA256 = path, strings.Repeat(sha, 64)
	for _, side := range []string{"handoff", "followup"} {
		host.TaskSource = host.TaskSource.With(side+".executablePath", path).
			With(side+".executableSha256", host.ExecutableSHA256)
	}
	return host
}

func TestAnUnprovenVersionKeepsTheOwnersRouteUntilAProvenOne(t *testing.T) {
	d := rich(t)
	route := string(document.Compact(d.At("nativeHosts.taskRoute")))
	held := made(t, RecordHost(unproven(t, d, "/opt/codex"), docTime), d)
	if string(document.Compact(held.At("nativeHosts.taskRoute"))) != route || held.Count("nativeHosts.generation") != 3 {
		t.Fatalf("%s", document.Compact(held.At("nativeHosts")))
	}
	// The record the next write makes of it keeps it too.
	saved, err := Publication(d, RecordHost(unproven(t, d, "/opt/codex"), docTime), Write{Fresh: true})
	if err != nil || string(document.Compact(saved.At("nativeHosts.taskRoute"))) != route {
		t.Fatal(err, string(document.Compact(saved.At("nativeHosts"))))
	}
	// Checking the same unproven version again moves nothing.
	again := made(t, RecordHost(unproven(t, d, "/opt/codex"), docTime), saved)
	if again.Count("nativeHosts.generation") != 3 || string(document.Compact(again.At("nativeHosts.taskRoute"))) != route {
		t.Fatalf("%s", document.Compact(again.At("nativeHosts")))
	}
	// A version that is proven takes the route back as the owner saved it.
	back := made(t, RecordHost(proven(d, "/opt/codex", "9"), docTime), saved)
	restored := back.At("nativeHosts.taskRoute")
	if restored.Count("hostGeneration") != back.Count("nativeHosts.generation") || back.Count("nativeHosts.generation") != 4 ||
		string(document.Compact(restored.With("hostGeneration", float64(2)))) != route {
		t.Fatalf("%s", document.Compact(back.At("nativeHosts")))
	}
	if source(back) != back {
		t.Fatal("the proven source was withdrawn")
	}
}

// The owner chose the route for the file that was saved. With another one they
// choose it again, proven or not, and going back to the first does not return it.
func TestARouteSetAsideIsNotTakenToAnotherFile(t *testing.T) {
	const elsewhere = "/opt/codex-0.177.5/codex"
	d := rich(t)
	for name, aside := range map[string]*document.Object{
		"unproven": made(t, RecordHost(unproven(t, d, "/opt/codex"), docTime), d),
		"failed":   made(t, HostFailed("unreachable", ""), d),
	} {
		for check, host := range map[string]Host{"proven": proven(d, elsewhere, "9"), "unproven": unproven(t, d, elsewhere)} {
			other := made(t, RecordHost(host, docTime), aside)
			if other.Get("nativeHosts.taskRoute") != nil {
				t.Fatal(name, check, string(document.Compact(other.At("nativeHosts"))))
			}
			back := made(t, RecordHost(proven(d, "/opt/codex", "9"), docTime), other)
			if back.Get("nativeHosts.taskRoute") != nil {
				t.Fatal(name, check, "returned", string(document.Compact(back.At("nativeHosts"))))
			}
		}
		same := made(t, RecordHost(proven(d, "/opt/codex", "9"), docTime), aside)
		if route := same.At("nativeHosts.taskRoute"); route == nil ||
			route.Count("hostGeneration") != same.Count("nativeHosts.generation") ||
			route.Count("expiresAt") != d.At("nativeHosts.taskRoute").Count("expiresAt") {
			t.Fatal(name, "the same file", string(document.Compact(same.At("nativeHosts"))))
		}
	}
}

// A proven Codex gives way to one that proves less only where its own file was
// checked, or is known to be gone.
func TestWhichHostMayReplaceAProvenOne(t *testing.T) {
	const elsewhere = "/opt/codex-0.177.4/codex"
	d := rich(t)
	at := func(host Host, selected, missing string) Host {
		host.SelectedPath, host.MissingPath = selected, missing
		return host
	}
	less := unproven(t, d, elsewhere)
	silent := less
	silent.TaskSource = nil
	failed := made(t, HostFailed("unreachable", ""), d)
	for name, row := range map[string]struct {
		saved   *document.Object
		host    Host
		refused bool
	}{
		"another file that proves less":           {d, at(less, elsewhere, ""), true},
		"another file that says nothing":          {d, at(silent, elsewhere, ""), true},
		"nothing measured beside it":              {d, less, true},
		"another path is gone":                    {d, at(less, elsewhere, "/opt/other"), true},
		"the saved file is gone":                  {d, at(less, elsewhere, "/opt/codex"), false},
		"another file that is proven":             {d, at(proven(d, elsewhere, "9"), elsewhere, ""), false},
		"the saved file itself":                   {d, at(unproven(t, d, "/opt/codex"), "/opt/codex", ""), false},
		"a link to the saved file":                {d, at(unproven(t, d, "/opt/codex"), "/opt/link", ""), false},
		"the saved path, now a link to elsewhere": {d, at(less, "/opt/codex", ""), false},
		"over one whose check failed":             {failed, at(less, elsewhere, ""), false},
		"over an unproven one":                    {made(t, RecordHost(unproven(t, d, "/opt/codex"), docTime), d), at(less, elsewhere, ""), false},
		"over one without a source":               {d.With("nativeHosts.codex.taskSource", nil), at(less, elsewhere, ""), false},
		"over none":                               {made(t, ClearHost, d), at(less, elsewhere, ""), false},
	} {
		next, err := RecordHost(row.host, docTime)(row.saved)
		if row.refused {
			if !errors.Is(err, HostIncompatible) || next != nil {
				t.Error(name, err)
			}
			continue
		}
		if err != nil || next.Text("nativeHosts.codex.executablePath") != row.host.ExecutablePath {
			t.Error(name, err)
		}
	}
}

// A failed check counts against the saved Codex only where it was of its file,
// under whatever name, and where nothing is saved.
func TestAFailedCheckOfAnotherFileSaysNothingOfTheSavedOne(t *testing.T) {
	d := rich(t)
	for name, row := range map[string]struct {
		saved               *document.Object
		selected, canonical string
		counts              bool
	}{
		"the saved file":                {d, "/opt/codex", "/opt/codex", true},
		"the saved file, gone":          {d, "/opt/codex", "", true},
		"a link to it":                  {d, "/opt/link", "/opt/codex", true},
		"another file":                  {d, "/opt/other", "/opt/other", false},
		"another file, not known where": {d, "/opt/other", "", false},
		"a check of what is saved":      {d, "", "", true},
		"no saved file":                 {made(t, ClearHost, d), "/opt/other", "/opt/other", true},
	} {
		next, err := OfSavedHost(row.selected, row.canonical, HostFailed("unsupported", "0.177.4"))(row.saved)
		if err != nil || (next != row.saved) != row.counts {
			t.Error(name, err)
		}
	}
}

func TestAProvenHostThatReplacesAProvenOneDropsItsRoute(t *testing.T) {
	d := rich(t)
	next := made(t, RecordHost(proven(d, "/opt/codex", "9"), docTime), d)
	if next.Get("nativeHosts.taskRoute") != nil {
		t.Fatalf("%s", document.Compact(next.At("nativeHosts")))
	}
}

func TestAnUnsupportedHostKeepsTheRouteSetAside(t *testing.T) {
	d := rich(t)
	held, err := Publication(d, HostFailed("unsupported", "0.177.4"), Write{Fresh: true})
	if err != nil || held.At("nativeHosts.taskRoute") == nil || held.Get("nativeHosts.codex.taskSource") != nil ||
		held.At("nativeHosts.taskRoute").Count("hostGeneration") == held.Count("nativeHosts.generation") {
		t.Fatal(err, string(document.Compact(held.At("nativeHosts"))))
	}
	// Nor does a check that could not run remove it.
	lost := made(t, HostFailed("unreachable", ""), d)
	if source(lost).At("nativeHosts.taskRoute") == nil {
		t.Fatalf("%s", document.Compact(lost.At("nativeHosts")))
	}
	for version, sentence := range map[string]string{
		"0.177.4":               "This Codex version (0.177.4) is not supported yet.",
		"":                      "This Codex version is not supported yet.",
		strings.Repeat("9", 81): "This Codex version is not supported yet.",
	} {
		if got := made(t, HostFailed("unsupported", version), d).Text("setup.hosts.unavailable"); got != sentence {
			t.Error(got)
		}
	}
	saved, err := Restorable(held)
	if err != nil || saved.TaskRoute {
		t.Fatal("a route set aside holds the connector back", err)
	}
	if saved, err = Restorable(d); err != nil || !saved.TaskRoute {
		t.Fatal("a route in use does not", err)
	}
}
