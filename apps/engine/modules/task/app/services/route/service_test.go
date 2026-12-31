package route

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
)

const (
	folderID  = "00000000-0000-4000-8000-000000000001"
	projectID = "00000000-0000-4000-8000-000000000003"
	threadID  = "00000000-0000-4000-8000-000000000004"
	writer    = "/fixture/writer"
	project   = "/fixture/project"
	common    = "/fixture/project/.git"
	home      = "/fixture/codex-home"
)

var clock = time.Date(2026, 12, 27, 10, 0, 0, 123456789, time.UTC)

func sha(letter string) string { return strings.Repeat(letter, 64) }

// world is every port over one saved document, with what each was asked.
type world struct {
	t     *testing.T
	facts map[string]any
	asked []string
	// on runs as the named call begins.
	on       map[string]func()
	failures map[string]error

	revision uint64
	admits   string
	model    string
	probed   codex.Probed
	listed   []codex.Project
	thread   codex.Thread
	folders  map[string]task.Root
	saved    []peer.Route
	over     uint64
	answer   peer.RouteAnswer
	host     client.CodexHost
	selected codex.Selected
}

func (w *world) reached(call string) error {
	w.asked = append(w.asked, call)
	if run := w.on[call]; run != nil {
		run()
	}
	return w.failures[call]
}

func (w *world) Facts(context.Context) (peer.RouteFacts, error) {
	raw, err := json.Marshal(w.facts)
	if err != nil {
		w.t.Fatal(err)
	}
	// What was read is of the moment before anything that a test does here.
	read := peer.RouteFacts{Revision: w.revision, Settings: raw}
	return read, w.reached("facts")
}
func (w *world) Admits(context.Context) (string, error) { return w.admits, w.reached("admits") }
func (w *world) Record(_ context.Context, route peer.Route, revision uint64) (peer.RouteAnswer, error) {
	w.saved, w.over = append(w.saved, route), revision
	return w.answer, w.reached("record")
}
func (w *world) Clear(context.Context) (peer.RouteAnswer, error) {
	return w.answer, w.reached("clear")
}
func (w *world) ResolveTaskSourceModel(context.Context, []byte) (capability.TaskSourceModelResolution, error) {
	return capability.TaskSourceModelResolution{Status: w.model}, w.reached("model")
}
func (w *world) Measure(path string) (task.Root, error) {
	root, there := w.folders[path]
	if !there {
		return task.Root{}, domain.ErrIdentity
	}
	root.GitCommonDirectory = ""
	return root, nil
}
func (w *world) Shares(_ context.Context, root task.Root) error {
	if err := w.reached("shares " + root.Path); err != nil {
		return err
	}
	if w.folders[root.Path] != root {
		return domain.ErrIdentity
	}
	return nil
}
func (w *world) Probe(_ context.Context, selected codex.Selected) (codex.Probed, error) {
	w.selected = selected
	return w.probed, w.reached("probe " + selected.Path)
}
func (w *world) Attach(_ context.Context, host client.CodexHost) (client.CodexConnection, error) {
	w.host = host
	if err := w.reached("attach"); err != nil {
		return nil, err
	}
	return w, nil
}
func (w *world) Projects(context.Context) ([]codex.Project, error) {
	return w.listed, w.reached("projects")
}
func (w *world) Models(context.Context) ([]codex.RuntimeModel, error) { return nil, nil }

func (w *world) Repository(context.Context, string) (task.Root, error) { return task.Root{}, nil }

func (w *world) Thread(context.Context, string) (codex.Thread, error) {
	return w.thread, w.reached("thread")
}
func (w *world) Same(context.Context) error { return w.reached("same") }
func (w *world) Close() error               { return w.reached("close") }

func open(t *testing.T) (*Service, *world) {
	t.Helper()
	local := map[string]any{"executableSha256": sha("a"), "schemaSha256": sha("b"), "buildId": sha("9"), "verifiedAt": "2026-12-27T09:00:00.000Z"}
	witness := func(contract map[string]any) map[string]any {
		return map[string]any{"executablePath": "/fixture/codex", "executableSha256": sha("a"), "baseSchemaSha256": sha("b"), "status": "supported", "contract": contract}
	}
	facts := map[string]any{"status": "parsed", "tasks": map[string]any{},
		"nativeHosts": map[string]any{"generation": "7", "route": nil, "host": map[string]any{
			"executablePath": "/fixture/codex", "executableSha256": sha("a"), "version": "0.153.4", "protocol": codex.Protocol, "schemaSha256": sha("b"),
			"verifiedAt": "2026-12-27T09:00:00.000Z", "localVerification": local, "liveVerification": nil, "agentVerification": nil,
			"taskSource": map[string]any{"hostGeneration": 7, "localVerification": local, "evidence": map[string]any{
				"handoff":  witness(map[string]any{"version": "0.153.4", "protocol": codex.Protocol, "schemaSha256": sha("c"), "projectBoundCreateStatus": true}),
				"followup": witness(map[string]any{"kind": codex.FollowupKind, "protocol": codex.Protocol, "baseSchemaSha256": sha("c"), "schemaSha256": sha("d")})}}}},
		"computer": map[string]any{"computerId": "00000000-0000-4000-8000-000000000002", "generation": "11", "workspaces": []any{map[string]any{
			"workspaceId": folderID, "root": writer, "access": "write", "rootIdentity": map[string]any{"device": "1", "inode": "2"},
			"gitMetadata":   map[string]any{"gitDirectory": common + "/worktrees/writer", "commonDirectory": common},
			"excludedPaths": []any{}, "gitHistoryApproved": true}}},
		"setup": map[string]any{"verified": map[string]any{"profile": "p", "configRevision": 11, "workspaceId": folderID, "runtimeGeneration": "r", "buildId": sha("9"), "protocol": "p", "verifiedAt": "2026-12-27T09:00:00.000Z"},
			"reachable": "reachable", "outcomeUnknown": false}}
	w := &world{t: t, facts: facts, on: map[string]func(){}, failures: map[string]error{}, revision: 5, model: "ready",
		probed: codex.Probed{Path: "/fixture/codex", SHA256: sha("a"), Version: "0.153.4", Protocol: codex.Protocol, SchemaSHA256: sha("b"),
			Handoff: codex.Witness{BaseSchemaSHA256: sha("b"), SchemaSHA256: sha("c")}},
		listed: []codex.Project{{ID: projectID, Roots: []string{"/fixture/other", project}}},
		thread: codex.Thread{ID: threadID, ProjectID: projectID, Directory: writer},
		folders: map[string]task.Root{
			writer:           {Path: writer, Device: "5", Inode: "10", GitCommonDirectory: common},
			project:          {Path: project, Device: "5", Inode: "11", GitCommonDirectory: common},
			"/fixture/other": {Path: "/fixture/other", Device: "5", Inode: "12", GitCommonDirectory: "/fixture/other/.git"}},
		answer: peer.RouteAnswer{Status: task.RouteDone}}
	return New(Deps{Settings: w, Decoder: settings.JSONDecoder{}, Models: w, Folders: w, Probe: w, Connections: w,
		Home: home, Now: func() time.Time { return clock }, WithTimeout: context.WithTimeout}), w
}

func chosen() ApproveCommand {
	return ApproveCommand{codex.Choice{WorkspaceID: folderID, ProjectID: projectID, Sandbox: codex.ReadOnly}}
}

func approve(t *testing.T, s *Service, command ApproveCommand) *ApproveResult {
	t.Helper()
	result, err := s.Approve(context.Background(), command)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestOneApprovalAtATime(t *testing.T) {
	s, w := open(t)
	var approval *ApproveResult
	w.on["same"] = func() { approval, _ = s.Approve(context.Background(), chosen()) }
	if first := approve(t, s, chosen()); first.Status != Done {
		t.Fatal(first)
	}
	if approval.Outcome != refused(codex.ChangeInProgress) || len(w.saved) != 1 {
		t.Error(approval, w.asked)
	}
	if after := approve(t, s, chosen()); after.Status != Done {
		t.Error("the lane was not left: ", after)
	}
}

// An approval that has not read the settings holds nothing: one that is under way
// can never read what a clear has left behind.
func TestAnApprovalReadsBeforeItIsUnderWay(t *testing.T) {
	s, w := open(t)
	var other *ApproveResult
	w.on["facts"] = func() {
		delete(w.on, "facts")
		other = approve(t, s, chosen())
	}
	if first := approve(t, s, chosen()); first.Status != Done || other.Status != Done || len(w.saved) != 2 {
		t.Error(first, other, w.asked)
	}
}

// Whenever the route is cleared, an approval that began before is offered over the
// settings that were there before, which their owner refuses.
func TestAClearIsNotHeldOffAndEndsAnApproval(t *testing.T) {
	for _, during := range []string{"facts", "admits", "model", "same", "close"} {
		s, w := open(t)
		var revocation *RevokeResult
		w.on["clear"] = func() { w.revision++ }
		w.on[during] = func() { revocation, _ = s.Revoke(context.Background(), RevokeCommand{}) }
		approve(t, s, chosen())
		if revocation.Outcome != (Outcome{Status: Done}) || len(w.saved) != 1 || w.over != 5 || w.revision != 6 {
			t.Error(during, revocation, w.over, w.asked)
		}
	}
}

// Only an answer that says so is a save; every other one may be one.
func TestALostAnswerIsNeverASave(t *testing.T) {
	lost := Outcome{Status: Unknown, Code: codex.SettingsUnsaved}
	for name, row := range map[string]struct {
		answer peer.RouteAnswer
		failed error
		want   Outcome
	}{
		"saved":             {peer.RouteAnswer{Status: task.RouteDone}, nil, Outcome{Status: Done}},
		"saved with a word": {peer.RouteAnswer{Status: task.RouteDone, Code: "X"}, nil, Outcome{Status: Done, Code: "X"}},
		"refused":           {peer.RouteAnswer{Status: task.RouteRefused, Code: codex.InputInvalid}, nil, refused(codex.InputInvalid)},
		"unknown":           {peer.RouteAnswer{Status: task.RouteUnknown, Code: "X"}, nil, Outcome{Status: Unknown, Code: "X"}},
		"unknown, silent":   {peer.RouteAnswer{Status: task.RouteUnknown}, nil, lost},
		"no status":         {peer.RouteAnswer{}, nil, lost},
		"an error":          {peer.RouteAnswer{Status: task.RouteDone}, errors.New("lost"), lost},
	} {
		s, w := open(t)
		w.answer, w.failures["record"], w.failures["clear"] = row.answer, row.failed, row.failed
		approved := approve(t, s, chosen())
		if approved.Outcome != row.want || (approved.ProjectID != "") != (row.want.Status == Done) || len(w.saved) != 1 {
			t.Error(name, approved, len(w.saved))
		}
		revoked, err := s.Revoke(context.Background(), RevokeCommand{})
		if err != nil || revoked.Outcome != row.want {
			t.Error(name, revoked, err)
		}
	}
}
