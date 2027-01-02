package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestAssessmentConnector(t *testing.T) {
	d := ready(t)
	const path = "connectors.secureMcp."
	for field, value := range map[string]any{
		"tunnelClient":                nil,
		"credential":                  "missing",
		"runtime.state":               "unreachable",
		"runtime.buildId":             anotherBuild,
		"runtime.computerGeneration":  3.0,
		"runtime.connectorGeneration": 2.0,
	} {
		got := Describe(d.With(path+field, value), runningBuild, nil)
		if got.RuntimeCurrent || !got.Confirmed || got.SelectedApp == "" {
			t.Error(field, got)
		}
	}
	for _, part := range []string{"confirmed", "chatgptApp"} {
		for _, change := range []*document.Object{d.Without(path + part), d.With(path+part+".tunnelId", "other"), d.With(path+part+".connectorGeneration", 2.0)} {
			a := Describe(change, runningBuild, nil)
			if !a.RuntimeCurrent || a.Confirmed != (part != "confirmed") || (a.SelectedApp != "") != (part != "chatgptApp") {
				t.Error(part, a)
			}
		}
	}
	if a := Describe(d.With("setup.connect.outcomeUnknown", true), runningBuild, nil); !a.RuntimeCurrent || !a.ConnectorUncertain || a.Recovery != nil || !a.Holds.Recovering {
		t.Fatal(a)
	}
}

func TestAssessmentFolderAndTaskProofs(t *testing.T) {
	d := ready(t)
	folder := d.List("computer.workspaces")[0].(*document.Object).With("access", "read")
	with := func(first *document.Object) *document.Object { return d.With("computer.workspaces", []any{first}) }
	id := folder.Text("workspaceId")
	for _, row := range []struct {
		doc     *document.Object
		checked bool
		read    bool
		task    bool
	}{
		{with(folder), true, true, true},
		{with(folder.Without("accessCheck")), true, true, true},
		{with(folder.With("accessCheck", nil)), false, false, true},
		{with(folder.Without("rootIdentity")), false, false, true},
		{with(folder.With("access", "write")), true, false, true},
		{with(folder.With("accessCheck.rootIdentity.inode", "99")), false, false, true},
		{with(folder).With("setup.computer.outcomeUnknown", true), false, false, true},
		{with(folder).With("setup.computer.verified.workspaceId", "other"), true, false, true},
		{with(folder).With("setup.computer.verified.configRevision", 3.0), true, false, true},
		{with(folder.Without("accessCheck")).With("setup.computer.verified.buildId", anotherBuild), false, false, true},
		{with(folder.Without("accessCheck")).With("setup.computer.reachable", "unknown"), false, false, true},
		{with(folder.Without("accessCheck")).With("setup.computer.verified.configRevision", 3.0), false, false, true},
		{with(folder).With("setup.chatgpt.verified", nil), true, false, false},
		{with(folder).With("setup.chatgpt.outcomeUnknown", true), true, false, false},
		{with(folder).With("setup.chatgpt.configured", false), true, true, false},
		{with(folder).With("setup.chatgpt.reachable", "unknown"), true, true, false},
	} {
		got := Describe(row.doc, runningBuild, nil)
		if got.TaskReady != row.task || len(got.Folders) != 1 || got.Folders[0] != (FolderAssessment{id, row.checked, row.read}) {
			t.Errorf("want %v %v %v, got %+v", row.checked, row.read, row.task, got)
		}
	}
	second := folder.With("workspaceId", "other")
	rows := Describe(d.With("computer.workspaces", []any{second, folder}), runningBuild, nil).Folders
	if len(rows) != 2 || rows[0] != (FolderAssessment{"other", true, false}) || rows[1] != (FolderAssessment{id, true, true}) {
		t.Fatal(rows)
	}
}

func TestAssessmentHoldsAndFence(t *testing.T) {
	d := ready(t)
	edit := document.New(document.Pair{
		Key:   "workspaceId",
		Value: d.Text("setup.computer.verified.workspaceId"),
	})
	runtime := "connectors.secureMcp.runtime"
	fence := d.With(runtime, nil).With("setup.connect.outcomeUnknown", true)
	shared := SavedHolds{
		Ordinary:   true,
		Recovering: true,
		Checking:   true,
	}
	for label, row := range map[string]struct {
		doc  *document.Object
		want SavedHolds
	}{
		"chat": {d.With("setup.chatgpt.outcomeUnknown", true), SavedHolds{Chat: true}},
		"file": {d.With("setup.computer.outcomeUnknown", true), SavedHolds{
			Ordinary:   true,
			Recovering: true,
		}},
		"hosts":   {d.With("setup.hosts.outcomeUnknown", true), shared},
		"verify":  {d.With("setup.verify.outcomeUnknown", true), shared},
		"pending": {d.With("computer.pendingEdit", edit), shared},
		"removed": {d.With("computer.pendingEdit", edit.With("workspaceId", "removed")), SavedHolds{}},
		"runtime": {d.With(runtime+".state", "outcome_unknown"), shared},
		"key": {fence, SavedHolds{
			Ordinary: true,
			Checking: true,
		}},
		"both": {fence.With("setup.computer.outcomeUnknown", true), shared},
	} {
		if got := Describe(row.doc, runningBuild, nil).Holds; got != row.want {
			t.Error(label, got)
		}
	}
	tunnel := "tunnel_next"
	bare := &connector.KeyRecovery{
		Generation: 3,
		Revision:   11,
	}
	complete := &connector.KeyRecovery{
		Generation: 3,
		Revision:   11,
		TunnelID:   &tunnel,
	}
	for _, held := range []*connector.KeyRecovery{nil, bare, complete, {
		Generation: 4,
		Revision:   11,
		TunnelID:   &tunnel,
	}, {
		Generation: 3,
		Revision:   12,
		TunnelID:   &tunnel,
	}} {
		want := bare
		if held == complete {
			want = complete
		}
		if got := Describe(fence, runningBuild, held).Recovery; !got.Same(want) || Describe(d, runningBuild, held).Recovery != nil {
			t.Error(held, got)
		}
	}
}

func TestAnUnreadDocumentOffersNoTask(t *testing.T) {
	d := ready(t)
	folder := d.List("computer.workspaces")[0].(*document.Object).With("access", "read")
	before := Describe(d.With("computer.workspaces", []any{folder}), runningBuild, nil)
	got := before.Unread()
	if got.TaskReady || got.Folders[0].ReadCandidate || !got.Folders[0].Checked || !got.Confirmed {
		t.Fatal(got)
	}
	if !before.TaskReady || !before.Folders[0].ReadCandidate {
		t.Fatal("changed the assessment it was made from", before)
	}
}
