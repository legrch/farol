package handoff

import (
	"strings"
	"testing"
	"time"

	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestACatalogueIsTheProjectOfTheGrant(t *testing.T) {
	project := &handoffsvc.Project{ProjectID: "project", WorkspaceID: "workspace", Folder: "/fixture/\xffproject", Provider: task.Codex, Model: "model",
		Sandbox: "read-only", ApprovalPolicy: "untrusted", ExpiresAt: time.Unix(2000, 5).In(time.FixedZone("east", 3600)), See: true}
	tasks := &scripted{catalogued: &handoffsvc.CatalogueResult{Project: project}}
	ask := func() string {
		out := call(t, methods(tasks), "task.handoff.catalogue", "", struct{}{}, nil)
		if out.Status != "ok" || out.Code != "" {
			t.Fatal(out.Status, out.Code)
		}
		return string(out.Data)
	}
	want := `{"projects":[{"projectId":"project","workspaceId":"workspace","folder":"/fixture/�project","provider":"codex","model":"model","sandbox":"read-only",` +
		`"approvalPolicy":"untrusted","expiresAt":"1970-01-01T00:33:20.000000005Z","see":true,"control":false,` +
		`"capabilities":{"create":false,"continue":false,"resume":false,"message":false,"cancel":false}}]}`
	if got := ask(); got != want {
		t.Fatal(got)
	}
	project.Revision, project.Control, project.Capabilities = head, true, task.Capabilities{Create: true, Continue: true, Resume: true, Message: true, Cancel: true}
	if got := ask(); !strings.Contains(got, `"folder":"/fixture/�project","revision":"`+head+`","provider"`) || !strings.Contains(got, `"see":true,"control":true,"capabilities":{"create":true,"continue":true,"resume":true,"message":true,"cancel":true}`) {
		t.Fatal(got)
	}
	// A policy that the wire does not name is not told.
	project.ApprovalPolicy = "never"
	said(t, call(t, methods(tasks), "task.handoff.catalogue", "", struct{}{}, nil), "unknown", "TASK_OUTCOME_UNKNOWN")
	// An empty catalogue names its list, never null, and why it is empty.
	tasks.catalogued = &handoffsvc.CatalogueResult{Reason: task.ErrUnsupported.Error()}
	if got := ask(); got != `{"projects":[],"reason":"TASK_CAPABILITY_UNAVAILABLE"}` {
		t.Fatal(got)
	}
	// A reason is not told beside a project.
	project.ApprovalPolicy = "untrusted"
	tasks.catalogued = &handoffsvc.CatalogueResult{Project: project, Reason: task.ErrUnsupported.Error()}
	if got := ask(); strings.Contains(got, `"reason"`) {
		t.Fatal(got)
	}
}
