package relay

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func readCommand(w *world, call string) ReadCommand {
	return ReadCommand{OperationID: "operation", Handle: "handle", CallID: call, WorkspaceID: "work", RelativePath: "note.md", Seal: func(content capability.RelayContent, id string) (capability.RelayReceipt, error) {
		w.step("seal")
		if content.Text == "" || id != "id" {
			w.t.Error("sealed another result", content, id)
		}
		return capability.RelayReceipt{ReceiptID: id, HandleID: "handle", CallID: call}, w.sealErr
	}}
}

func TestReadRecordsTheRequestBeforeMembershipAndKeepsTheRoute(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	if _, err := s.Read(context.Background(), readCommand(w, "call")); err != nil {
		t.Fatal(err, w.trace)
	}
	if !slices.Equal(w.trace[:6], []string{"select", "correlate", "open", "current", "begin", "retiring"}) || !slices.Equal(w.trace[len(w.trace)-2:], []string{"read", "seal"}) {
		t.Fatal("order", w.trace)
	}
	if slices.Contains(w.admitted[0].Policy.Capabilities, authority.Write) {
		t.Fatal("a read attached with write authority", w.admitted[0])
	}
	entry := s.calls[key{"handle", "call"}]
	if entry.receipt.ReceiptID != "id" || entry.call == nil || entry.correlation == nil || s.turns["one"].route == nil {
		t.Fatal("record", entry)
	}
	if _, err := s.Acknowledge(context.Background(), AcknowledgeCommand{Receipt: entry.receipt}); err != nil {
		t.Fatal(err)
	}
	w.trace = nil
	if _, err := s.Read(context.Background(), readCommand(w, "next")); err != nil || !slices.Equal(w.trace, []string{"select", "correlate", "open", "current", "begin", "claim", "read", "seal"}) {
		t.Fatal("later call attached again", err, w.trace)
	}
}

func TestReadFailureLeavesNoReceiptAndClosesTheChain(t *testing.T) {
	failure := errors.New("failure")
	for name, change := range map[string]func(*world){
		"open":   func(w *world) { w.openErr = failure },
		"turn":   func(w *world) { w.checks = []error{failure} },
		"begin":  func(w *world) { w.beginErr = failure },
		"attach": func(w *world) { w.retiring = true },
		"read":   func(w *world) { w.readErr = failure },
		"seal":   func(w *world) { w.sealErr = failure },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			change(w)
			s := w.service()
			if _, err := s.Read(context.Background(), readCommand(w, "call")); err == nil {
				t.Fatal("read")
			}
			entry := s.calls[key{"handle", "call"}]
			if entry == nil || entry.call != nil || entry.receipt != (capability.RelayReceipt{}) || s.turns["one"].route != nil {
				t.Fatal("record", entry)
			}
			w.trace = nil
			if _, err := s.Read(context.Background(), readCommand(w, "next")); !errors.Is(err, errUnavailable) || slices.Contains(w.trace, "open") {
				t.Fatal("chain reopened", err, w.trace)
			}
		})
	}
}

func TestReadRefusesAResultOfAnotherCall(t *testing.T) {
	for name, change := range map[string]func(*capability.RelayContent){
		"owner": func(c *capability.RelayContent) { c.OwnerID = "x" }, "session": func(c *capability.RelayContent) { c.SessionID = "x" },
		"task": func(c *capability.RelayContent) { c.TaskID = "x" }, "epoch": func(c *capability.RelayContent) { c.TaskEpoch++ },
		"participant": func(c *capability.RelayContent) { c.ParticipantID = "x" }, "turn": func(c *capability.RelayContent) { c.TurnID = "x" },
		"generation": func(c *capability.RelayContent) { c.Generation++ }, "call": func(c *capability.RelayContent) { c.CallID = "x" },
		"workspace": func(c *capability.RelayContent) { c.WorkspaceID = "x" }, "path": func(c *capability.RelayContent) { c.RelativePath = "x" },
		"page": func(c *capability.RelayContent) { c.Paged = true },
	} {
		w := newWorld(t)
		b := w.binding
		w.content = &capability.RelayContent{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, Generation: b.TurnGeneration, CallID: "call", WorkspaceID: "work", RelativePath: "note.md", Text: "text"}
		change(w.content)
		if _, err := w.service().Read(context.Background(), readCommand(w, "call")); err == nil || err.Error() != "chat_computer_result_crossed" || slices.Contains(w.trace, "seal") {
			t.Fatal(name, err)
		}
	}
	w := newWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	d := w.deps()
	d.Routes = cancellingRoutes(d.Routes, cancel)
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Read(ctx, readCommand(w, "call")); err == nil || err.Error() != "chat_computer_result_unknown" {
		t.Fatal("cancelled result", err)
	}
	if _, err := s.Read(ctx, readCommand(w, "again")); !errors.Is(err, errUnavailable) {
		t.Fatal("cancelled caller", err)
	}
}

func TestConsultRefusesAnUnusableIdentityBeforeChat(t *testing.T) {
	for i := range 3 {
		w := newWorld(t)
		request := capability.RelayInvocation{OperationID: "operation", Binding: w.binding, CallID: "call", WorkspaceID: "work"}
		switch i {
		case 0:
			request.OperationID = ""
		case 1:
			request.CallID = ""
		case 2:
			request.WorkspaceID = ""
		}
		turn := &chatTurn{w: w, conversation: "one", binding: w.binding}
		if _, _, _, err := w.service().consult(context.Background(), turn, correlation(w.binding), request, "note.md", nil); !errors.Is(err, errUnavailable) || len(w.trace) != 0 {
			t.Fatal(i, err, w.trace)
		}
	}
}

func cancellingRoutes(routes capability.RelayRoutes, cancel context.CancelFunc) capability.RelayRoutes {
	return func(current peer.CurrentTaskAdmission, p authority.Participant, a authority.Approval) (capability.RelayRoute, error) {
		selected, err := routes(current, p, a)
		return cancellingRoute{selected, cancel}, err
	}
}

type cancellingRoute struct {
	capability.RelayRoute
	cancel context.CancelFunc
}

func (r cancellingRoute) Read(ctx context.Context, in capability.RelayInvocation, path string) (*capability.RelayContent, error) {
	out, err := r.RelayRoute.Read(ctx, in, path)
	r.cancel()
	return out, err
}

func (r cancellingRoute) Select(ctx context.Context, in capability.RelayInvocation, m capability.RelayMutation, owners capability.RelayMutations) (capability.RelayOperation, error) {
	r.cancel()
	return r.RelayRoute.Select(ctx, in, m, owners)
}
