package relay

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func mutateCommand(w *world, call string) MutateCommand {
	return MutateCommand{OperationID: "operation", Handle: "handle", CallID: call, WorkspaceID: "work", Mutation: mutation{w},
		Verify: func(o capability.RelayOperation, out capability.RelayOutcome) error {
			w.step("verify")
			if o == nil || out == nil {
				w.t.Error("nothing to verify")
			}
			return w.verifyErr
		},
		Seal: func(id string) (capability.RelayReceipt, error) {
			w.step("seal")
			return capability.RelayReceipt{ReceiptID: id, HandleID: "handle", CallID: call}, w.sealErr
		}}
}

func TestMutateChecksThenRecordsThenAttachesThenExecutesOnce(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	if _, err := s.Mutate(context.Background(), mutateCommand(w, "call")); err != nil {
		t.Fatal(err, w.trace)
	}
	if !slices.Equal(w.trace[:7], []string{"select", "correlate", "check", "open", "current", "begin", "retiring"}) || !slices.Equal(w.trace[len(w.trace)-4:], []string{"lease", "execute", "verify", "seal"}) {
		t.Fatal("order", w.trace)
	}
	entry := s.calls[key{"handle", "call"}]
	if entry.receipt.ReceiptID != "id" || entry.operation == nil || entry.call == nil || s.turns["one"].route == nil {
		t.Fatal("record", entry)
	}
	if in := w.admitted[0]; !slices.Contains(in.Policy.Capabilities, authority.Write) {
		t.Fatal("a write attached without write authority", in)
	}
	if _, err := s.Acknowledge(context.Background(), AcknowledgeCommand{Receipt: entry.receipt}); err != nil || entry.operation == nil {
		t.Fatal("settled call lost its observation", err)
	}
	w.trace = nil
	if _, err := s.Mutate(context.Background(), mutateCommand(w, "next")); err != nil || !slices.Equal(w.trace, []string{"select", "correlate", "check", "open", "current", "begin", "claim", "lease", "execute", "verify", "seal"}) {
		t.Fatal("later call attached again", err, w.trace)
	}
}

func TestMutateWithoutAWriteOwnerReachesNothing(t *testing.T) {
	w := newWorld(t)
	d := w.deps()
	d.Mutations = capability.RelayMutations{}
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mutate(context.Background(), mutateCommand(w, "call")); !errors.Is(err, errInvalid) || len(w.trace) != 0 || len(s.calls) != 0 {
		t.Fatal(err, w.trace)
	}
}

func TestMutateNeverIssuesAReceiptForAnUnsettledResult(t *testing.T) {
	for _, outcome := range [][2]string{{"completed", "memory_only"}, {"completed", ""}, {"outcome_unknown", "durable"}} {
		w := newWorld(t)
		w.phase, w.published = outcome[0], outcome[1]
		s := w.service()
		if _, err := s.Mutate(context.Background(), mutateCommand(w, "call")); err == nil || err.Error() != "chat_computer_mutation_result_unsettled" || slices.Contains(w.trace, "seal") {
			t.Fatal(outcome, err, w.trace)
		}
		entry := s.calls[key{"handle", "call"}]
		if entry.receipt != (capability.RelayReceipt{}) || entry.operation == nil {
			t.Fatal("unsettled attempt lost or receipted", entry)
		}
	}
}

func TestMutateRetainsWhatAFailureReached(t *testing.T) {
	failure := errors.New("failure")
	for name, c := range map[string]struct {
		change          func(*world)
		operation, call bool
	}{
		"check":   {change: func(w *world) { w.mutationErr = failure }},
		"open":    {change: func(w *world) { w.openErr = failure }},
		"turn":    {change: func(w *world) { w.checks = []error{failure} }},
		"begin":   {change: func(w *world) { w.beginErr = failure }},
		"attach":  {change: func(w *world) { w.retiring = true }, call: true},
		"lease":   {change: func(w *world) { w.selectionErr = failure }, call: true},
		"execute": {change: func(w *world) { w.executeErr = failure }, operation: true, call: true},
		"verify":  {change: func(w *world) { w.verifyErr = failure }, operation: true, call: true},
		"seal":    {change: func(w *world) { w.sealErr = failure }, operation: true, call: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			c.change(w)
			s := w.service()
			if _, err := s.Mutate(context.Background(), mutateCommand(w, "call")); err == nil {
				t.Fatal("mutated")
			}
			entry := s.calls[key{"handle", "call"}]
			if entry == nil || entry.receipt != (capability.RelayReceipt{}) || (entry.operation != nil) != c.operation || (entry.call != nil) != c.call || entry.correlation == nil {
				t.Fatal("record", entry)
			}
			w.trace = nil
			if _, err := s.Mutate(context.Background(), mutateCommand(w, "next")); !errors.Is(err, errUnavailable) || slices.Contains(w.trace, "check") {
				t.Fatal("chain reopened", err, w.trace)
			}
		})
	}
}

func TestMutateKeepsACancelledResultUnknown(t *testing.T) {
	w := newWorld(t)
	ctx, cancel := context.WithCancel(context.Background())
	d := w.deps()
	d.Routes = cancellingRoutes(d.Routes, cancel)
	s, err := New(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Mutate(ctx, mutateCommand(w, "call")); err == nil || err.Error() != "chat_computer_mutation_result_unknown" || slices.Contains(w.trace, "verify") {
		t.Fatal(err, w.trace)
	}
}

func TestPerformRefusesAnUnusableRequestBeforeChat(t *testing.T) {
	for i := range 4 {
		w := newWorld(t)
		request := capability.RelayInvocation{OperationID: "operation", Binding: w.binding, CallID: "call", WorkspaceID: "work"}
		var requested capability.RelayMutation = mutation{w}
		switch i {
		case 0:
			request.OperationID = ""
		case 1:
			request.CallID = ""
		case 2:
			request.WorkspaceID = ""
		case 3:
			requested = nil
		}
		turn := &chatTurn{w: w, conversation: "one", binding: w.binding}
		if joined, err := w.service().perform(context.Background(), turn, correlation(w.binding), request, requested, nil); joined != nil || !errors.Is(err, errInvalid) || len(w.trace) != 0 {
			t.Fatal(i, err, w.trace)
		}
	}
}
