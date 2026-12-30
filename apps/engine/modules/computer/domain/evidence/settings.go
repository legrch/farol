package evidence

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// CodeSettingsUnread is what the report says of settings nobody could read.
const CodeSettingsUnread = "SETTINGS_READ_FAILED"

// Settings is the settings document as it stands, or the code that says why
// there is none. Every value is read by its type, so that nothing nested under
// a known name leaves with it.
type Settings struct {
	Document *document.Object
	Code     string
}

var steps = []string{"chatgpt", "computer", "connect", "hosts", "verify"}

// Labels are the names the report gives the operations of the approved
// workspaces. Without a document there are none.
func (s Settings) Labels() []audit.Label {
	var labels []audit.Label
	for _, workspace := range s.workspaces() {
		if label, ok := audit.NewLabel(workspace.Text("workspaceId"), workspace.Text("label")); ok {
			labels = append(labels, label)
		}
	}
	return labels
}

func (s Settings) workspaces() []*document.Object {
	var out []*document.Object
	if s.Document == nil {
		return out
	}
	for _, each := range s.Document.List("computer.workspaces") {
		if workspace, ok := each.(*document.Object); ok {
			out = append(out, workspace)
		}
	}
	return out
}

func (s Settings) configuration() *document.Object {
	d := s.Document
	if d == nil {
		code := CodeSettingsUnread
		switch s.Code {
		case "CONFIG_RENAME_REQUIRED", "SETTINGS_CORRUPT", "SETTINGS_UNSAFE":
			code = s.Code
		}
		return object("status", "error", "error", code)
	}
	workspaces := s.workspaces()
	read, write, excluded := 0, 0, 0
	for _, workspace := range workspaces {
		switch workspace.Text("access") {
		case "read":
			read++
		case "write":
			write++
		}
		excluded += len(workspace.List("excludedPaths"))
	}
	setup := make([]any, 0, 2*len(steps))
	for _, step := range steps {
		at := "setup." + step + "."
		// The connect step is proven by the confirmation that ChatGPT called.
		verified := d.Get(at+"verified") != nil
		if step == "connect" {
			verified = document.Confirmed(d.At("connectors.secureMcp"))
		}
		setup = append(setup, step, object(
			"visited", d.Flag(at+"visited"), "skipped", d.Flag(at+"skipped"), "configured", d.Flag(at+"configured"),
			"reachable", d.Text(at+"reachable"), "verified", verified,
			"outcomeUnknown", d.Flag(at+"outcomeUnknown")))
	}
	return object("status", "ready", "revision", float64(d.Count("revision")),
		"general", object("openAtLaunch", d.Text("general.openAtLaunch"), "sidebarDefault", d.Text("general.sidebarDefault"),
			"activityDetail", d.Text("general.activityDetail")),
		"computer", object("generation", float64(d.Count("computer.generation")), "workspaceCount", float64(len(workspaces)),
			"readWorkspaceCount", float64(read), "writeWorkspaceCount", float64(write), "exclusionCount", float64(excluded)),
		"setup", object(setup...))
}

// verification is how far the native Agent is proven.
func (s Settings) verification() *document.Object {
	d := s.Document
	if d == nil {
		return object("status", "settings_unavailable", "evidence", nil)
	}
	proof := d.At("nativeHosts.codex.agentVerification")
	if proof == nil {
		status := "not_configured"
		switch {
		case d.Flag("setup.verify.outcomeUnknown"):
			status = "outcome_unknown"
		case d.Get("setup.verify.unavailable") != nil:
			status = "unavailable"
		case d.Get("setup.verify.needsAction") != nil:
			status = "needs_action"
		}
		return object("status", status, "evidence", nil)
	}
	status := "partial"
	if proof.Text("workspaceEnforcement") == "verified" && proof.Text("parentDelivery") == "acknowledged" &&
		proof.Text("resultRetention") == "durable" {
		status = "verified"
	}
	return object("status", status, "evidence", object(
		"model", proof.Text("model"), "transport", proof.Text("transport"), "authorityRole", proof.Text("authorityRole"),
		"lineage", "verified", "taskGrantContinuity", "verified",
		"boundedRunning", proof.Flag("boundedRunning"), "modelTurnsSubmitted", float64(proof.Count("modelTurnsSubmitted")),
		"fallbackAllowed", proof.Flag("fallbackAllowed"), "descendantCount", float64(proof.Count("descendantCount")),
		"resultRefProtocol", proof.Text("resultRefProtocol"), "resultRetention", proof.Text("resultRetention"),
		"parentDelivery", proof.Text("parentDelivery"), "workspaceEnforcement", proof.Text("workspaceEnforcement"),
		"verifiedAt", proof.Text("verifiedAt")))
}
