package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
)

func TestAnUpdateIsBroughtIn(t *testing.T) {
	w := newWorld()
	d := w.desktop(t)
	kept := map[string]any{"handle": root + "/download-cccccccccccccccccccccccccccccccc/handle"}
	pack := map[string]any{"handle": "/h", "manifest": manifest}
	again := maps.Clone(pack)
	again["image"], again["downloadId"] = image, "cccccccccccccccccccccccccccccccc"
	found, err := json.Marshal(map[string]any{"manifest": manifest, "notes": "notes"})
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		kind, want string
		body       any
	}{
		{"settle", `{"outcome":"idle"}`, starting},
		{"find", string(found), installed},
		{"download", `{"handle":"` + kept["handle"].(string) + `","downloadId":"cccccccccccccccccccccccccccccccc"}`, chosen},
		{"retain", `{"record":"` + digest + `"}`, kept},
		{"verify", `{}`, again},
		{"discard", `{}`, map[string]any{"handle": "/h"}},
		{"reclaim", `{}`, pack},
	} {
		if state := d.do(step.kind, step.body); state.State != "done" || !same(t, state.Result, step.want) {
			t.Fatalf("%s: %+v %s %s", step.kind, state, text(state.Code), state.Result)
		}
	}
	if w.opened != root+"/download-cccccccccccccccccccccccccccccccc" {
		t.Error("the kept archive was looked for in", w.opened)
	}
	if state := d.do("sweep", sweeping); state.State != "done" || !same(t, state.Result, `{"more":false,"digest":false,"kept":[]}`) {
		t.Errorf("sweep: %+v %s", state, state.Result)
	}
	w.search = selection.Result{}
	if state := d.do("find", installed); string(state.Result) != "{}" {
		t.Errorf("no update: %s", state.Result)
	}
}

func same(t *testing.T, got json.RawMessage, want string) bool {
	t.Helper()
	var a, b any
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatal(err)
	}
	if json.Unmarshal(got, &a) != nil {
		return false
	}
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && string(x) == string(y)
}

func TestABodyThatIsNotOfItsKindStartsNothing(t *testing.T) {
	d := newWorld().desktop(t)
	damaged := manifest
	damaged.Product = "Another"
	for name, body := range map[string]map[string]any{
		"another root":        {"kind": "settle", "root": "/profile/another", "body": starting},
		"a relative root":     {"kind": "settle", "root": "installed-updates", "body": starting},
		"a root with steps":   {"kind": "settle", "root": "/profile/../installed-updates", "body": starting},
		"an unknown kind":     {"kind": "install", "root": root, "body": struct{}{}},
		"another body":        {"kind": "find", "root": root, "body": struct{}{}},
		"a body too little":   {"kind": "settle", "root": root, "body": installed},
		"another manifest":    {"kind": "reclaim", "root": root, "body": map[string]any{"handle": "/h", "manifest": damaged}},
		"verify with no tool": {"kind": "verify", "root": root, "body": map[string]any{"handle": "/h", "manifest": manifest}},
		"a sweep of nothing":  {"kind": "sweep", "root": root, "body": struct{}{}},
		"a relative path":     {"kind": "sweep", "root": root, "body": map[string]any{"codexConfig": "config.toml", "buildId": digest}},
		"reclaim with a tool": {"kind": "reclaim", "root": root, "body": map[string]any{"handle": "/h", "manifest": manifest, "image": image}},
	} {
		if out := d.call("begin", body); out.Status != "refused" || d.last != nil || d.aside != nil {
			t.Errorf("%s: %+v", name, out)
		}
	}
}

func TestOneWorkAtATime(t *testing.T) {
	w := newWorld()
	release := make(chan struct{})
	w.bring = func(context.Context, func(int64)) error { <-release; return nil }
	d := w.desktop(t)
	d.found()
	id := d.start("download", chosen)
	if out := d.call("begin", map[string]any{"kind": "settle", "root": root, "body": starting}); out.Status != "refused" || out.Code != "update_delivery_busy" {
		t.Errorf("a second work: %+v", out)
	}
	close(release)
	for d.next(id).State == "running" {
	}
	if state := d.do("settle", starting); state.State != "done" {
		t.Errorf("%+v", state)
	}
}

func TestAFailureKeepsItsWords(t *testing.T) {
	w := newWorld()
	w.search = selection.Result{Refusal: selection.RateLimited, Reason: string(download.ReasonStatus), RetryAt: 1700}
	state := w.desktop(t).do("find", installed)
	failed(t, state, "UPDATE_RATE_LIMITED", false)
	if text(state.Reason) != "http_status" || text(state.RetryAt) != "1700" {
		t.Errorf("%q %q", text(state.Reason), text(state.RetryAt))
	}
}

// Images go behind the window: a search does not wait for a sweep, nor a sweep for a
// download. Each is followed by its own name.
func TestASweepRunsBesideTheWork(t *testing.T) {
	w := newWorld()
	release := make(chan struct{})
	w.look = begun
	w.whole = func(context.Context) error { <-release; return errors.New("late") }
	d := w.desktop(t)
	id := d.start("sweep", sweeping)
	d.found()
	if out := d.call("begin", map[string]any{"kind": "sweep", "root": root, "body": sweeping}); out.Code != "update_delivery_busy" {
		t.Errorf("a second sweep: %+v", out)
	}
	if out := d.call("cancel", struct{}{}); out.Status != "ok" {
		t.Errorf("%+v", out)
	}
	close(release)
	state := d.next(id)
	for state.State == "running" {
		state = d.next(id)
	}
	if want := `{"more":false,"digest":false,"kept":["installed-updates/installed-execution/.spent-a: late"]}`; state.State != "done" || !same(t, state.Result, want) {
		t.Errorf("%+v %s", state, state.Result)
	}
}

func TestPrepareRequiresTheOriginalRecordAndSource(t *testing.T) {
	d := newWorld().desktop(t)
	body := map[string]any{"slot": starting["slot"], "version": installed["version"], "buildVersion": "89", "buildId": digest, "digest": digest, "record": digest, "operationId": digest[:32]}
	failed(t, d.do("prepare", body), "UPDATE_PREPARATION_UNRECONCILED", true)
	for key, value := range map[string]string{"slot": "./Farol.app", "operationId": "../copy", "record": "", "digest": "missing", "buildVersion": ""} {
		bad := maps.Clone(body)
		bad[key] = value
		if got := d.call("begin", map[string]any{"kind": "prepare", "root": root, "body": bad}); got.Status == "ok" {
			t.Errorf("accepted %s", key)
		}
	}
}

func TestUnprepareNeedsTheRecordAndOperationTogether(t *testing.T) {
	d := newWorld().desktop(t)
	body := map[string]any{"slot": starting["slot"], "version": installed["version"], "buildId": digest, "record": digest, "operationId": digest[:32]}
	// No ready record exists. Even a well-formed request cannot delete anything.
	failed(t, d.do("unprepare", body), "UPDATE_PREPARATION_UNRECONCILED", true)
	for key, value := range map[string]string{"slot": "./Farol.app", "operationId": "../copy", "record": "", "buildId": "invalid"} {
		bad := maps.Clone(body)
		bad[key] = value
		if got := d.call("begin", map[string]any{"kind": "unprepare", "root": root, "body": bad}); got.Status == "ok" {
			t.Errorf("accepted %s", key)
		}
	}
}

func TestDispatchIntentNeedsTheRecordAndOperationTogether(t *testing.T) {
	d := newWorld().desktop(t)
	body := map[string]any{"slot": starting["slot"], "version": installed["version"], "buildId": digest, "record": digest, "operationId": digest[:32]}
	// No ready record exists. Even a well-formed request cannot record dispatch.
	failed(t, d.do("dispatchIntent", body), "UPDATE_PREPARATION_UNRECONCILED", true)
	for key, value := range map[string]string{"slot": "./Farol.app", "operationId": "../copy", "record": "", "buildId": "invalid"} {
		bad := maps.Clone(body)
		bad[key] = value
		if got := d.call("begin", map[string]any{"kind": "dispatchIntent", "root": root, "body": bad}); got.Status == "ok" {
			t.Errorf("accepted %s", key)
		}
	}
}

func TestWithdrawRefusalNeedsTheRecordAndOperationTogether(t *testing.T) {
	d := newWorld().desktop(t)
	body := map[string]any{"slot": starting["slot"], "version": installed["version"], "buildId": digest, "record": digest, "operationId": digest[:32], "reason": "helper_spawn_failed", "status": "not_started"}
	// No ready record exists. Even a well-formed request cannot record dispatch.
	failed(t, d.do("withdrawRefusal", body), "UPDATE_PREPARATION_UNRECONCILED", true)
	for key, value := range map[string]string{"slot": "./Farol.app", "operationId": "../copy", "record": "", "buildId": "invalid", "status": "unknown", "reason": ""} {
		bad := maps.Clone(body)
		bad[key] = value
		if got := d.call("begin", map[string]any{"kind": "withdrawRefusal", "root": root, "body": bad}); got.Status == "ok" {
			t.Errorf("accepted %s", key)
		}
	}
}

func TestRecordSpawnNeedsValidProcessAndRecord(t *testing.T) {
	d := newWorld().desktop(t)
	body := map[string]any{"slot": starting["slot"], "version": installed["version"], "buildId": digest, "record": digest, "operationId": digest[:32], "pid": "123", "processStart": "start"}
	failed(t, d.do("recordSpawn", body), "UPDATE_PREPARATION_UNRECONCILED", true)
	for key, value := range map[string]string{"slot": "./Farol.app", "operationId": "../copy", "record": "", "pid": "9223372036854775808", "processStart": ""} {
		bad := maps.Clone(body)
		bad[key] = value
		if got := d.call("begin", map[string]any{"kind": "recordSpawn", "root": root, "body": bad}); got.Status == "ok" {
			t.Errorf("accepted %s", key)
		}
	}
}
