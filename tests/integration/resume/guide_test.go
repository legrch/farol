package resume_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	authorityapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

type offlineGuide struct{ capability.GuideConnection }

func (offlineGuide) OwnerStops() uint64 { return 0 }
func (offlineGuide) OwesGuide() bool    { return false }

func (c connectorOwner) Claim() (func(), bool) { return c.a.slot.Claim() }
func (c connectorOwner) EndChecks()            { c.a.slot.EndChecks() }

type intervening struct {
	authorityapp.Guide
	kind   string
	change func()
}

func (i *intervening) ApplyGuide(ctx context.Context, step access.Step) capability.GuideOutcome {
	if step.Kind == i.kind {
		i.kind = ""
		i.change()
	}
	return i.Guide.ApplyGuide(ctx, step)
}

// The intervening write lands after Next and before the ordinary owner takes its turn.
func TestGuideBindsEachGrantToItsScope(t *testing.T) {
	for _, kind := range []string{"access", "git", "verify"} {
		for _, widen := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/widen=%t", kind, widen), func(t *testing.T) {
				folders, a, _ := checking(t)
				ctx := t.Context()
				change := func(edit settings.Change) {
					got, err := (app.Writer{Settings: a.owner, Rule: edit}).Change(app.Changes{}.ByOwner(ctx), app.ChangeCommand{})
					if err != nil || got.Status != app.Done {
						t.Error(got, err)
					}
				}
				exclude := func(paths []string) settings.Change {
					return settings.Ruled(func(s settings.State) (settings.Delta, error) { return settings.Exclude(s, workspace, paths) })
				}
				change(exclude([]string{a.root + "/private"}))
				authority := authorityapp.New(authorityapp.Dependencies{
					Records: a, Stops: a, Lifecycle: lifecycle{a}, Starts: connectorOwner{a: a}, Slot: connectorOwner{a: a}, Reservation: a.reservation, Session: connectorOwner{a: a}, Ended: func(bool) {}, Desktop: admissions{a: a},
					Folders: folders.Folders, Changes: app.Changes{Settings: a.owner},
					Commanded: func(context.Context, bool) {}, Now: time.Now,
				})
				hook := &intervening{Guide: authorityapp.NewGuide(authority, func(string) {}), kind: kind, change: func() {
					if widen {
						change(exclude([]string{}))
					} else {
						change(settings.Visit("verify"))
					}
				}}
				build := strings.Repeat("a", 64)
				n := 0
				s := guide.New(guide.Dependencies{Settings: app.NewGuide(a.owner), Authority: hook, Folder: folders.Folders,
					Connection: offlineGuide{}, Resume: offlineGuide{}, BuildID: build, NewID: func() string { n++; return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }})
				d := a.Current(ctx)
				req := access.Request{OperationID: "guide", WorkspaceID: workspace, FolderIDs: []string{workspace}, Generation: d.Count("computer.generation"),
					ConnectorGeneration: d.Count("connectors.secureMcp.generation"), Credential: d.Text("connectors.secureMcp.credential"), BuildID: build}
				if kind == "access" {
					req.Access = "write"
				}
				if kind == "git" {
					req.Commands = "workspace"
					req.PreviousCommands = d.Text("computer.commands")
					req.CommandGeneration = new(d.Count("computer.commandGeneration"))
				}
				answer, err := s.Guide(ctx, guide.GuideCommand{Request: req})
				if err != nil || answer.State != "running" {
					t.Fatal(answer, err)
				}
				defer s.Close(ctx, guide.CloseCommand{})
				until := time.Now().Add(5 * time.Second)
				for {
					got, _ := s.Observe(ctx, guide.ObserveQuery{OperationID: req.OperationID})
					if got.State == "running" && time.Now().Before(until) {
						time.Sleep(time.Millisecond)
						continue
					}
					if got.State == "running" {
						t.Fatal("guide still running")
					}
					state, err := settings.Read(a.Current(ctx))
					if err != nil || hook.kind != "" {
						t.Fatal(got, err, hook.kind)
					}
					w := state.Computer.Workspaces[0]
					git := w.GitHistoryApproved != nil && *w.GitHistoryApproved
					if widen {
						if got.State != "changed" || got.Step != kind || w.Access != "read" || git || len(w.ExcludedPaths) != 0 {
							t.Fatal(got, w)
						}
					} else if got.State != "done" || (w.Access == "write") != (kind == "access") || git != (kind == "git") || !a.verified(t) {
						t.Fatal(got, w)
					}
					break
				}
			})
		}
	}
}

// The write of Full pins a revision, and the check it withdrew is made again
// through the ordinary owners.
func TestGuideRestoresTheCheckAfterFull(t *testing.T) {
	folders, a, _ := checking(t)
	ctx := t.Context()
	authority := authorityapp.New(authorityapp.Dependencies{
		Records: a, Stops: a, Lifecycle: lifecycle{a}, Starts: connectorOwner{a: a}, Slot: connectorOwner{a: a}, Reservation: a.reservation, Session: connectorOwner{a: a}, Ended: func(bool) {}, Desktop: admissions{a: a},
		Folders: folders.Folders, Changes: app.Changes{Settings: a.owner},
		Commanded: func(context.Context, bool) {}, Now: time.Now,
	})
	build := strings.Repeat("a", 64)
	n := 0
	s := guide.New(guide.Dependencies{Settings: app.NewGuide(a.owner), Authority: authorityapp.NewGuide(authority, func(string) {}),
		Folder: folders.Folders, Connection: offlineGuide{}, Resume: offlineGuide{}, BuildID: build,
		NewID: func() string { n++; return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }})
	d := a.Current(ctx)
	answer, err := s.Guide(ctx, guide.GuideCommand{Request: access.Request{
		OperationID: "guide", WorkspaceID: workspace, FolderIDs: []string{workspace}, Generation: d.Count("computer.generation"),
		ConnectorGeneration: d.Count("connectors.secureMcp.generation"), Credential: d.Text("connectors.secureMcp.credential"), BuildID: build,
		Commands: "full", PreviousCommands: d.Text("computer.commands"), CommandGeneration: new(d.Count("computer.commandGeneration")),
	}})
	if err != nil || answer.State != "running" {
		t.Fatal(answer, err)
	}
	defer s.Close(ctx, guide.CloseCommand{})
	until := time.Now().Add(5 * time.Second)
	got, _ := s.Observe(ctx, guide.ObserveQuery{OperationID: "guide"})
	for got.State == "running" && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
		got, _ = s.Observe(ctx, guide.ObserveQuery{OperationID: "guide"})
	}
	state, err := settings.Read(a.Current(ctx))
	if err != nil {
		t.Fatal(err)
	}
	w := state.Computer.Workspaces[0]
	if got.State != "done" || got.Step != "" || got.Code != "" || string(state.Computer.Commands) != "full" || !a.verified(t) ||
		w.GitHistoryApproved != nil && *w.GitHistoryApproved {
		t.Fatal(got, w)
	}
}
