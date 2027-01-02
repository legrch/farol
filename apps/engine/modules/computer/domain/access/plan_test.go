package access

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Saved settings and synthetic measurements only. No process or disk is opened.
func fixture(t *testing.T, ids ...string) (*document.Object, Request) {
	t.Helper()
	d, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	list := []any{}
	for _, id := range ids {
		w := document.New().With("workspaceId", id).With("root", "/"+id).With("label", id).With("access", "read").
			With("excludedPaths", []any{}).With("rootIdentity", document.New().With("device", "1").With("inode", "2"))
		list = append(list, w)
	}
	d = d.With("computer.workspaces", list)
	return d, Request{
		OperationID:         "operation",
		WorkspaceID:         ids[0],
		FolderIDs:           ids,
		BuildID:             "build",
		Generation:          1,
		ConnectorGeneration: 1,
		Credential:          "missing",
	}
}

func TestCommandChoices(t *testing.T) {
	d, _ := fixture(t, "a")
	if d.Text("computer.commands") != "none" || !slices.Equal(Describe(d).CommandChoices, []string{"none", "workspace", "full"}) {
		t.Fatal("default or command choices changed")
	}
	for _, held := range []*document.Object{d.With("computer.workspaces", []any{}), d.With("setup.connect.outcomeUnknown", true)} {
		if !slices.Equal(Describe(held.With("computer.commands", "full")).CommandChoices, []string{"none"}) {
			t.Fatal("only withdrawal is available without a current guide")
		}
	}
}

func TestCurrentFolderSet(t *testing.T) {
	d, req := fixture(t, "a", "b")
	d = d.With("computer.commands", "workspace").With("computer.filePolicy", "approved-roots-v1")
	d = editFolder(d, "a", func(w *document.Object) *document.Object { return w.With("gitHistoryApproved", true) })
	req.NewlyAdded, req.WorkspaceID = true, "b"
	if Describe(d).CommandsReady || !commandsReady(d, folders(d), req) {
		t.Fatal("only the addition may inherit the earlier grants")
	}
	d = editFolder(d, "b", func(w *document.Object) *document.Object {
		return w.Without("rootIdentity").With("excludedPaths", []any{"ignored"}).With("gitHistoryApproved", true)
	})
	if !Describe(d).CommandsReady || Describe(d.With("computer.filePolicy", "")).CommandsReady || Describe(d.With("computer.commands", "verification")).CommandsReady {
		t.Fatal("workspace commands need the current policy and every Git approval")
	}
	list := d.List("computer.workspaces")
	for n := 1; n <= 34; n++ {
		set := Describe(d.With("computer.workspaces", list))
		if !reflect.DeepEqual(set, FolderSet{
			CommandChoices: []string{"none", "workspace", "full"},
			Identified:     uint32(n),
			Exclusions:     uint32(n - 1),
			FolderLimit:    32,
			ExclusionLimit: 32,
			AddLimit:       32,
			CommandsReady:  true,
		}) {
			t.Fatal(n, set)
		}
		list = append(list, list[0].(*document.Object).With("excludedPaths", []any{"path"}))
	}
}

func editFolder(d *document.Object, id string, change func(*document.Object) *document.Object) *document.Object {
	list := d.List("computer.workspaces")
	for i, member := range list {
		w := member.(*document.Object)
		if w.Text("workspaceId") == id {
			list[i] = change(w)
		}
	}
	return d.With("computer.workspaces", list)
}

func active(d *document.Object, req *Request) *document.Object {
	req.Credential, req.ExecutableSHA256, req.TunnelID = "stored", "digest", "tunnel"
	return d.With(mcp+".credential", "stored").With(mcp+".tunnelId", "tunnel").
		With(mcp+".tunnelClient", document.New().With("executableSha256", "digest"))
}

func running(d *document.Object, id string) *document.Object {
	runtime := document.New().With("state", "ready").With("runtimeGeneration", id).With("buildId", "build").
		With("computerGeneration", d.Count("computer.generation")).With("connectorGeneration", d.Count(mcp+".generation"))
	return d.With(mcp+".runtime", runtime)
}

func begin(t *testing.T, d *document.Object, r Request, owed bool) *Plan {
	t.Helper()
	p, state := New(r, "build", d, owed)
	if state != "" {
		t.Fatal(state)
	}
	return p
}

func TestAdmission(t *testing.T) {
	d, r := fixture(t, "b", "a")
	d = active(d, &r)
	r.FolderIDs = []string{"a", "b"}
	r.SelectedApp = "chosen"
	d = d.With(mcp+".chatgptApp", document.New().With("name", "chosen").With("connectorGeneration", 1.0).With("tunnelId", "tunnel"))
	for _, tc := range []struct {
		name string
		doc  *document.Object
		want string
	}{
		{"sorted", d, ""},
		{"missing", nil, "unknown"},
		{"different folder", d.With("computer.workspaces", []any{settingsFolder(d, "a")}), "changed"},
		{"generation", d.With("computer.generation", 2.0), "changed"},
		{"connector", d.With(mcp+".generation", 2.0), "changed"},
		{"app", d.With(mcp+".chatgptApp.name", "another"), "changed"},
		{"tunnel", d.With(mcp+".tunnelId", "other"), "changed"},
		{"credential", d.With(mcp+".credential", "missing"), "changed"},
		{"executable", d.With(mcp+".tunnelClient.executableSha256", "other"), "changed"},
		{"lost start", d.With("setup.connect.outcomeUnknown", true), "unknown"},
		{"lost process", d.With(mcp+".runtime", document.New().With("state", "outcome_unknown")), "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := New(r, "build", tc.doc, false); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
	if _, state := New(r, "other", d, false); state != "changed" {
		t.Fatal(state)
	}
	r.Access = "other"
	if _, state := New(r, "build", d, false); state != "refused" {
		t.Fatal(state)
	}
}

func TestSequence(t *testing.T) {
	for _, tc := range []struct {
		name    string
		edit    Request
		granted bool
		want    string
	}{
		{"grant all", Request{
			Access:     "write",
			FilePolicy: "approved-roots-v1",
			Commands:   "workspace",
		}, false, "stop access:a policy commands verify:a git:a verify:a verify:b git:b verify:a check:b start"},
		{"explicit no", Request{
			Commands:           "workspace",
			GitHistoryApproved: new(false),
		}, false, "stop commands verify:a check:b start"},
		{"revoke before opening", Request{GitHistoryApproved: new(false)}, true, "stop git:a verify:a check:b start"},
		{"inherit while editing", Request{Access: "write"}, true, "stop access:a verify:a git:a verify:a check:b start"},
		{"check only", Request{}, false, "stop verify:a check:b start"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, r := fixture(t, "a", "b")
			d = running(active(d, &r), "old")
			if tc.granted {
				d = d.With("computer.commands", "workspace").With("computer.filePolicy", "approved-roots-v1")
				for _, id := range r.FolderIDs {
					d = editFolder(d, id, func(w *document.Object) *document.Object { return w.With("gitHistoryApproved", true) })
				}
			}
			r.Access, r.Commands, r.FilePolicy, r.GitHistoryApproved = tc.edit.Access, tc.edit.Commands, tc.edit.FilePolicy, tc.edit.GitHistoryApproved
			r.PreviousCommands = d.Text("computer.commands")
			if r.Commands != "" {
				r.CommandGeneration = new(d.Count("computer.commandGeneration"))
			}
			p := begin(t, d, r, false)
			for i, want := range strings.Fields(tc.want) {
				step, state := p.Next(d)
				if state != "" || strings.TrimSuffix(step.Kind+":"+step.WorkspaceID, ":") != want {
					t.Fatalf("step %d: %v %q, want %s", i, step, state, want)
				}
				guarded := step.Kind != "stop" && step.Kind != "start" && !(step.Kind == "git" && step.Value == "false")
				if (step.Generation != nil) != guarded || guarded && *step.Generation != d.Count("computer.generation") {
					t.Fatalf("generation for %+v", step)
				}
				after := d
				switch step.Kind {
				case "stop":
					after = d.With(mcp+".runtime", nil)
				case "start":
					after = running(d, "fresh")
				case "check", "verify":
					step.CheckID = strings.Repeat("x", i+1)
					var err error
					after, err = settings.Ruled(func(state settings.State) (settings.Delta, error) {
						w := state.Folder(step.WorkspaceID)
						if step.Kind == "verify" {
							return settings.Verify(state, settings.VerifyCommand{
								WorkspaceID:        w.WorkspaceID,
								ExpectedGeneration: step.Generation,
								BuildID:            r.BuildID,
								CheckID:            step.CheckID,
								RootIdentity:       *w.RootIdentity,
							})
						}
						return settings.Check(state, settings.CheckCommand{
							Expected:           state.Evidence(w),
							WorkspaceID:        w.WorkspaceID,
							ExpectedGeneration: *step.Generation,
							BuildID:            r.BuildID,
							CheckID:            step.CheckID,
							RootIdentity:       *w.RootIdentity,
							Success:            true,
						})
					})(d)
					if err != nil {
						t.Fatal(err)
					}
				default:
					var err error
					after, err = expected(step, d)
					if err != nil {
						t.Fatal(err)
					}
				}
				if reason := p.Accept(step, d, after); reason != "" {
					t.Fatalf("%v: %s", step, reason)
				}
				d = after
			}
			if step, state := p.Next(d); state != "done" {
				t.Fatal(step, state)
			}
			if r.Commands == "workspace" && r.GitHistoryApproved == nil {
				state, err := settings.Read(d)
				if err != nil {
					t.Fatal(err)
				}
				got := approval.Derive(state.Computer, state.Step, time.Unix(0, 0)).Approval
				if got.Commands != authority.WorkspaceCommands || !slices.Contains(got.Capabilities, authority.Shell) {
					t.Fatalf("finished with commands %q and capabilities %v", got.Commands, got.Capabilities)
				}
			}
		})
	}
}

func TestCommandScope(t *testing.T) {
	d, r := fixture(t, "a")
	r.Commands = "full"
	if r.Valid() {
		t.Fatal("missing displayed level")
	}
	r.PreviousCommands = "none"
	r.CommandGeneration = new(uint64(0))
	r.GitHistoryApproved = new(true)
	if r.Valid() {
		t.Fatal("combined Full and Git grant")
	}
	r.GitHistoryApproved = nil
	r.Commands = "workspace"
	if _, state := New(r, "build", d.With("computer.commands", "full"), false); state != "changed" {
		t.Fatal("mismatched displayed level", state)
	}
}

func TestCommandGenerationStaysWithTheChoice(t *testing.T) {
	for _, level := range []string{"full", "workspace"} {
		d, r := fixture(t, "a")
		r.Commands, r.PreviousCommands = level, "none"
		if _, state := New(r, "build", d, false); state != "refused" {
			t.Fatal(level, state)
		}
		r.CommandGeneration = new(uint64(0))
		moved := d.With("computer.commandGeneration", 1.0)
		if _, state := New(r, "build", moved, false); state != "changed" {
			t.Fatal(level, state)
		}
		if level == "workspace" {
			r.FilePolicy = "approved-roots-v1"
		}
		plan := begin(t, d, r, false)
		*r.CommandGeneration = 1
		if _, state := plan.Next(moved); state != "changed" {
			t.Fatal(level, state)
		}
		step, state := plan.Next(d)
		if level == "workspace" {
			after, err := expected(step, d)
			if err != nil {
				t.Fatal(err)
			}
			if end := plan.Accept(step, d, after.With("computer.commandGeneration", 1.0)); end != "changed" {
				t.Fatal(end)
			}
			if end := plan.Accept(step, d, after); end != "" {
				t.Fatal(end)
			}
			step, state = plan.Next(after)
		}
		if state != "" || step.Kind != "commands" || step.CommandGeneration == nil || *step.CommandGeneration != 0 {
			t.Fatal(level, step, state)
		}
	}
}

func TestReductions(t *testing.T) {
	d, r := fixture(t, "a")
	d = d.With("computer.commands", "full")
	r.PreviousCommands = "full"
	for _, value := range []string{"none", "verification", "workspace"} {
		r.Commands, r.FilePolicy, r.Access = value, "approved-roots-v1", "write"
		step, state := begin(t, d, r, false).Next(d)
		if state != "" || step != (Step{
			Kind:  "commands",
			Value: value,
		}) {
			t.Fatal("withdrawal must precede grants and need no generation", step, state)
		}
	}
	if steps := Reductions(r, d.With("computer.commands", "none")); len(steps) != 0 {
		t.Fatal("widened stale consent", steps)
	}
	r.Access, r.Commands, r.GitHistoryApproved = "read", "none", new(false)
	want := []Step{{
		Kind:        "access",
		WorkspaceID: "a",
		Value:       "read",
	}, {
		Kind:  "commands",
		Value: "none",
	}, {
		Kind:        "git",
		WorkspaceID: "a",
		Value:       "false",
	}}
	if got := Reductions(r, nil); !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestResume(t *testing.T) {
	d, r := fixture(t, "a")
	d = active(d, &r)
	for _, tc := range []struct {
		doc  *document.Object
		owed bool
		want string
	}{
		{d, false, "done"},
		{d, true, ""},
		{d.With("nativeHosts.taskRoute", document.New().With("hostGeneration", 1.0)), true, "done"},
		{d.With("nativeHosts.generation", 2.0).With("nativeHosts.taskRoute", document.New().With("hostGeneration", 1.0)), true, ""},
		{d.With(mcp+".tunnelClient", nil), true, "done"},
	} {
		consent := r
		consent.Continues, consent.PreviousRuntime = "removal", "before"
		consent.ExecutableSHA256 = tc.doc.Text(mcp + ".tunnelClient.executableSha256")
		p := begin(t, tc.doc, consent, tc.owed)
		step, _ := p.Next(tc.doc)
		step.CheckID = "receipt"
		after := measured(tc.doc, step)
		if got := p.Accept(step, tc.doc, after); got != "" {
			t.Fatal(got)
		}
		if next, state := p.Next(after); state != tc.want || state == "" && next.Kind != "start" {
			t.Fatal(next, state)
		}
	}
}

func TestCurrent(t *testing.T) {
	d, r := fixture(t, "a")
	p := begin(t, d, r, false)
	if _, state := p.Next(d.With("revision", 7.0)); state != "" {
		t.Fatal(state)
	}
	for _, foreign := range []*document.Object{
		d.With("computer.commands", "workspace"),
		d.With(mcp+".generation", 2.0),
		running(d, "new"),
		editFolder(d, "a", func(w *document.Object) *document.Object { return w.With("excludedPaths", []any{"/a/other"}) }),
	} {
		if _, state := p.Next(foreign); state != "changed" {
			t.Fatal(state)
		}
	}
	if !slices.Equal(r.FolderIDs, []string{"a"}) {
		t.Fatal("request mutated")
	}
}

func TestOnlyAnAdditionInheritsTheOtherFoldersCommands(t *testing.T) {
	d, r := fixture(t, "a", "b")
	d = d.With("computer.commands", "workspace").With("computer.filePolicy", "approved-roots-v1")
	for _, other := range []bool{false, true} {
		d = editFolder(d, "b", func(w *document.Object) *document.Object { return w.With("gitHistoryApproved", other) })
		for _, added := range []bool{false, true} {
			r.Continues, r.NewlyAdded = "addition", added
			p := begin(t, d, r, false)
			if (p.request.Commands == "workspace") != (added && other) {
				t.Fatal(added, other, p.request)
			}
		}
	}
}

func TestVerificationRenewal(t *testing.T) {
	d, r := fixture(t, "a")
	d = d.With("computer.commands", "workspace")
	primary := document.New().With("gitDirectory", "/a/.git").With("commonDirectory", "/a/.git")
	other := document.New().With("gitDirectory", "/other/.git").With("commonDirectory", "/other/.git")
	for _, tc := range []struct {
		name     string
		approved bool
		before   *document.Object
		after    *document.Object
		accept   bool
	}{
		{"revoked", false, primary, nil, true},
		{"still-approved", true, primary, nil, false},
		{"replaced", false, primary, other, false},
		{"initial-primary", true, nil, primary, true},
		{"outside-primary", true, nil, other, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := editFolder(d, "a", func(w *document.Object) *document.Object {
				w = w.With("gitHistoryApproved", tc.approved)
				if tc.before != nil {
					return w.With("gitMetadata", tc.before)
				}
				return w
			})
			step := Step{
				Kind:        "verify",
				WorkspaceID: "a",
				Generation:  new(d.Count("computer.generation")),
				CheckID:     "issued",
			}
			after := measured(before.With("computer.generation", 2.0), step)
			after = editFolder(after, "a", func(w *document.Object) *document.Object {
				if tc.after == nil {
					return w.Without("gitMetadata")
				}
				return w.With("gitMetadata", tc.after)
			})
			if got := begin(t, before, r, false).Accept(step, before, after); (got == "") != tc.accept {
				t.Fatalf("got %q, want accepted=%t", got, tc.accept)
			}
		})
	}
}

func TestAcknowledgedVerification(t *testing.T) {
	d, r := fixture(t, "a")
	d = d.With("computer.commands", "workspace")
	step := Step{
		Kind:        "verify",
		WorkspaceID: "a",
		Generation:  new(d.Count("computer.generation")),
		CheckID:     "issued",
	}
	saved := measured(d.With("computer.generation", 2.0), step)
	for _, tc := range []struct {
		name  string
		after *document.Object
		want  string
	}{
		{"receipt", saved, ""},
		{"missing-receipt", editFolder(saved, "a", func(w *document.Object) *document.Object { return w.Without("accessCheck.checkId") }), "changed"},
		{"changed-grant", saved.With("computer.commands", "none"), "changed"},
		{"generation-jump", measured(d.With("computer.generation", 3.0), step), "changed"},
		{"missing-verification", saved.With("setup.computer.verified", nil), "changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := begin(t, d, r, false).Accept(step, d, tc.after); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestIdentityReplacedDuringStop(t *testing.T) {
	d, r := fixture(t, "a")
	d = running(active(d, &r), "old")
	r.Access = "write"
	p := begin(t, d, r, false)
	after := editFolder(d.With(mcp+".runtime", nil), "a", func(w *document.Object) *document.Object {
		return w.With("rootIdentity.inode", "999")
	})
	if got := p.Accept(Step{Kind: "stop"}, d, after); got != "changed" {
		t.Fatal(got)
	}
}

func TestStartAfterPickRequiresAnotherRuntime(t *testing.T) {
	d, r := fixture(t, "a")
	d = active(d, &r)
	r.Continues = "addition"
	r.PreviousRuntime = "before-pick"
	p := begin(t, d, r, true)
	verify := Step{
		Kind:        "verify",
		WorkspaceID: "a",
		Generation:  new(d.Count("computer.generation")),
		CheckID:     "issued",
	}
	saved := measured(d, verify)
	if got := p.Accept(verify, d, saved); got != "" {
		t.Fatal(got)
	}
	start := Step{Kind: "start"}
	if got := p.Accept(start, saved, running(saved, "before-pick")); got != "failed" {
		t.Fatal(got)
	}
	if got := p.Accept(start, saved, running(saved, "fresh")); got != "" {
		t.Fatal(got)
	}
}

func TestFullCommitIsAcceptedThenOnlyChecks(t *testing.T) {
	d, r := fixture(t, "a", "b")
	r.Commands, r.PreviousCommands, r.CommandGeneration = "full", "none", new(uint64(0))
	p := begin(t, d, r, false)
	commit, _ := p.Next(d)
	after, err := expected(commit, d)
	if err != nil {
		t.Fatal(err)
	}
	other := commit
	other.Revision = new(*commit.Revision + 1)
	if got := p.Accept(other, d, after); got != "changed" {
		t.Fatal("another revision", got)
	}
	// The plan binds the revision anew each time, so only its value compares.
	if got := p.Accept(commit, d, after); got != "" {
		t.Fatal(got)
	}
	verify, state := p.Next(after)
	if state != "" || verify.Kind != "verify" || verify.WorkspaceID != "a" {
		t.Fatal(verify, state)
	}
}
