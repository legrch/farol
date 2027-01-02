package continuity

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/tests/support/retained"
)

type harness struct {
	t       *testing.T
	store   *memory
	out     *outside
	traces  *traces
	service *Capability
}

// arrange is a compaction whose summary is kept, with its original.
func arrange(t *testing.T) *harness {
	h := &harness{
		t:     t,
		store: newMemory(),
		out:   &outside{fail: map[string]error{}},
		traces: &traces{
			attempts: map[string]session.Attempt{},
			summaries: map[string]session.Summary{request.OperationID: {
				OperationID:         request.OperationID,
				Binding:             binding,
				ProviderOperationID: "provider-1",
				SourceCursor:        "cursor-1",
				Content: session.Content{
					Goal:         "goal",
					NextSafeStep: "continue",
				},
			}},
		},
	}
	h.store.originals[binding.TaskID+"/"+request.OperationID] = session.Original{
		OperationID:    request.OperationID,
		Binding:        binding,
		Source:         request.Source,
		SourceBoundary: request.SourceBoundary,
	}
	h.service = New(Deps{
		Store:  h.store,
		Traces: h.traces,
		Fences: &fences{},
		Clock:  h.out,
		IDs:    h.out,
	})
	return h
}

// effects is what was asked of the summary: what is known of it, by the read of
// its original, and its conclusion.
func (h *harness) effects() []string {
	var asked []string
	for _, call := range h.store.calls {
		if call == "source" {
			asked = append(asked, "known")
		}
	}
	return append(asked, h.traces.effects...)
}

func step(t *testing.T) func(session.Session, error) session.Session {
	return func(s session.Session, err error) session.Session {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
}

// at stores the session of a compaction stopped at a phase.
func (h *harness) at(phase session.Phase) session.Session {
	h.t.Helper()
	must := step(h.t)
	s := retained.Begun(session.New(binding), request)
	for s.Phase() != phase {
		switch s.Phase() {
		case session.Quiescing:
			s = must(s.RequestCheckpoint())
		case session.CheckpointRequested:
			c := h.envelope(must(s.MarkSummaryDispatchObserved()))
			s = must(s.RecordValidatedCheckpoint(c.Identity()))
		case session.Validated:
			s = must(s.MarkCheckpointStored())
		case session.DurablyStored:
			s = retained.Offered(s)
		case session.HandoffOffered:
			s = retained.Confirmed(s, "host-1")
		case session.HostContextConfirmed:
			s = must(s.MarkOldEpochRetired())
		default:
			h.t.Fatal("no way from " + s.Phase())
		}
	}
	h.store.sessions[binding] = s
	return s
}

func (h *harness) envelope(s session.Session) session.Envelope {
	h.t.Helper()
	valid, err := session.ValidateContent(content(), contentBytes)
	if err != nil {
		h.t.Fatal(err)
	}
	c, err := session.NewEnvelope(s, valid, session.Metadata{
		CheckpointID:        "checkpoint-1",
		ProviderOperationID: "provider-1",
		SourceCursor:        "cursor-1",
		CreatedAt:           1000,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return c
}

// stands requires the stored session at a phase, with a code when named, and no
// lease left behind.
func (h *harness) stands(phase session.Phase, code string) {
	h.t.Helper()
	s, got := h.store.sessions[binding], ""
	for _, member := range s.Value() {
		if member.Name == "blockedCode" {
			got, _ = member.Value.(string)
		}
	}
	if s.Phase() != phase || got != code || len(h.store.leased) != 0 {
		h.t.Errorf("%s %q %v want %s %q", s.Phase(), got, h.store.leased, phase, code)
	}
}

func TestSettle(t *testing.T) {
	// receipt, when set, is one no record of today gives; it is stored as a
	// receipt that was read would be.
	receipt := func(change func(*session.SummaryReceipt)) *session.SummaryReceipt {
		r := completed()
		change(&r)
		return &r
	}
	for name, c := range map[string]struct {
		at      session.Phase
		arrange func(*harness)
		receipt *session.SummaryReceipt
		want    session.Phase
		code    string
		effects []string
	}{
		"nothing was asked yet": {session.Quiescing, nil, nil, session.Active, "", nil},
		"a summary that never left is taken back": {session.CheckpointRequested, func(h *harness) {
			delete(h.traces.summaries, request.OperationID)
		}, nil, session.Active, "", []string{"known"}},
		"a kept summary becomes the checkpoint": {session.CheckpointRequested, nil, nil, session.DurablyStored, "", []string{"known"}},
		"what the records cannot say stays": {session.CheckpointRequested, func(h *harness) {
			delete(h.traces.summaries, request.OperationID)
			h.traces.attempts[request.OperationID] = session.Attempt{
				OperationID: request.OperationID,
				Phase:       session.PossibleSend,
			}
		}, nil, session.CheckpointRequested, "", []string{"known"}},
		"a record that cannot be read concludes nothing": {session.CheckpointRequested, func(h *harness) { h.store.fail = "source" },
			nil, session.CheckpointRequested, "", []string{"known"}},
		"content that is no checkpoint blocks": {session.CheckpointRequested, nil,
			receipt(func(r *session.SummaryReceipt) { r.Content = "text" }), session.Blocked, domain.ErrCheckpointContentInvalid.Error(), nil},
		"content over its bound blocks": {session.CheckpointRequested, func(h *harness) {
			kept := h.traces.summaries[request.OperationID]
			kept.Content.Goal = strings.Repeat("g", contentBytes)
			h.traces.summaries[request.OperationID] = kept
		}, nil, session.Blocked, domain.ErrCheckpointContentOversized.Error(), []string{"known"}},
		"a summarizer that is not the one of the source blocks": {session.CheckpointRequested, nil,
			receipt(func(r *session.SummaryReceipt) {
				r.Summarizer = summarizer("current_chatgpt", "chatgpt-web", "message-other")
			}), session.Blocked, domain.ErrCheckpointSummarizerMismatch.Error(), nil},
		"a summarizer that does not read blocks": {session.CheckpointRequested, nil,
			receipt(func(r *session.SummaryReceipt) {
				r.Summarizer = summarizer("codex_luna", "codex", request.SourceBoundary)
			}), session.Blocked, domain.ErrCheckpointEnvelopeInvalid.Error(), nil},
		"no name for the checkpoint": {session.CheckpointRequested, func(h *harness) { h.out.fail["id"] = failed },
			nil, session.CheckpointRequested, "", []string{"known"}},
		"a checkpoint that cannot be written stays validated": {session.CheckpointRequested, func(h *harness) { h.store.fail = "putCheckpoint" },
			nil, session.Validated, "", []string{"known"}},
		"a session that cannot be saved stays": {session.CheckpointRequested, func(h *harness) { h.store.fail = "save" },
			nil, session.CheckpointRequested, "", []string{"known"}},
		"an admission that cannot be read changes nothing": {session.Quiescing, func(h *harness) { h.store.fail = "admit" },
			nil, session.Quiescing, "", nil},
		"another phase is not settled": {session.HandoffOffered, nil, nil, session.HandoffOffered, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			h := arrange(t)
			h.at(c.at)
			if c.arrange != nil {
				c.arrange(h)
			}
			if c.receipt == nil {
				h.service.settle(bg, command)
			} else if err := h.service.locked(bg, command, func(current session.Session, grant session.Grant) error {
				return h.service.summarized(bg, &current, grant, *c.receipt)
			}); err != nil {
				t.Fatal(err)
			}
			h.stands(c.want, c.code)
			if !slices.Equal(h.effects(), c.effects) {
				t.Error(h.effects())
			}
		})
	}
}

// Every step of a kept summary is durable before the next.
func TestASettledSummaryIsStoredStepByStep(t *testing.T) {
	h := arrange(t)
	h.at(session.CheckpointRequested)
	h.service.settle(bg, command)
	want := []session.Phase{session.CheckpointRequested, session.Validated, session.DurablyStored}
	kept, found := h.store.checkpoints[binding.TaskID+"/checkpoint-1"]
	if !slices.Equal(h.store.saved, want) || !found || kept.SchemaVersion != 2 ||
		kept.OperationID != request.OperationID || kept.CreatedAt != 1000 {
		t.Fatal(h.store.saved, kept)
	}
	if o := h.store.sessions[binding].Operation(); o.SummaryDispatch != session.ResultReceived || *o.CheckpointID != "checkpoint-1" {
		t.Fatalf("%+v", o)
	}
}

func TestGiveUp(t *testing.T) {
	for _, phase := range []session.Phase{session.Validated, session.DurablyStored, session.HandoffOffered} {
		t.Run(string(phase), func(t *testing.T) {
			h := arrange(t)
			h.store.checkpoints[binding.TaskID+"/checkpoint-1"] = session.Envelope{}
			h.at(phase)
			if err := h.service.giveUp(bg, command); err != nil {
				t.Fatal(err)
			}
			h.stands(session.Active, "")
			if len(h.store.checkpoints) != 0 || !slices.Equal(h.effects(), []string{"conclude"}) {
				t.Error(h.store.checkpoints, h.effects())
			}
		})
	}
	// What cannot be ended now is ended by a later close.
	for name, c := range map[string]struct {
		at     session.Phase
		store  string
		traces string
		want   failureCode
	}{
		"a compaction the host confirmed":   {at: session.HostContextConfirmed, want: transitionFailed},
		"what the summary left":             {at: session.HandoffOffered, traces: "deleteSummary", want: repositoryFailed},
		"the checkpoint":                    {at: session.HandoffOffered, store: "deleteCheckpoint", want: storeFailed},
		"the session":                       {at: session.HandoffOffered, store: "save", want: repositoryFailed},
		"the lease that is not given":       {at: session.HandoffOffered, store: "admit", want: repositoryFailed},
		"the session that cannot be loaded": {at: session.HandoffOffered, store: "load", want: repositoryFailed},
	} {
		t.Run(name, func(t *testing.T) {
			h := arrange(t)
			h.at(c.at)
			h.store.fail, h.traces.fail = c.store, c.traces
			if err := h.service.giveUp(bg, command); !errors.Is(err, c.want) {
				t.Error(err)
			}
			h.stands(c.at, "")
		})
	}
}

func TestRetired(t *testing.T) {
	stopped := func(h *harness, code string) {
		s := h.at(session.HostContextConfirmed)
		h.store.sessions[binding] = retained.Unknown(s, code)
	}
	for name, arranged := range map[string]func(*harness){
		"confirmed":              func(h *harness) { h.at(session.HostContextConfirmed) },
		"retired":                func(h *harness) { h.at(session.OldEpochRetired) },
		"stopped as it retired":  func(h *harness) { stopped(h, "SOURCE_RETIREMENT_UNKNOWN") },
		"stopped as it cleaned":  func(h *harness) { stopped(h, "CONTEXT_SUMMARY_CLEANUP_FAILED") },
		"stopped by a newer one": func(h *harness) { stopped(h, "SOURCE_RETIREMENT_SUPERSEDED") },
	} {
		t.Run(name, func(t *testing.T) {
			h := arrange(t)
			arranged(h)
			if err := h.service.retired(bg, command); err != nil {
				t.Fatal(err)
			}
			h.stands(session.Active, "")
			if s := h.store.sessions[binding]; s.SourceEpoch() != 2 || *s.LastCheckpointID() != "checkpoint-1" ||
				!slices.Equal(h.effects(), []string{"conclude"}) {
				t.Errorf("%+v %v", s, h.effects())
			}
		})
	}
	// Nothing is let go before what its summary left is concluded.
	h := arrange(t)
	h.at(session.HostContextConfirmed)
	h.traces.fail = "deleteSummary"
	if err := h.service.retired(bg, command); !errors.Is(err, repositoryFailed) {
		t.Error(err)
	}
	h.stands(session.HostContextConfirmed, "")
	// An offer is no confirmation.
	h = arrange(t)
	h.at(session.HandoffOffered)
	if err := h.service.retired(bg, command); err != nil || len(h.effects()) != 0 {
		t.Error(err, h.effects())
	}
	h.stands(session.HandoffOffered, "")
}

// One request alone holds the lease of a session, and a request that is not the
// stored one ends nothing.
func TestACompactionEndsOnlyUnderItsOwnLease(t *testing.T) {
	other := command
	other.Request.OperationID, other.Request.SourceBoundary = "operation-2", "message-10"
	foreign := command
	foreign.Binding.OwnerID = "owner-2"
	for name, c := range map[string]struct {
		cmd     compactCommand
		arrange func(*harness)
		want    failureCode
	}{
		"another holds it": {command, func(h *harness) { h.store.leased[binding.TaskID] = true }, inProgress},
		"another request":  {other, func(*harness) {}, transitionFailed},
		"another request that was admitted": {other, func(h *harness) {
			h.store.admissions[binding.TaskID+"/1"] = session.Admission{
				Binding:     binding,
				SourceEpoch: 1,
				Request:     request,
			}
		}, admissionConflict},
		"another owner": {foreign, func(h *harness) {
			h.store.admissions[binding.TaskID+"/1"] = session.Admission{
				Binding:     binding,
				SourceEpoch: 1,
				Request:     request,
			}
		}, bindingConflict},
		"a lease that is not given back": {command, func(h *harness) { h.store.fail = "release" }, repositoryFailed},
	} {
		t.Run(name, func(t *testing.T) {
			h := arrange(t)
			h.at(session.HandoffOffered)
			c.arrange(h)
			if err := h.service.giveUp(bg, c.cmd); !errors.Is(err, c.want) {
				t.Error(err)
			}
		})
	}
}
