package dispatch

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	registrycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/registry"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

type live struct {
	repoport.ClaudeLaunch
	pointer *claude.Launch
	readErr error
	loadErr error
	reads   int
	launch  clientport.MemberLaunch
	loads   int
	opens   int
	file    string
	members []clientport.Member
}

func (l *live) Read(context.Context) (*claude.Launch, error) {
	l.reads++
	return l.pointer, l.readErr
}

func (l *live) Load(file string) (clientport.MemberLaunch, error) {
	l.loads++
	l.file = file
	return l.launch, l.loadErr
}

func (l *live) Open(context.Context, connector.Endpoint) (clientport.Member, error) {
	m := l.members[l.opens]
	l.opens++
	return m, nil
}

func localOpening(t *testing.T) (*live, *entry, *Capability) {
	t.Helper()
	e, _, opener := opening(t, "")
	pointer := &claude.Launch{
		File:       "/run/computer-go-launch.json",
		SHA256:     strings.Repeat("a", 64),
		RuntimeID:  "runtime",
		Generation: 7,
	}
	l := &live{
		pointer: pointer,
		members: []clientport.Member{e.member},
		launch: clientport.MemberLaunch{
			SHA256:        pointer.SHA256,
			LifecycleRoot: "/local",
		},
	}
	l.launch.Opened.Endpoint.Binding = identity.Binding{
		RuntimeID:           "runtime",
		ConnectorGeneration: "7",
	}
	l.launch.Opened.Commands = authority.WorkspaceCommands
	opener.dependencies.Entry = l
	opener.dependencies.Current = l
	opener.dependencies.Root = "/local"
	return l, e, opener
}

func TestLocalRefusalsBeforeConnecting(t *testing.T) {
	for name, change := range map[string]func(*live, *Deps){
		"missing repo":    func(l *live, d *Deps) { d.Current = nil },
		"missing root":    func(l *live, d *Deps) { d.Root = "" },
		"invalid pointer": func(l *live, d *Deps) { l.pointer.Generation = 0 },
		"absent":          func(l *live, d *Deps) { l.pointer = nil },
		"refused":         func(l *live, d *Deps) { l.readErr = failure.New(failure.Refused, "read") },
		"unknown":         func(l *live, d *Deps) { l.readErr = failure.New(failure.Unknown, "read") },
		"load":            func(l *live, d *Deps) { l.loadErr = errStep },
		"digest":          func(l *live, d *Deps) { l.launch.SHA256 = strings.Repeat("b", 64) },
		"ChatGPT launch":  func(l *live, d *Deps) { l.launch.LifecycleRoot = "/state/secure-mcp-connector/computer-authority" },
		"runtime":         func(l *live, d *Deps) { l.launch.Opened.Endpoint.Binding.RuntimeID = "another" },
		"generation":      func(l *live, d *Deps) { l.launch.Opened.Endpoint.Binding.ConnectorGeneration = "07" },
		"full":            func(l *live, d *Deps) { l.launch.Opened.Commands = authority.FullCommands },
	} {
		t.Run(name, func(t *testing.T) {
			l, _, opener := localOpening(t)
			change(l, &opener.dependencies)
			session, err := opener.OpenLocal(t.Context())
			if session != nil || err != clientport.ErrNoLaunch || l.opens != 0 || l.reads > 1 || l.loads > 1 {
				t.Fatalf("session opened %t, error %v, opens %d, reads %d, loads %d", session != nil, err, l.opens, l.reads, l.loads)
			}
		})
	}
}

type changingMember struct {
	*member
	before func()
	after  func()
}

func (m changingMember) Join(ctx context.Context, digest string) error {
	m.before()
	err := m.member.Join(ctx, digest)
	m.after()
	return err
}

func TestLocalRechecksAfterJoiningBeforeOpeningTools(t *testing.T) {
	for _, when := range []string{"replace before join", "withdraw after join", "read error after join"} {
		t.Run(when, func(t *testing.T) {
			l, e, opener := localOpening(t)
			l.members[0] = changingMember{
				member: e.member,
				before: func() {
					if when == "replace before join" {
						l.pointer.File = "/other/computer-go-launch.json"
					}
				},
				after: func() {
					switch when {
					case "withdraw after join":
						l.pointer = nil
					case "read error after join":
						l.readErr = errStep
					}
				},
			}
			session, err := opener.OpenLocal(t.Context())
			if err != clientport.ErrNoLaunch || session != nil || e.session.Member != nil {
				t.Fatalf("error %v, session opened %t, tools opened %t", err, session != nil, e.session.Member != nil)
			}
			if l.reads != 2 || l.loads != 1 || l.opens != 1 || e.joined != l.launch.SHA256 || !slices.Equal(e.left, []bool{false}) || e.closed != 1 {
				t.Fatal(l.reads, l.loads, l.opens, e.joined, e.left, e.closed)
			}
		})
	}
}

func TestLocalSessionsLeaveIndependently(t *testing.T) {
	l, e, opener := localOpening(t)
	other, _, _ := opening(t, "")
	l.members = append(l.members, other.member)
	first, err := opener.OpenLocal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	second, err := opener.OpenLocal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	first.Answer()
	if !first.Leave().Left || other.closed != 0 || len(other.left) != 0 {
		t.Fatal("the first leave affected the second member")
	}
	if got := pass(second, e, &work{}, nil); got != "ok " {
		t.Fatal(got)
	}
	second.Answer()
	if !second.Leave().Left || l.loads != 2 || l.reads != 4 || l.file != l.pointer.File || other.joined != e.joined || e.joined != l.pointer.SHA256 {
		t.Fatal(l.loads, l.reads, l.file, other.joined, e.joined)
	}
}

type journal struct {
	clientport.MemberLog
	calls []clientport.LogCall
}

func (j *journal) Begin(call clientport.LogCall) func(*document.Object) {
	j.calls = append(j.calls, call)
	return func(*document.Object) {}
}

func (j *journal) Close(context.Context) {}

type journals struct {
	opened []*journal
}

func (j *journals) Open(context.Context, clientport.Member, identity.Binding) (clientport.MemberLog, error) {
	log := &journal{}
	j.opened = append(j.opened, log)
	return log, nil
}

type callIDs struct{}

func (callIDs) NewID() (string, error) {
	return "ffffffff-0000-4000-9000-000000000000", nil
}

type answeringMember struct {
	*member
}

func (m answeringMember) Capabilities() []string {
	return []string{"computer.connector.verification"}
}

func (m answeringMember) Call(_ context.Context, call clientport.MemberCall) (clientport.MemberAnswer, error) {
	call.Placed()
	call.Arrived()
	return clientport.MemberAnswer{}, errStep
}

func TestContractAndLocalCallsHaveTheirOwnLogSources(t *testing.T) {
	l, e, opener := localOpening(t)
	other, _, _ := opening(t, "")
	l.members = []clientport.Member{answeringMember{e.member}, answeringMember{other.member}}
	logs := &journals{}
	opener.dependencies.Tools = registrycap.New(registrycap.Deps{
		Client: identity.ChatGPT,
		Logs:   logs,
		IDs:    callIDs{},
	})
	contract, err := opener.Open(t.Context(), "contract")
	if err != nil || l.reads != 0 || l.file != "contract" {
		t.Fatal(err, l.reads, l.file)
	}
	local, err := opener.OpenLocal(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(logs.opened) != 2 {
		t.Fatal("expected one log per session")
	}
	for i, session := range []*Session{contract, local} {
		call := session.Enter("computer_connection_status", nil)
		result, err := call.Run()
		call.Cancel()
		calls := logs.opened[i].calls
		if err != nil || len(calls) != 1 || calls[0].Source != []string{"ChatGPT", "Claude"}[i] {
			t.Fatalf("session %d: calls %+v, result %s, error %v", i, calls, result, err)
		}
		session.Answer()
		if !session.Leave().Left {
			t.Fatal("failed to leave")
		}
	}
	if l.reads != 2 {
		t.Fatal(l.reads)
	}
}
