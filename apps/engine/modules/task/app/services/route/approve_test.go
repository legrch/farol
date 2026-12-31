package route

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestApproveDerivesEverythingButTheChoice(t *testing.T) {
	s, w := open(t)
	command := chosen()
	command.ThreadID, command.TurnID, command.Sandbox = threadID, "turn-1", codex.WorkspaceWrite
	at := clock.Truncate(time.Millisecond)
	want := peer.Route{Transport: "codex-shared-proxy/v1", SocketPath: home + "/app-server-control/app-server-control.sock", ExpectedCodexHome: home,
		WorkspaceID: folderID, ProjectID: projectID, ThreadID: threadID, TurnID: "turn-1", Project: w.folders[project], Writer: w.folders[writer],
		Sandbox: "workspace-write", ApprovalPolicy: "on-request", ComputerGeneration: 11, HostGeneration: 7,
		ApprovedAtMillis: at.UnixMilli(), ExpiresAtMillis: at.UnixMilli() + 12*60*60*1000}
	got := approve(t, s, command)
	if got.Outcome != (Outcome{Status: Done}) || got.ProjectID != projectID || got.ProjectRoot != project || !got.ExpiresAt.Equal(at.Add(12*time.Hour)) {
		t.Errorf("%+v", got)
	}
	if !reflect.DeepEqual(w.saved, []peer.Route{want}) || w.over != 5 {
		t.Errorf("saved %+v over %d", w.saved, w.over)
	}
	if w.host != (client.CodexHost{Executable: "/fixture/codex", SHA256: sha("a"), Socket: want.SocketPath, Home: home}) {
		t.Errorf("attached to %+v", w.host)
	}
	// The proxy has ended, and the folders were looked at again, before the save.
	if tail := w.asked[len(w.asked)-5:]; !slices.Equal(tail, []string{"same", "close", "shares " + writer, "shares " + project, "record"}) {
		t.Error(w.asked)
	}
	if again := approve(t, s, command); again.Outcome != got.Outcome || len(w.saved) != 2 || w.saved[1] != w.saved[0] {
		t.Error("the same command again: ", again)
	}
}

func TestApproveFollowsTheProjectOfAThread(t *testing.T) {
	s, w := open(t)
	command := chosen()
	command.ProjectID, command.ThreadID = "", threadID
	if got := approve(t, s, command); got.Status != Done || w.saved[0].ProjectID != projectID || w.saved[0].ThreadID != threadID {
		t.Error(got, w.saved)
	}
	// The approved folder itself is the project's root where it is one of them.
	w.listed[0].Roots = []string{project, writer}
	if got := approve(t, s, command); got.ProjectRoot != writer {
		t.Error(got)
	}
}

func TestApproveRefusals(t *testing.T) {
	folder := func(w *world) map[string]any {
		return w.facts["computer"].(map[string]any)["workspaces"].([]any)[0].(map[string]any)
	}
	host := func(w *world) map[string]any {
		return w.facts["nativeHosts"].(map[string]any)["host"].(map[string]any)
	}
	verified := func(w *world) map[string]any {
		return w.facts["setup"].(map[string]any)["verified"].(map[string]any)
	}
	moved := func(w *world, call, path string) {
		w.on[call] = func() { root := w.folders[path]; root.Inode = "99"; w.folders[path] = root }
	}
	fails := func(call, code string) func(*world, *ApproveCommand) {
		return func(w *world, _ *ApproveCommand) {
			w.failures[call] = &domain.CodexFailure{Code: code, Detail: "detail"}
		}
	}
	type row struct {
		change func(*world, *ApproveCommand)
		want   domain.CodexFailure
		// last is the last call that was still made.
		last string
	}
	rows := map[string]row{
		"no choice":              {func(_ *world, c *ApproveCommand) { c.ProjectID = "" }, domain.CodexFailure{Code: "SETTINGS_INPUT_INVALID"}, ""},
		"a connector runs":       {func(w *world, _ *ApproveCommand) { w.admits = "CONNECTOR_STOP_REQUIRED" }, domain.CodexFailure{Code: "CONNECTOR_STOP_REQUIRED"}, "admits"},
		"no admission":           {func(w *world, _ *ApproveCommand) { w.failures["admits"] = errors.New("x") }, domain.CodexFailure{Code: "SETTINGS_UNAVAILABLE"}, "admits"},
		"no settings":            {func(w *world, _ *ApproveCommand) { w.failures["facts"] = errors.New("x") }, domain.CodexFailure{Code: "SETTINGS_UNAVAILABLE"}, "facts"},
		"unreadable settings":    {func(w *world, _ *ApproveCommand) { delete(w.facts, "computer") }, domain.CodexFailure{Code: "SETTINGS_UNAVAILABLE"}, "admits"},
		"no model":               {func(w *world, _ *ApproveCommand) { w.model = "model-missing" }, *codex.RefuseRoute("model_policy"), "model"},
		"an unread model":        {func(w *world, _ *ApproveCommand) { w.failures["model"] = errors.New("x") }, *codex.RefuseRoute("model_policy"), "model"},
		"no Codex":               {func(w *world, _ *ApproveCommand) { w.facts["nativeHosts"].(map[string]any)["host"] = nil }, domain.CodexFailure{Code: "CODEX_HOST_NOT_CONFIGURED"}, "model"},
		"an unverified Codex":    {func(w *world, _ *ApproveCommand) { host(w)["localVerification"] = nil }, domain.CodexFailure{Code: "CODEX_HOST_NOT_CONFIGURED"}, "model"},
		"another folder":         {func(_ *world, c *ApproveCommand) { c.WorkspaceID = projectID }, *codex.RefuseRoute("workspace_identity"), "model"},
		"a folder not measured":  {func(w *world, _ *ApproveCommand) { folder(w)["rootIdentity"] = nil }, *codex.RefuseRoute("workspace_identity"), "model"},
		"a folder without Git":   {func(w *world, _ *ApproveCommand) { folder(w)["gitMetadata"] = nil }, *codex.RefuseRoute("workspace_identity"), "model"},
		"a folder not verified":  {func(w *world, _ *ApproveCommand) { verified(w)["workspaceId"] = projectID }, *codex.RefuseRoute("workspace_identity"), "model"},
		"verified before":        {func(w *world, _ *ApproveCommand) { verified(w)["configRevision"] = 10 }, *codex.RefuseRoute("workspace_identity"), "model"},
		"writing in a read one":  {func(w *world, c *ApproveCommand) { folder(w)["access"] = "read"; c.Sandbox = "workspace-write" }, *codex.RefuseRoute("workspace_identity"), "model"},
		"history not approved":   {func(w *world, _ *ApproveCommand) { folder(w)["gitHistoryApproved"] = false }, *codex.RefuseRoute("git_history"), "model"},
		"history never approved": {func(w *world, _ *ApproveCommand) { folder(w)["gitHistoryApproved"] = nil }, *codex.RefuseRoute("git_history"), "model"},
		"excluded paths": {func(w *world, _ *ApproveCommand) {
			folder(w)["excludedPaths"] = []any{"/Shop/customers"}
			folder(w)["gitHistoryApproved"] = false
			verified(w)["configRevision"] = 10
		}, *codex.RefuseRoute(`This agent cannot keep the excluded folder "customers" private.`), "model"},
		"a linked folder": {func(w *world, _ *ApproveCommand) { delete(w.folders, writer) }, *codex.RefuseRoute("workspace_identity"), "model"},
		"another repository": {func(w *world, _ *ApproveCommand) {
			w.folders[writer] = task.Root{Path: writer, Device: "5", Inode: "10", GitCommonDirectory: "/else"}
		}, *codex.RefuseRoute("git_identity"), "shares " + writer},
		"a proof of another generation": {func(w *world, _ *ApproveCommand) { host(w)["taskSource"].(map[string]any)["hostGeneration"] = 6 }, domain.CodexFailure{Code: "CODEX_HOST_RECHECK_REQUIRED"}, "shares " + writer},
		"no Task source":                {func(w *world, _ *ApproveCommand) { host(w)["taskSource"] = nil }, domain.CodexFailure{Code: "CODEX_HOST_RECHECK_REQUIRED"}, "shares " + writer},
		"a Codex that fails":            {fails("probe /fixture/codex", codex.Incompatible), domain.CodexFailure{Code: "CODEX_HOST_INCOMPATIBLE", Detail: "detail"}, "probe /fixture/codex"},
		"a replaced Codex":              {fails("probe /fixture/codex", codex.HostRecheck), domain.CodexFailure{Code: "CODEX_HOST_RECHECK_REQUIRED", Detail: "detail"}, "probe /fixture/codex"},
		"an updated Codex":              {func(w *world, _ *ApproveCommand) { w.probed.SHA256 = sha("e") }, domain.CodexFailure{Code: "CODEX_HOST_RECHECK_REQUIRED"}, "probe /fixture/codex"},
		"a wrong version":               {func(w *world, _ *ApproveCommand) { w.probed.Version = "0.153.5" }, domain.CodexFailure{Code: "CODEX_HOST_RECHECK_REQUIRED"}, "probe /fixture/codex"},
		"replaced while it was read":    {func(w *world, _ *ApproveCommand) { w.probed.Handoff = codex.Witness{Code: codex.TaskSourceChanged} }, domain.CodexFailure{Code: "CODEX_HOST_RECHECK_REQUIRED"}, "probe /fixture/codex"},
		"a thread not answered": {func(w *world, c *ApproveCommand) {
			c.ThreadID = threadID
			fails("thread", codex.ObservationRefused)(w, c)
		}, domain.CodexFailure{Code: "CODEX_TASK_OBSERVATION_REFUSED", Detail: "detail"}, "close"},
		"a thread elsewhere":          {func(w *world, c *ApproveCommand) { c.ThreadID = threadID; w.thread.Directory = project }, domain.CodexFailure{Code: "CODEX_TASK_OBSERVATION_REFUSED"}, "close"},
		"a thread of another project": {func(w *world, c *ApproveCommand) { c.ThreadID = threadID; w.thread.ProjectID = folderID }, domain.CodexFailure{Code: "CODEX_TASK_OBSERVATION_REFUSED"}, "close"},
		"another thread":              {func(w *world, c *ApproveCommand) { c.ThreadID = threadID; w.thread.ID = "x" }, domain.CodexFailure{Code: "CODEX_TASK_OBSERVATION_REFUSED"}, "close"},
		"a project that is not saved": {func(w *world, c *ApproveCommand) {
			c.ProjectID, c.ThreadID = "", threadID
			w.thread.ProjectID = "local"
		}, *codex.RefuseRoute("project_catalogue"), "close"},
		"no such project": {func(w *world, _ *ApproveCommand) { w.listed[0].ID = folderID }, *codex.RefuseRoute("project_catalogue"), "close"},
		"a root of two projects": {func(w *world, _ *ApproveCommand) {
			w.listed = []codex.Project{{ID: projectID, Roots: []string{project}}, {ID: folderID, Roots: []string{project}}}
		}, *codex.RefuseRoute("project_catalogue"), "close"},
		"a linked project root":             {func(w *world, _ *ApproveCommand) { delete(w.folders, project); w.listed[0].Roots = []string{project} }, *codex.RefuseRoute("project_root"), "close"},
		"a project outside the folder":      {func(w *world, _ *ApproveCommand) { w.listed[0].Roots = []string{"/fixture/other"} }, *codex.RefuseRoute("git_identity"), "close"},
		"the folder replaced meanwhile":     {func(w *world, _ *ApproveCommand) { moved(w, "projects", writer) }, *codex.RefuseRoute("workspace_identity"), "shares " + writer},
		"the project replaced meanwhile":    {func(w *world, _ *ApproveCommand) { moved(w, "same", project) }, *codex.RefuseRoute("project_root"), "shares " + project},
		"the socket replaced meanwhile":     {fails("same", codex.SocketInvalid), domain.CodexFailure{Code: "CODEX_SHARED_SOCKET_INVALID_TARGET", Detail: "detail"}, "close"},
		"a proxy that was not seen to end":  {func(w *world, _ *ApproveCommand) { w.failures["close"] = domain.ErrUnknown }, domain.CodexFailure{Code: "CODEX_TASK_ROUTE_UNAVAILABLE"}, "close"},
		"an unlisted catalogue":             {fails("projects", codex.ProxyRPCError), domain.CodexFailure{Code: "CODEX_SHARED_PROXY_RPC_ERROR", Detail: "detail"}, "close"},
		"a failure that is no code of ours": {func(w *world, _ *ApproveCommand) { w.failures["attach"] = errors.New("private") }, domain.CodexFailure{Code: "CODEX_TASK_ROUTE_UNAVAILABLE"}, "attach"},
	}
	for _, code := range []string{codex.SocketNotFound, codex.SocketAccessDenied, codex.SocketAlias, codex.SocketInvalid, codex.SocketUnchecked, codex.ProxyLaunchFailed,
		codex.ProxyPipeFailed, codex.ProxyExited, codex.ProxyTimeout, codex.ProxyInvalidIdentity, codex.ProxyProtocolError, codex.ProxyRPCError, codex.RouteUnavailable} {
		rows["attach "+code] = row{fails("attach", code), domain.CodexFailure{Code: code, Detail: "detail"}, "attach"}
	}
	for name, row := range rows {
		s, w := open(t)
		command := chosen()
		row.change(w, &command)
		got := approve(t, s, command)
		if got.Outcome != (Outcome{Status: Refused, Code: row.want.Code, Detail: row.want.Detail}) || len(w.saved) != 0 || got.ProjectID != "" {
			t.Errorf("%s: %+v", name, got)
		}
		last := ""
		if len(w.asked) > 0 {
			last = w.asked[len(w.asked)-1]
		}
		if last != row.last {
			t.Errorf("%s ended at %q of %v", name, last, w.asked)
		}
	}
}

// A change of the settings while Codex was asked is refused by their owner, who
// is told the revision that was proven.
func TestApproveIsOverTheRevisionItRead(t *testing.T) {
	s, w := open(t)
	w.on["probe /fixture/codex"] = func() { w.revision = 6 }
	w.answer = peer.RouteAnswer{Status: task.RouteRefused, Code: codex.InputInvalid}
	if got := approve(t, s, chosen()); got.Outcome != refused(codex.InputInvalid) || w.over != 5 {
		t.Error(got, w.over)
	}
}

func TestACancelledApprovalSavesNothing(t *testing.T) {
	for _, call := range []string{"admits", "facts", "probe /fixture/codex", "attach", "same", "close", "shares " + project} {
		s, w := open(t)
		ctx, cancel := context.WithCancel(context.Background())
		w.on[call] = cancel
		got, err := s.Approve(ctx, chosen())
		if err != nil || got.Outcome != refused(codex.RouteUnavailable) || len(w.saved) != 0 {
			t.Error(call, got, err)
		}
		if slices.Contains(w.asked, "attach") && !slices.Contains(w.asked, "close") {
			t.Error(call, " left the proxy: ", w.asked)
		}
	}
}

// What takes longer than the budget is refused as well, and saves nothing. The
// first look at the settings is part of it.
func TestApproveIsBounded(t *testing.T) {
	s, w := open(t)
	var checking context.Context
	s.d.WithTimeout = func(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
		if d != budget || len(w.asked) != 0 {
			t.Error("bounded by ", d, " after ", w.asked)
		}
		bounded, cancel := context.WithCancel(ctx)
		checking, w.on["facts"] = bounded, cancel
		return bounded, cancel
	}
	got := approve(t, s, chosen())
	if got.Outcome != refused(codex.RouteUnavailable) || checking.Err() == nil || !slices.Equal(w.asked, []string{"facts", "admits"}) {
		t.Error(got, w.asked)
	}
}
