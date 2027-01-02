package publication

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

// found is the reach port: what the agent capability answers, and how often it
// was asked.
type found struct {
	candidate publication.Candidate
	err       error
	asked     int
	// unmade is why the capability could not be made, and during what happens to
	// the machine after the proof and before the answer.
	unmade error
	during func()
}

func (f *found) Reach(_ context.Context, binding task.Binding) (publication.Candidate, error) {
	f.asked++
	out := f.candidate
	out.Binding = binding
	if f.during != nil {
		f.during()
	}
	return out, f.err
}

func (f *found) made() (capabilityport.AgentReach, error) {
	if f.unmade != nil {
		return nil, f.unmade
	}
	return f, nil
}

func reachedProgram(path, digest string) codex.Probed {
	base := strings.Repeat("c", 64)
	return codex.Probed{
		Path:     path,
		SHA256:   digest,
		Protocol: codex.Protocol,
		Handoff: codex.Witness{
			BaseSchemaSHA256: strings.Repeat("d", 64),
			SchemaSHA256:     base,
		},
		Interrupt: codex.Witness{
			BaseSchemaSHA256: base,
			SchemaSHA256:     strings.Repeat("e", 64),
		},
	}
}

func managedCandidate() publication.Candidate {
	return publication.Candidate{
		Program: reachedProgram("/managed/codex", strings.Repeat("7", 64)),
		Socket:  "/fixture/home/socket",
	}
}

// restarted is an owner's way of a run that has read nothing: no publication, and
// a Codex that can be found.
func restarted(t *testing.T) (*stopping, *found) {
	t.Helper()
	s := approved(t, true).withdrawn()
	s.source.absent = true
	f := &found{candidate: managedCandidate()}
	s.way.Reach, s.way.Home = f.made, "/fixture/home"
	return s, f
}

// cancelOnly asks the way that only stops and holds its grant to that.
func cancelOnly(t *testing.T, s *stopping, binding task.Binding) *capabilityport.HandoffGrant {
	t.Helper()
	got, err := s.way.Stopping(context.Background(), binding)
	if err != nil {
		t.Fatal(err)
	}
	selected := selectionclient.SelectedProfile(got.Selection)
	x := selected.Selection
	if got.Capabilities != (task.Capabilities{Cancel: true}) || !x.StopOnly || x.FullShell || selected.Followup != (selectionclient.FollowupQualification{}) || selected.Interrupt == (selectionclient.InterruptQualification{}) ||
		selected.Message != (selectionclient.MessageQualification{}) || selected.Measured || x.Binding != binding || !got.See || !got.Control {
		t.Fatal(got.Capabilities, selected)
	}
	return got
}

// onDisk makes the way check what it took with the real verifier, and answers
// the candidate of a program on this machine and what writes that program anew.
func onDisk(t *testing.T, s *stopping) (publication.Candidate, func(content string) codex.Probed) {
	t.Helper()
	socket, _ := listening(t, "/app-server-control/app-server-control.sock")
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	executable := directory + "/codex"
	write := func(content string) codex.Probed {
		t.Helper()
		if err := os.WriteFile(executable, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256([]byte(content))
		return reachedProgram(executable, hex.EncodeToString(sum[:]))
	}
	s.way.Grants.Scratch, s.way.Grants.Verifier = at(directory), codexclient.NewNative().Verifier
	s.way.Home = filepath.Dir(filepath.Dir(socket))
	return publication.Candidate{
		Program: write("stand-in"),
		Socket:  socket,
		Server:  boundaryclient.ServerOf(socket),
	}, write
}

// at is a private directory of the machine the test runs on.
func at(directory string) func(context.Context) (repoport.Scratch, error) {
	return func(context.Context) (repoport.Scratch, error) {
		return repoport.Scratch{Path: directory}, nil
	}
}

func TestAStopReachesCodexOnceWhereNothingIsRemembered(t *testing.T) {
	ctx := context.Background()
	s, f := restarted(t)
	candidate, _ := onDisk(t, s)
	f.candidate = candidate
	// The list's ask looks for nothing.
	s.refused(t, "nothing remembered", s.binding)
	if f.asked != 0 {
		t.Fatal("Owner looked for Codex", f.asked)
	}
	first := cancelOnly(t, s, s.binding)
	x := selectionclient.SelectedProfile(first.Selection).Selection
	if x.ExecutablePath != candidate.Program.Path || x.SocketPath != candidate.Socket || x.ExpectedCodexHome != s.way.Home ||
		x.ScratchRoot == "" || x.SchemaSHA256 != strings.Repeat("c", 64) {
		t.Fatal(x)
	}
	if err := first.Authority.Recheck(ctx, s.binding); err != nil {
		t.Fatal(err)
	}
	if again := cancelOnly(t, s, s.binding); again.Selection != first.Selection || f.asked != 1 {
		t.Fatal("looked again", f.asked)
	}
	// And the connector's grants know nothing of it.
	connector := s.way.Grants
	connector.See, connector.Control = true, true
	if got, err := connector.Current(ctx); got != nil || err == nil {
		t.Fatal("the connector has a grant", got)
	}
}

// The real verifier takes a reached selection whose folder does not exist, and
// still measures the file.
func TestAStopReachesATurnWhoseFolderIsGone(t *testing.T) {
	ctx := context.Background()
	s, f := restarted(t)
	candidate, write := onDisk(t, s)
	f.candidate = candidate
	if _, err := os.Stat(s.binding.Writer.Path); !os.IsNotExist(err) {
		t.Fatal("the folder is there")
	}
	grant := cancelOnly(t, s, s.binding)
	if err := grant.Authority.Recheck(ctx, s.binding); err != nil {
		t.Fatal(err)
	}
	write("another!")
	if err := grant.Authority.Recheck(ctx, s.binding); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("another file passed", err)
	}
}

// An update replaces the managed program under what a press remembered. The next
// press looks again, and Farol need not be restarted.
func TestAStopLooksAgainOnceTheReachedProgramWasReplaced(t *testing.T) {
	ctx := context.Background()
	s, f := restarted(t)
	candidate, write := onDisk(t, s)
	f.candidate = candidate
	cancelOnly(t, s, s.binding)
	f.candidate.Program = write("the update")
	grant := cancelOnly(t, s, s.binding)
	if x := selectionclient.SelectedProfile(grant.Selection).Selection; x.ExecutableSHA256 != f.candidate.Program.SHA256 || f.asked != 2 {
		t.Fatal(x, f.asked)
	}
	if err := grant.Authority.Recheck(ctx, s.binding); err != nil {
		t.Fatal(err)
	}
	// A later press is answered from what was remembered.
	if again := cancelOnly(t, s, s.binding); again.Selection != grant.Selection || f.asked != 2 {
		t.Fatal("looked again", f.asked)
	}
	// Without a Codex to find, what is refused is no way.
	write("a third")
	f.err = &domain.CodexFailure{Code: codex.DaemonUnavailable}
	if got, err := s.way.Stopping(ctx, s.binding); got != nil || err != domain.ErrUnavailable || f.asked != 3 {
		t.Fatal(got, err, f.asked)
	}
}

func TestAStopThatFindsNoCodexHasNoWay(t *testing.T) {
	s, f := restarted(t)
	opened := 0
	scratch := s.way.Grants.Scratch
	s.way.Grants.Scratch = func(ctx context.Context) (repoport.Scratch, error) {
		opened++
		return scratch(ctx)
	}
	for name, fail := range map[string]func(){
		"no server": func() { f.err = &domain.CodexFailure{Code: codex.DaemonUnavailable} },
		"unmade":    func() { f.err, f.unmade = nil, errors.New("unmade") },
	} {
		fail()
		if got, err := s.way.Stopping(context.Background(), s.binding); got != nil || err != domain.ErrUnavailable || opened != 0 {
			t.Fatal(name, got, err, opened)
		}
	}
}

// reproved is a restarted way whose Codex was proven for the server that listens,
// and what replaces that server.
func reproved(t *testing.T) (*stopping, *found, func(again bool)) {
	t.Helper()
	s, f := restarted(t)
	candidate, _ := onDisk(t, s)
	socket, replace := listening(t, "/app-server-control/app-server-control.sock")
	candidate.Socket, candidate.Server = socket, boundaryclient.ServerOf(socket)
	s.way.Home, f.candidate = filepath.Dir(filepath.Dir(socket)), candidate
	return s, f, replace
}

// refusedAGrant holds a grant made before its server was replaced to sending
// nothing to the new one: its authority refuses, and it names the former server,
// which the client asks for again at the write.
func refusedAGrant(t *testing.T, grant *capabilityport.HandoffGrant, binding task.Binding) {
	t.Helper()
	x := selectionclient.SelectedProfile(grant.Selection).Selection
	if err := grant.Authority.Recheck(context.Background(), binding); err == nil || x.Server == boundaryclient.ServerOf(x.SocketPath) {
		t.Fatal("the new server may be written to", err, x.Server)
	}
}

func TestAStopRemembersNothingOfAServerThatWasNotTheProvenOne(t *testing.T) {
	for name, change := range map[string]func(*stopping, *found, func(bool)){
		"replaced while Reach looked": func(_ *stopping, f *found, replace func(bool)) { f.during = func() { replace(true) } },
		"not named":                   func(_ *stopping, f *found, _ func(bool)) { f.candidate.Server = codex.ServerIdentity{} },
		"neither named nor listening": func(_ *stopping, f *found, replace func(bool)) {
			f.candidate.Server, f.during = codex.ServerIdentity{}, func() { replace(false) }
		},
		"of another home": func(s *stopping, _ *found, _ func(bool)) { s.way.Home = "/fixture/home" },
	} {
		s, f, replace := reproved(t)
		change(s, f, replace)
		got, err := s.way.Stopping(context.Background(), s.binding)
		if _, _, held := s.way.Grants.Retained.of(s.binding); got != nil || err != domain.ErrUnavailable || held || f.asked != 1 {
			t.Fatal(name, got, err, held, f.asked)
		}
	}
}

// An update installs its program beside the former one, which stays on disk, and
// starts another server: that one is stopped under its own proof alone.
func TestAStopLooksAgainOnceTheReachedServerWasReplaced(t *testing.T) {
	s, f, replace := reproved(t)
	former := cancelOnly(t, s, s.binding)
	replace(true)
	refusedAGrant(t, former, s.binding)
	update := f.candidate.Program.Path + "-update"
	if err := os.WriteFile(update, []byte("the update"), 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("the update"))
	f.candidate.Program, f.candidate.Server = reachedProgram(update, hex.EncodeToString(sum[:])), boundaryclient.ServerOf(f.candidate.Socket)
	grant := cancelOnly(t, s, s.binding)
	x := selectionclient.SelectedProfile(grant.Selection).Selection
	if x.ExecutablePath != update || x.ExecutableSHA256 != f.candidate.Program.SHA256 || x.Server != f.candidate.Server || f.asked != 2 {
		t.Fatal(x, f.asked)
	}
	if err := grant.Authority.Recheck(context.Background(), s.binding); err != nil {
		t.Fatal(err)
	}
}

// What an agent was granted under was proven for one server too.
func TestAnAgentsReadStopsOnlyAtTheServerItWasProvenFor(t *testing.T) {
	for name, again := range map[string]bool{
		"replaced": true,
		"gone":     false,
	} {
		ctx := context.Background()
		c := agentGrants(t)
		c.grants.Retained = new(Retained)
		binding := c.granted().Selection.Binding()
		remembered := Owners{Grants: Grants{
			Publication: c.grants.Agents.Publication,
			HostID:      "host",
			Retained:    c.grants.Retained,
			Verifier:    c.grants.Verifier,
			Now:         c.grants.Now,
		}}
		grant, err := remembered.Owner(ctx, binding)
		if err != nil {
			t.Fatal(name, err)
		}
		c.server(again)
		if again {
			refusedAGrant(t, grant, binding)
		} else if err := grant.Authority.Recheck(ctx, binding); err == nil {
			t.Fatal(name, "passed")
		}
		for way, ask := range map[string]func(context.Context, task.Binding) (*capabilityport.HandoffGrant, error){
			"owner":    remembered.Owner,
			"stopping": remembered.Stopping,
		} {
			if got, err := ask(ctx, binding); got != nil || err != domain.ErrUnavailable {
				t.Fatal(name, way, got, err)
			}
		}
	}
}

// The desktop's proof speaks of the Codex of the settings. A read an agent was
// granted under, or one reached, stands on the managed program.
func TestAReadOfTheManagedProgramIsNotAskedTheDesktopsProof(t *testing.T) {
	ctx := context.Background()
	other := func() (string, selectionclient.InterruptSchemaWitness, bool) {
		return strings.Repeat("9", 64), selectionclient.InterruptSchemaWitness{}, true
	}
	c := agentGrants(t)
	c.grants.Retained = new(Retained)
	binding := c.granted().Selection.Binding()
	remembered := Owners{
		Measured: other,
		Grants: Grants{
			Publication: c.grants.Agents.Publication,
			HostID:      "host",
			Retained:    c.grants.Retained,
			Verifier:    c.grants.Verifier,
			Now:         c.grants.Now,
		},
	}
	grant, err := remembered.Owner(ctx, binding)
	if err != nil || grant.Capabilities != (task.Capabilities{Cancel: true}) {
		t.Fatal("an agent's read", grant, err)
	}
	if err := grant.Authority.Recheck(ctx, binding); err != nil {
		t.Fatal(err)
	}
	s, f := restarted(t)
	s.way.Measured = other
	candidate, _ := onDisk(t, s)
	f.candidate = candidate
	cancelOnly(t, s, s.binding)
}

func TestASavedRouteOfAnotherMeasuredFileIsRefusedAsBefore(t *testing.T) {
	s := approved(t, true).seen(t).withdrawn()
	s.way.Measured = func() (string, selectionclient.InterruptSchemaWitness, bool) {
		return strings.Repeat("9", 64), selectionclient.InterruptSchemaWitness{}, true
	}
	s.refused(t, "another file", s.binding)
	if got, err := s.way.Stopping(context.Background(), s.binding); got != nil || err != domain.ErrUnavailable {
		t.Fatal(got, err)
	}
	// With a way to look for Codex, the stop goes over what was found instead.
	f := &found{}
	s.way.Reach, s.way.Home = f.made, "/fixture/home"
	f.candidate, _ = onDisk(t, s)
	s.refused(t, "Owner still looks for nothing", s.binding)
	if got := selectionclient.SelectedProfile(cancelOnly(t, s, s.binding).Selection).Selection.ExecutablePath; got != f.candidate.Program.Path || f.asked != 1 {
		t.Fatal(got, f.asked)
	}
}

// What was reached is of no route: it takes the place of one, and a route read
// later takes its place, however old.
func TestAReachedReadAndARouteReadReplaceEachOther(t *testing.T) {
	var k Retained
	now := time.Unix(1000, 0)
	route := routeRead("project", 900, 5, 6)
	k.retain(route, saved, now)
	looked := routeRead("project", 990, 1, 1)
	k.retain(looked, reached, now)
	if got, made, _ := k.of(route.Selection.Binding); got != looked || made != reached {
		t.Fatal(got, made)
	}
	k.retain(route, saved, now)
	if got, made, _ := k.of(route.Selection.Binding); got != route || made != saved {
		t.Fatal(got, made)
	}
}
