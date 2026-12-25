package delivery

import (
	"context"
	"encoding/json"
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
		{"cleanup", `{"complete":false,"incomplete":false,"kept":1,"device":"1","inode":"2"}`, struct{}{}},
		{"find", string(found), installed},
		{"download", `{"handle":"` + kept["handle"].(string) + `","downloadId":"cccccccccccccccccccccccccccccccc"}`, chosen},
		{"retain", `{}`, kept},
		{"verify", `{"app":"/unpacked/Farol.app"}`, again},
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
		"another root":        {"kind": "cleanup", "root": "/profile/another", "body": struct{}{}},
		"a relative root":     {"kind": "cleanup", "root": "installed-updates", "body": struct{}{}},
		"a root with steps":   {"kind": "cleanup", "root": "/profile/../installed-updates", "body": struct{}{}},
		"an unknown kind":     {"kind": "install", "root": root, "body": struct{}{}},
		"another body":        {"kind": "find", "root": root, "body": struct{}{}},
		"a body too much":     {"kind": "cleanup", "root": root, "body": installed},
		"another manifest":    {"kind": "reclaim", "root": root, "body": map[string]any{"handle": "/h", "manifest": damaged}},
		"verify with no tool": {"kind": "verify", "root": root, "body": map[string]any{"handle": "/h", "manifest": manifest}},
		"reclaim with a tool": {"kind": "reclaim", "root": root, "body": map[string]any{"handle": "/h", "manifest": manifest, "image": image}},
	} {
		if out := d.call("begin", body); out.Status != "refused" || d.last != nil {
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
	if out := d.call("begin", map[string]any{"kind": "cleanup", "root": root, "body": struct{}{}}); out.Status != "refused" || out.Code != "update_delivery_busy" {
		t.Errorf("a second work: %+v", out)
	}
	close(release)
	for d.next(id).State == "running" {
	}
	if state := d.do("cleanup", struct{}{}); state.State != "done" {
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
