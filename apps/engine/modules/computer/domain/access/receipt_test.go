package access

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func measured(d *document.Object, s Step) *document.Object {
	gen := d.Count("computer.generation")
	next := editFolder(d, s.WorkspaceID, func(w *document.Object) *document.Object {
		check := document.New().With("computerGeneration", gen).With("buildId", "build").With("rootIdentity", w.At("rootIdentity")).With("checkId", s.CheckID)
		return w.With("accessCheck", check)
	})
	if s.Kind == "verify" {
		next = next.With("setup.computer.verified", document.New().With("workspaceId", s.WorkspaceID).With("configRevision", gen).With("buildId", "build")).
			With("setup.computer.reachable", "reachable")
	}
	return next
}

func TestReceipt(t *testing.T) {
	d, r := fixture(t, "a", "b")
	d = editFolder(d, "a", func(w *document.Object) *document.Object { return w.With("gitHistoryApproved", true) })
	s := Step{
		Kind:        "verify",
		WorkspaceID: "a",
		Generation:  new(d.Count("computer.generation")),
		CheckID:     "fresh",
	}
	renewed := measured(d.With("computer.generation", 2.0), s)
	primary := document.New().With("gitDirectory", "/a/.git").With("commonDirectory", "/a/.git")
	for _, tc := range []struct {
		name  string
		after *document.Object
		ok    bool
	}{
		{"renew", renewed, true},
		{"same generation", measured(d, s), true},
		{"jump", measured(d.With("computer.generation", 3.0), s), false},
		{"stale verification", renewed.With("setup.computer.verified.configRevision", 1.0), false},
		{"foreign verification", renewed.With("setup.computer.verified.workspaceId", "b"), false},
		{"foreign build", renewed.With("setup.computer.verified.buildId", "elsewhere"), false},
		{"lost effect", renewed.With("setup.computer.outcomeUnknown", true), false},
		{"unreachable", renewed.With("setup.computer.reachable", "unreachable"), false},
		{"foreign commands", renewed.With("computer.commands", "workspace"), false},
		{"foreign policy", renewed.With("computer.filePolicy", "approved-roots-v1"), false},
		{"foreign grant", editFolder(renewed, "b", func(w *document.Object) *document.Object { return w.With("access", "write") }), false},
		{"foreign root", editFolder(renewed, "b", func(w *document.Object) *document.Object { return w.With("root", "/c") }), false},
		{"foreign exclusion", editFolder(renewed, "b", func(w *document.Object) *document.Object { return w.With("excludedPaths", []any{"/b/secret"}) }), false},
		{"foreign identity", editFolder(renewed, "a", func(w *document.Object) *document.Object { return w.With("rootIdentity.inode", "3") }), false},
		{"missing receipt", editFolder(renewed, "a", func(w *document.Object) *document.Object { return w.Without("accessCheck.checkId") }), false},
		{"other receipt", editFolder(renewed, "a", func(w *document.Object) *document.Object { return w.With("accessCheck.checkId", "old") }), false},
		{"wrong identity", editFolder(renewed, "a", func(w *document.Object) *document.Object { return w.With("accessCheck.rootIdentity.inode", "0") }), false},
		{"stale receipt", editFolder(renewed, "a", func(w *document.Object) *document.Object { return w.With("accessCheck.computerGeneration", 1.0) }), false},
		{"stale build", editFolder(renewed, "a", func(w *document.Object) *document.Object { return w.With("accessCheck.buildId", "other") }), false},
		{"primary", editFolder(renewed, "a", func(w *document.Object) *document.Object { return w.With("gitMetadata", primary) }), true},
		{"external", editFolder(renewed, "a", func(w *document.Object) *document.Object {
			return w.With("gitMetadata", primary.With("commonDirectory", "/other/.git"))
		}), false},
		{"foreign metadata", editFolder(renewed, "b", func(w *document.Object) *document.Object { return w.With("gitMetadata", primary) }), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := begin(t, d, r, false)
			if got := p.Accept(s, d, tc.after); (got == "") != tc.ok {
				t.Fatalf("got %q, want accepted=%v", got, tc.ok)
			}
		})
	}
	for _, approved := range []bool{false, true} {
		before := editFolder(d, "a", func(w *document.Object) *document.Object {
			return w.With("gitHistoryApproved", approved).With("gitMetadata", primary)
		})
		after := editFolder(measured(before, s), "a", func(w *document.Object) *document.Object { return w.Without("gitMetadata") })
		if got := begin(t, before, r, false).Accept(s, before, after); (got == "") == approved {
			t.Fatalf("cleared metadata, approved=%t: %q", approved, got)
		}
	}
	prior := measured(d, s)
	if state := begin(t, prior, r, false).Accept(s, prior, prior); state == "" {
		t.Fatal("old check reused")
	}
}

func TestRuntime(t *testing.T) {
	d, r := fixture(t, "a")
	d = running(active(d, &r), "old")
	p := begin(t, d, r, false)
	stop, _ := p.Next(d)
	if p.Accept(stop, d, d) != "failed" {
		t.Fatal("runtime still live")
	}
	stopped := d.With(mcp+".runtime", nil)
	if p.Accept(stop, d, stopped) != "" {
		t.Fatal("stop")
	}
	verify, _ := p.Next(stopped)
	verify.CheckID = "receipt"
	saved := measured(stopped, verify)
	if p.Accept(verify, stopped, saved) != "" {
		t.Fatal("verify")
	}
	start, _ := p.Next(saved)
	fresh := running(saved, "fresh")
	for _, stale := range []*document.Object{
		running(saved, "old"), fresh.With(mcp+".runtime.buildId", "old"),
		fresh.With(mcp+".runtime.connectorGeneration", 2.0), fresh.With(mcp+".runtime.computerGeneration", 2.0),
		fresh.With(mcp+".runtime.state", "unreachable"), saved,
	} {
		if p.Accept(start, saved, stale) != "failed" {
			t.Fatal("stale runtime")
		}
	}
	if p.Accept(start, saved, fresh) != "" {
		t.Fatal("start")
	}
}

func TestMutation(t *testing.T) {
	d, r := fixture(t, "a", "b")
	r.Access = "write"
	p := begin(t, d, r, false)
	s, _ := p.Next(d)
	if p.Accept(s, d, d) == "" {
		t.Fatal("missing write")
	}
	if p.Accept(s, d, nil) != "unknown" {
		t.Fatal("lost read")
	}
	after, err := expected(s, d)
	if err != nil {
		t.Fatal(err)
	}
	altered := editFolder(after, "b", func(w *document.Object) *document.Object { return w.With("gitHistoryApproved", true) })
	if p.Accept(s, d, altered) == "" {
		t.Fatal("foreign grant")
	}
	if p.Accept(s, d, after.With("computer.generation", 3.0)) == "" {
		t.Fatal("generation jump")
	}
	if p.Accept(s, d, after) != "" {
		t.Fatal("own write")
	}
}

func TestLegacyCheck(t *testing.T) {
	d, _ := fixture(t, "a", "b")
	d = measured(d, Step{
		Kind:        "verify",
		WorkspaceID: "a",
		Generation:  new(d.Count("computer.generation")),
		CheckID:     "receipt",
	})
	for _, cleared := range []bool{false, true} {
		saved := editFolder(d, "a", func(w *document.Object) *document.Object {
			if cleared {
				return w.With("accessCheck", nil)
			}
			return w.Without("accessCheck")
		})
		state, err := settings.Read(saved)
		if err != nil {
			t.Fatal(err)
		}
		if checked(saved, state, *state.Folder("a"), "build") == cleared || checked(saved, state, *state.Folder("b"), "build") {
			t.Fatal("only a missing member on the verified folder inherits its check")
		}
	}
}
