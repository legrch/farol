// Command chat-responses is a controlled test peer, never an application entry.
// It composes real Go Chat policy/streaming and Root/common framing. Physical
// browser and durable storage are explicit in-memory doubles. No Electron,
// provider, workspace, native runtime or installed identity is opened.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	browserclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/browser"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	resultrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/farol/tests/support/memoryresults"
)

const fixtureBuild = "chat-responses-cpu"
const fixtureReady = "FAROL_CHAT_RESPONSES_CPU_READY"

type methodCount struct {
	Attempts int `json:"attempts"`
	Known    int `json:"known"`
}
type receipt struct {
	Classification       string                 `json:"classification"`
	Scenario             string                 `json:"scenario"`
	Methods              map[string]methodCount `json:"methods"`
	Commits              map[string]int         `json:"commits"`
	PhysicalSendAttempts int                    `json:"physicalSendAttempts"`
	AcceptedSubmissions  int                    `json:"acceptedSubmissions"`
	Observations         int                    `json:"observations"`
	ServerEOF            bool                   `json:"serverEOF"`
}
type state struct {
	mu       sync.Mutex
	receipt  receipt
	revision uint64
}

func newState(scenario string) *state {
	return &state{receipt: receipt{
		Classification: "controlled-go-chat-cpu-peer",
		Scenario:       scenario,
		Methods:        map[string]methodCount{},
		Commits:        map[string]int{},
	}}
}
func (s *state) snapshot() receipt {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.receipt
	r.Methods = map[string]methodCount{}
	r.Commits = map[string]int{}
	for k, v := range s.receipt.Methods {
		r.Methods[k] = v
	}
	for k, v := range s.receipt.Commits {
		r.Commits[k] = v
	}
	return r
}

// chatRoot is the scripted physical root that the journal and the results share.
var chatRoot = journal.Root{
	Device:   1,
	Inode:    3,
	OwnerUID: 501,
}

func (s *state) OpenJournal(_ context.Context, scope journal.Scope) (*repoport.JournalHead, error) {
	return &repoport.JournalHead{
		Scope: scope,
		Root:  chatRoot,
	}, nil
}
func (s *state) CommitJournal(ctx context.Context, w repoport.JournalWrite) (*repoport.JournalReceipt, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if w.PreviousRevision != s.revision {
		return nil, errors.New("fixture_revision_conflict")
	}
	s.revision = w.Revision
	s.receipt.Commits[string(w.Entry.Kind)]++
	return &repoport.JournalReceipt{Write: w}, nil
}

// The scenarios end with the process, so none retires.
func (s *state) RetireJournal(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	return nil, errors.New("fixture_retirement_unsupported")
}

type clock struct{}

func (clock) NowMillis() uint64 { return uint64(time.Now().UnixMilli()) }
func (s *state) Exchange(ctx context.Context, c browser.Command) (browser.Reply, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	switch r := c.(type) {
	case browser.PrepareCommand:
		mode, cid := "home", ""
		if r.Target.Mode == "owned-saved" {
			mode, cid = "bound", r.Target.ConversationID
		}
		return browser.PreparedReply{
			Readiness: "ready",
			Saved:     mode == "bound",
			Binding: turn.Binding{
				Reservation: r.Lease,
				Document: turn.Document{
					ProviderState:      turn.ProviderState(mode),
					ViewID:             fmt.Sprintf("view-%d", r.Lease.Ordinal),
					ViewGeneration:     r.Lease.Generation,
					DocumentGeneration: r.Lease.Generation,
					ConversationID:     cid,
				},
			},
		}, nil
	case browser.VerifySendCommand:
		fact := func(v string) selection.ControlFact {
			return selection.ControlFact{
				Value:   v,
				Literal: v,
				Source:  "public-control",
			}
		}
		connector := selection.ControlFact{Source: "unknown"}
		if r.Requested.ToolsEnabled {
			connector = fact(r.Requested.ConnectorID)
		}
		return browser.VerifiedReply{Verification: browser.SendVerification{
			Binding:  r.Binding,
			Pinned:   r.Requested,
			Required: r.Required,
			Observed: selection.Facts{
				Model:            fact(r.Requested.ModelID),
				Effort:           fact(r.Requested.Effort),
				Mode:             fact(r.Requested.Mode),
				Connector:        connector,
				ObservedAtMillis: clock{}.NowMillis(),
			},
			IntentDigest:       r.IntentDigest,
			EvidenceID:         "proof-" + r.Binding.Reservation.Identity.OperationID,
			PreviousUserTurnID: r.PreviousUserTurnID,
			PreviousReplyID:    r.PreviousReplyID,
		}}, nil
	case browser.SendCommand:
		s.mu.Lock()
		s.receipt.PhysicalSendAttempts++
		s.receipt.AcceptedSubmissions++
		lost := s.receipt.Scenario == "lost-send-reply"
		s.mu.Unlock()
		if lost {
			return nil, errors.New("fixture_reply_lost_after_accepted_send")
		}
		return browser.SentReply{
			Binding:        r.Binding,
			VerificationID: r.Verification.EvidenceID,
			Status:         "submitted",
		}, nil
	case browser.ObserveCommand:
		s.mu.Lock()
		s.receipt.Observations++
		s.mu.Unlock()
		e := browser.Observation{
			Binding:          r.Binding,
			Sequence:         r.AfterSequence + 1,
			ObservedAtMillis: clock{}.NowMillis(),
			UserTurnID:       "user-" + r.Binding.Reservation.Identity.TurnID,
			ReplyID:          "reply-" + r.Binding.Reservation.Identity.TurnID,
		}
		switch r.AfterSequence {
		case 0:
			e.Kind = "accepted"
			if r.Binding.Document.ProviderState == "home" {
				e.ProviderConversationID = "conversation-" + r.Binding.Reservation.Identity.TaskID
			}
		case 1:
			e.Kind, e.SegmentID, e.Text = "answer-delta", "prefix", "First segment. "
		case 2:
			e.Kind, e.SegmentID, e.Text = "answer-delta", "suffix", "Second segment."
		case 3:
			e.Kind = "completed"
		case 4:
			e.Kind = "quiescent"
		default:
			return browser.ObserveResponse{}, nil
		}
		return browser.ObserveResponse{Events: []browser.Observation{e}}, nil
	default:
		return nil, errors.New("fixture_command_unsupported")
	}
}
func compose(ctx context.Context, scenario string) (*desktopserver.Server, *state, error) {
	if scenario != "text" && scenario != "lost-send-reply" && scenario != "reciprocal" {
		return nil, nil, errors.New("fixture_scenario_invalid")
	}
	s := newState(scenario)
	scope := journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}
	exchange, err := container.BrowserExchange(ctx, wire.Context{
		ProfileId:         scope.ProfileID,
		BackendGeneration: scope.BackendGeneration,
	})
	if err != nil {
		return nil, nil, err
	}
	var browserPort clientport.Exchange = s
	if scenario == "reciprocal" {
		browserPort = exchange
	}
	adapter, err := browserclient.New(ctx, browserclient.Scope{
		ProfileID:         scope.ProfileID,
		BackendGeneration: scope.BackendGeneration,
	}, browserPort, clock{})
	if err != nil {
		return nil, nil, err
	}
	retained, err := memoryresults.New(ctx, chatRoot, scope, resultrepo.TextLimits())
	if err != nil {
		return nil, nil, err
	}
	owner, err := lifecyclecap.New(ctx, scope, lifecyclecap.Deps{
		Gate:             &sync.Mutex{},
		Journal:          s,
		Browser:          adapter,
		Results:          retained,
		ResultBytesLimit: lifecyclecap.OutputBytesLimit,
		Codec:            lifecyclerepo.Codec{},
	})
	if err != nil {
		return nil, nil, err
	}
	ingress, err := container.NewChatIngress(owner, wire.Context{
		ProfileId:         scope.ProfileID,
		BackendGeneration: scope.BackendGeneration,
	}, "owner")
	if err != nil {
		return nil, nil, err
	}
	calls := []invocation.Group{container.TurnCalls(ingress.Service)}
	if scenario == "reciprocal" {
		calls = append(calls, container.BrowserCalls(exchange))
	}
	methods, err := invocation.Open(calls...)
	if err != nil {
		return nil, nil, err
	}
	for name, method := range methods {
		original := method.Handle
		method.Handle = func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
			s.mu.Lock()
			count := s.receipt.Methods[name]
			count.Attempts++
			s.receipt.Methods[name] = count
			s.mu.Unlock()
			out, err := original(ctx, r)
			if err == nil && out != nil && out.Status == "ok" {
				s.mu.Lock()
				count := s.receipt.Methods[name]
				count.Known++
				s.receipt.Methods[name] = count
				s.mu.Unlock()
			}
			return out, err
		}
		methods[name] = method
	}
	server, err := desktopserver.New(desktopserver.Config{
		BuildID:    fixtureBuild,
		ProfileID:  scope.ProfileID,
		Generation: scope.BackendGeneration,
		Methods:    methods,
	})
	return server, s, err
}
func run(args []string, in io.ReadCloser, out io.WriteCloser, diagnostic io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(diagnostic, "fixture_requires_one_scenario")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	server, state, err := compose(ctx, args[0])
	if err != nil {
		fmt.Fprintln(diagnostic, "fixture_composition_failed")
		return 2
	}
	// This controlled-peer startup marker is not a protocol handshake or
	// authority proof. Serve still rejects every pre-handshake method.
	if _, err := fmt.Fprintln(diagnostic, fixtureReady); err != nil {
		return 2
	}
	err = server.Serve(ctx, in, out)
	state.mu.Lock()
	state.receipt.ServerEOF = err == nil
	state.mu.Unlock()
	raw, encodeErr := json.Marshal(state.snapshot())
	if encodeErr != nil {
		return 2
	}
	fmt.Fprintf(diagnostic, "FAROL_CHAT_RESPONSES_CPU %s\n", raw)
	if err != nil {
		fmt.Fprintln(diagnostic, "fixture_server_failed")
		return 1
	}
	return 0
}
func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }
