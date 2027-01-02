package publication

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

func interrupt(s selectionclient.Selection) selectionclient.InterruptSchemaWitness {
	return selectionclient.InterruptSchemaWitness{
		Kind:             selectionclient.InterruptSchemaKind,
		Protocol:         s.Protocol,
		BaseSchemaSHA256: s.SchemaSHA256,
		SchemaSHA256:     strings.Repeat("d", 64),
	}
}

// stopping is an owner's way over an approved route, with the connector switched
// off. The route proves an interrupt where proven says so.
type stopping struct {
	way      Owners
	source   *scripted
	carried  *Selection
	scratch  *directory
	verifier *verified
	at       time.Time
	binding  task.Binding
}

func approved(t *testing.T, proven bool) *stopping {
	t.Helper()
	source, carried := granting("on-request")
	if proven {
		x := carried.Codex.Selection
		carried.Codex.Interrupt = selectionclient.InterruptQualification{
			Selection: x,
			Witness:   interrupt(x),
		}
	}
	carried.Codex.Measured = true
	g, scratch, verifier := grants(source)
	s := &stopping{
		source:   source,
		carried:  carried,
		scratch:  scratch,
		verifier: verifier,
		at:       time.Unix(1000, 0),
	}
	g.See, g.Retained, g.Now = false, new(Retained), func() time.Time { return s.at }
	s.way = Owners{Grants: g}
	s.binding = carried.Codex.Selection.Binding
	s.binding.HostID = "host"
	return s
}

// seen reads the route while it is current, as the owner's list does.
func (s *stopping) seen(t *testing.T) *stopping {
	t.Helper()
	if _, err := s.way.Owner(context.Background(), s.binding); err != nil {
		t.Fatal(err)
	}
	return s
}

func (s *stopping) withdrawn() *stopping {
	s.source.current = publicationpeer.Current{Revision: 4}
	s.scratch.opens = 0
	return s
}

func (s *stopping) refused(t *testing.T, what string, binding task.Binding) {
	t.Helper()
	if got, err := s.way.Owner(context.Background(), binding); got != nil || !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal(what, got, err)
	}
}

func (s *stopping) only(t *testing.T, binding task.Binding) *capabilityport.HandoffGrant {
	t.Helper()
	got, err := s.way.Owner(context.Background(), binding)
	if err != nil {
		t.Fatal(err)
	}
	selected := selectionclient.SelectedProfile(got.Selection)
	x := s.carried.Codex.Selection
	if got.Capabilities != (task.Capabilities{Cancel: true}) || !selected.Selection.StopOnly || selected.Followup != (selectionclient.FollowupQualification{}) || selected.Interrupt == (selectionclient.InterruptQualification{}) ||
		selected.Message != (selectionclient.MessageQualification{}) || selected.Measured || got.Selection.Binding() != binding || !got.See || !got.Control ||
		selected.Selection.ExecutablePath != x.ExecutablePath || selected.Selection.ExecutableSHA256 != x.ExecutableSHA256 ||
		selected.Selection.SocketPath != x.SocketPath || selected.Selection.ScratchRoot != "/private/scratch" ||
		got.Origin != s.way.Grants.Publication.Origin() || !got.ExpiresAt.After(s.at) {
		t.Fatal(got.Capabilities, selected, got.ExpiresAt)
	}
	// The clients of a lifetime take it as it is.
	client, err := codexclient.NewNative().Clients.Open(clientport.OpenParams{
		Selection: got.Selection,
		Grant:     func(context.Context, task.Binding) error { return nil },
		Dispatch:  func(context.Context, task.Intent) error { return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = client.Close(context.Background())
	return got
}

func TestTheOwnersWayOutlivesTheRouteAsAStopAlone(t *testing.T) {
	ctx := context.Background()
	for name, end := range map[string]func(*stopping){
		"withdrawn": func(s *stopping) { s.withdrawn() },
		// The route has run out and is still published.
		"expired": func(s *stopping) { s.at = time.Unix(2000, 0) },
	} {
		s := approved(t, true).seen(t)
		end(s)
		grant := s.only(t, s.binding)
		if err := grant.Authority.Recheck(ctx, s.binding); err != nil {
			t.Fatal(name, err)
		}
		other := s.binding
		other.Model = "other"
		if err := grant.Authority.Recheck(ctx, other); !errors.Is(err, domain.ErrIdentity) {
			t.Fatal(name, "another binding passed", err)
		}
		if name != "withdrawn" {
			continue
		}
		// A stop without a route leaves no folder behind, and the connector's own
		// grants know nothing of its selection, whatever is switched on.
		connector := s.way.Grants
		connector.See, connector.Control = true, true
		if s.scratch.opens != 0 {
			t.Fatal("a scratch was opened without a route", s.scratch.opens)
		}
		if got, err := connector.Current(ctx); got != nil || !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal("the connector has a grant", got, err)
		}
	}
}

// One stop asks its way several times, so the selection stays equal until its
// window runs out.
func TestAStopsSelectionIsOneUntilItsWindowRunsOut(t *testing.T) {
	s := approved(t, true).seen(t).withdrawn()
	first := s.only(t, s.binding)
	s.at = s.at.Add(10 * time.Hour)
	if again := s.only(t, s.binding); again.Selection != first.Selection {
		t.Fatal("the selection moved", again.Selection)
	}
	s.at = s.at.Add(time.Hour)
	if later := s.only(t, s.binding); later.Selection == first.Selection || !later.ExpiresAt.Equal(s.at.Add(stopWindow)) {
		t.Fatal("the window did not move on", later.ExpiresAt)
	}
}

// A grant keeps the window it was made with: a later one, asked after the window
// moved on, leaves a stop already under way its hour.
func TestAStopAlreadyGrantedKeepsItsWindow(t *testing.T) {
	ctx := context.Background()
	s := approved(t, true)
	full, err := s.way.Owner(ctx, s.binding)
	if err != nil {
		t.Fatal(err)
	}
	from := s.at
	// The clients of one lifetime tell the two apart.
	if s.withdrawn().only(t, s.binding).Selection == full.Selection {
		t.Fatal("a stop-only selection equals the full one")
	}
	s.at = from.Add(10*time.Hour + 59*time.Minute)
	granted := s.only(t, s.binding)
	s.at = from.Add(11*time.Hour + time.Minute)
	if later := s.only(t, s.binding); later.Selection == granted.Selection {
		t.Fatal("the window did not move on")
	}
	if err := granted.Authority.Recheck(ctx, s.binding); err != nil {
		t.Fatal("a later grant took the window of this one", err)
	}
	s.at = granted.ExpiresAt
	if err := granted.Authority.Recheck(ctx, s.binding); err == nil {
		t.Fatal("a grant outlived its window")
	}
}

// A route read for the first time after its end, or before its approval, is no
// way once it is gone.
func TestAStopsWayNeedsARouteReadWhileItWasLive(t *testing.T) {
	for name, at := range map[string]int64{
		"after its end":       2000,
		"before its approval": 899,
	} {
		s := approved(t, true)
		// The route is read at that time, whatever it answers.
		s.at = time.Unix(at, 0)
		_, _ = s.way.Owner(context.Background(), s.binding)
		s.at = time.Unix(1000, 0)
		s.withdrawn().refused(t, name, s.binding)
	}
}

func TestAStopsWayIsOfTheReadBindingAndFileAlone(t *testing.T) {
	s := approved(t, true)
	s.withdrawn().refused(t, "a route nobody read", s.binding)
	s = approved(t, true).seen(t).withdrawn()
	for what, change := range map[string]func(*task.Binding){
		"profile": func(b *task.Binding) { b.ProfileID = "other" },
		"host":    func(b *task.Binding) { b.HostID = "other" },
		"project": func(b *task.Binding) { b.ProjectID = "other" },
		"writer":  func(b *task.Binding) { b.Writer.Path = "/fixture/other" },
		"model":   func(b *task.Binding) { b.Model = "other" },
		"config":  func(b *task.Binding) { b.ConfigDigest = strings.Repeat("e", 64) },
	} {
		other := s.binding
		change(&other)
		s.refused(t, what, other)
	}
	// A task stored under other numbers of the volume is not written to.
	renumbered := s.binding
	renumbered.Writer.Device, renumbered.Writer.Inode = "7", "8"
	s.refused(t, "renumbered", renumbered)
	// Its file is measured at every use.
	grant := s.only(t, s.binding)
	s.verifier.err = domain.ErrIdentity
	if err := grant.Authority.Recheck(context.Background(), s.binding); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("another file passed", err)
	}
}

func TestAStopNeedsTheProofOfAnInterruptForThatFile(t *testing.T) {
	s := approved(t, false).seen(t).withdrawn()
	s.refused(t, "no proof", s.binding)
	x := s.carried.Codex.Selection
	file, proof, held := x.ExecutableSHA256, interrupt(x), true
	s.way.Measured = func() (string, selectionclient.InterruptSchemaWitness, bool) { return file, proof, held }
	grant := s.only(t, s.binding)
	for what, change := range map[string]func(){
		"another file":   func() { file = strings.Repeat("e", 64) },
		"another schema": func() { proof.BaseSchemaSHA256 = strings.Repeat("e", 64) },
		"no interrupt":   func() { proof = selectionclient.InterruptSchemaWitness{} },
	} {
		file, proof = x.ExecutableSHA256, interrupt(x)
		change()
		s.refused(t, what, s.binding)
		if err := grant.Authority.Recheck(context.Background(), s.binding); err == nil {
			t.Fatal(what, "the grant already made still passes")
		}
	}
	// Without a measurement the proof of the read stands.
	held = false
	s.refused(t, "no proof again", s.binding)
	s = approved(t, true).seen(t).withdrawn()
	s.way.Measured = func() (string, selectionclient.InterruptSchemaWitness, bool) {
		return "", selectionclient.InterruptSchemaWitness{}, false
	}
	s.only(t, s.binding)
}

// What is remembered makes a stop and nothing else: the package reads it where
// that stop is cut, and nowhere more.
func TestRetainedIsReadForAStopAlone(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	read := map[string][]string{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			held, ok := selector.X.(*ast.SelectorExpr)
			switch {
			case selector.Sel.Name == "routes" && name != "retained.go":
				read["routes"] = append(read["routes"], name)
			case ok && held.Sel.Name == "Retained" && selector.Sel.Name != "retain":
				read[selector.Sel.Name] = append(read[selector.Sel.Name], name)
			}
			return true
		})
	}
	if want := map[string][]string{
		"of":     {"owner.go"},
		"window": {"owner.go"},
	}; !reflect.DeepEqual(read, want) {
		t.Fatal(read)
	}
}

// routeRead is a read of one route of a project.
func routeRead(project string, granted int64, host, computer uint64) selectionclient.AuthoritySnapshot {
	var s selectionclient.AuthoritySnapshot
	s.Selection.Binding.ProjectID = project
	s.Selection.GrantedAt, s.Selection.ExpiresAt = time.Unix(granted, 0), time.Unix(granted+1000, 0)
	s.HostGeneration, s.ComputerGeneration = host, computer
	return s
}

func TestALateReadOfAnOlderRouteReplacesNothing(t *testing.T) {
	var k Retained
	now := time.Unix(1000, 0)
	newer := routeRead("project", 900, 5, 6)
	k.retain(newer, saved, now)
	for name, late := range map[string]selectionclient.AuthoritySnapshot{
		"approved earlier": routeRead("project", 800, 5, 6),
		"host before":      routeRead("project", 900, 4, 6),
		"computer before":  routeRead("project", 900, 5, 5),
	} {
		k.retain(late, saved, now)
		if got, _, _ := k.of(newer.Selection.Binding); got != newer {
			t.Fatal(name, got)
		}
	}
	next := routeRead("project", 950, 5, 7)
	k.retain(next, saved, now)
	if got, _, _ := k.of(newer.Selection.Binding); got != next {
		t.Fatal("a newer route was not kept", got)
	}
}

func TestRetainedIsBounded(t *testing.T) {
	var k Retained
	read := func(n int) selectionclient.AuthoritySnapshot { return routeRead(strconv.Itoa(n), 900, 5, 6) }
	for n := range retainedRoutes + 1 {
		k.retain(read(n), saved, time.Unix(1000, 0))
		k.retain(read(n), saved, time.Unix(1000, 0))
	}
	_, _, oldest := k.of(read(0).Selection.Binding)
	_, _, latest := k.of(read(retainedRoutes).Selection.Binding)
	if len(k.routes) != retainedRoutes || oldest || !latest {
		t.Fatal(len(k.routes), oldest, latest)
	}
}
