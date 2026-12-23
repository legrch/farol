package session

import (
	"testing"

	"github.com/legrch/farol/modules/chat/domain/session"
)

func TestHandoff(t *testing.T) {
	cases := map[string]func(*testing.T, *harness){
		"reuses a durable checkpoint after restart without another summary": func(t *testing.T, h *harness) {
			h.at(session.DurablyStored)
			h.seed()
			h.answers(session.Active, "")
			if !h.out.did("preflight", "offer", "retire") {
				t.Error(h.out.effects)
			}
		},
		"reconciles an offered handoff instead of delivering it twice": func(t *testing.T, h *harness) {
			h.at(session.HandoffOffered)
			h.seed()
			h.answers(session.Active, "")
			if !h.out.did("reconcile", "retire") {
				t.Error(h.out.effects)
			}
		},
		"keeps an offered checkpoint until the host confirms installation": func(t *testing.T, h *harness) {
			for _, c := range []struct {
				change func(*outside)
				phase  session.Phase
				code   string
			}{
				{func(o *outside) {
					o.ready = session.Receipt{Outcome: session.ReceiptBlocked, Code: "COMPACTION_BUDGET_EXCEEDED"}
				}, session.Blocked, "COMPACTION_BUDGET_EXCEEDED"},
				{func(o *outside) { o.fail["preflight"] = failed }, session.Blocked, "HOST_HANDOFF_PREFLIGHT_FAILED"},
				{func(o *outside) { o.offer = session.Receipt{Outcome: session.ReceiptAwaiting} }, session.HandoffOffered, ""},
				{func(o *outside) { o.offer = session.Receipt{Outcome: session.ReceiptNotOffered} }, session.HandoffOffered, ""},
				{func(o *outside) {
					o.offer = session.Receipt{Outcome: session.ReceiptBlocked, Code: "HOST_VARIANT_UNSUPPORTED"}
				}, session.Blocked, "HOST_VARIANT_UNSUPPORTED"},
				{func(o *outside) { o.fail["offer"] = failed }, session.OutcomeUnknown, "HOST_HANDOFF_UNKNOWN"},
			} {
				h := arrange(t)
				h.at(session.DurablyStored)
				h.seed()
				c.change(h.out)
				h.answers(c.phase, c.code)
				for _, effect := range h.out.effects {
					if effect == "retire" {
						t.Error(c.code, "retired")
					}
				}
			}
		},
		"offers only after reconciliation proves the earlier handoff absent": func(t *testing.T, h *harness) {
			h.at(session.HandoffOffered)
			h.seed()
			h.out.found = session.Receipt{Outcome: session.ReceiptNotOffered}
			h.answers(session.Active, "")
			if !h.out.did("reconcile", "preflight", "offer", "retire") {
				t.Error(h.out.effects)
			}
		},
		"classifies a lost reconciliation without offering again": func(t *testing.T, h *harness) {
			h.at(session.HandoffOffered)
			h.seed()
			h.out.fail["reconcile"] = failed
			h.answers(session.OutcomeUnknown, "HOST_HANDOFF_UNKNOWN")
			h.answers(session.OutcomeUnknown, "HOST_HANDOFF_UNKNOWN")
			if !h.out.did("reconcile") {
				t.Error(h.out.effects)
			}
		},
		"refuses a handoff receipt it does not know": func(t *testing.T, h *harness) {
			h.at(session.DurablyStored)
			h.seed()
			h.out.offer = session.Receipt{Outcome: "other"}
			h.refuses(TransitionFailed)
		},
		"keeps the confirmed old epoch when source retirement is not proven": func(t *testing.T, h *harness) {
			h.at(session.HostContextConfirmed)
			h.seed()
			h.out.retired = session.Receipt{Outcome: session.ReceiptBlocked, Code: "SOURCE_RETIREMENT_BLOCKED"}
			result := h.answers(session.Blocked, "SOURCE_RETIREMENT_BLOCKED")
			if result.Session.Epoch != 1 {
				t.Error(result.Session.Epoch)
			}
			h = arrange(t)
			h.at(session.HostContextConfirmed)
			h.seed()
			h.out.fail["retire"] = failed
			h.answers(session.OutcomeUnknown, "SOURCE_RETIREMENT_UNKNOWN")
			// A retirement, unlike a summary, is taken up again.
			delete(h.out.fail, "retire")
			h.answers(session.Active, "")
			if !h.out.did("retire", "retire") {
				t.Error(h.out.effects)
			}
		},
		"finishes a crash-recovered retired epoch without repeating retirement": func(t *testing.T, h *harness) {
			h.at(session.OldEpochRetired)
			h.seed()
			if result := h.answers(session.Active, ""); result.Session.Epoch != 2 || !h.out.did() {
				t.Error(h.out.effects)
			}
		},
		"fails closed when a required durable checkpoint is missing or unreadable": func(t *testing.T, h *harness) {
			for _, phase := range []session.Phase{session.DurablyStored, session.HandoffOffered, session.HostContextConfirmed} {
				h := arrange(t)
				h.at(phase)
				h.refuses(CheckpointMissing)
				h.seed()
				h.store.fail = "checkpoint"
				h.refuses(StoreFailed)
				if !h.out.did() {
					t.Error(h.out.effects)
				}
			}
		},
		"returns a persisted blocked state without retrying any boundary": func(t *testing.T, h *harness) {
			s := h.at(session.CheckpointRequested)
			h.store.sessions[binding] = step(t)(s.BlockContext("BLOCKED_BEFORE"))
			h.answers(session.Blocked, "BLOCKED_BEFORE")
			if !h.out.did() {
				t.Error(h.out.effects)
			}
		},
		"fails closed around host-offer persistence and acknowledgement": func(t *testing.T, h *harness) {
			for save, effects := range map[string][]string{"save#1": {"preflight"}, "save#2": {"preflight", "offer"}} {
				h := arrange(t)
				h.at(session.DurablyStored)
				h.seed()
				h.store.fail = save
				h.refuses(RepositoryFailed)
				if !h.out.did(effects...) {
					t.Error(save, h.out.effects)
				}
			}
		},
		"fails closed while restoring a host offer proven absent": func(t *testing.T, h *harness) {
			h.at(session.HandoffOffered)
			h.seed()
			h.out.found = session.Receipt{Outcome: session.ReceiptNotOffered}
			h.store.fail = "save"
			h.refuses(RepositoryFailed)
			if !h.out.did("reconcile") {
				t.Error(h.out.effects)
			}
		},
		"fails closed at both old-epoch retirement persistence boundaries": func(t *testing.T, h *harness) {
			for _, save := range []string{"save#1", "save#2"} {
				h := arrange(t)
				h.at(session.HostContextConfirmed)
				h.seed()
				h.store.fail = save
				h.refuses(RepositoryFailed)
			}
			h = arrange(t)
			h.at(session.OldEpochRetired)
			h.seed()
			h.store.fail = "save"
			h.refuses(RepositoryFailed)
		},
		"takes no checkpoint that is not the one of the operation": func(t *testing.T, _ *harness) {
			for name, change := range map[string]func(*session.Envelope){
				"operation": func(e *session.Envelope) { e.OperationID = "other" },
				"source":    func(e *session.Envelope) { e.Source = session.CanonicalHistory },
				"boundary":  func(e *session.Envelope) { e.SourceBoundary = "other" },
				"epoch":     func(e *session.Envelope) { e.Epoch = 7 },
				"parent":    func(e *session.Envelope) { parent := "checkpoint-0"; e.ParentCheckpointID = &parent },
				"binding":   func(e *session.Envelope) { e.Binding.ModelID = "other" },
			} {
				for _, phase := range []session.Phase{session.DurablyStored, session.HandoffOffered, session.HostContextConfirmed} {
					h := arrange(t)
					h.at(phase)
					h.seed()
					key := binding.TaskID + "/checkpoint-1"
					changed := h.store.checkpoints[key]
					change(&changed)
					h.store.checkpoints[key] = changed
					h.refuses(StoreFailed)
					if !h.out.did() {
						t.Error(name, phase, h.out.effects)
					}
				}
			}
		},
		"retires only with the host's reference and a received summary": func(t *testing.T, _ *harness) {
			for name, change := range map[string]func(*session.Operation){
				"reference": func(o *session.Operation) { o.HostContextRef = nil },
				"result":    func(o *session.Operation) { o.SummaryDispatch = session.Observed },
			} {
				h := arrange(t)
				s := h.at(session.HostContextConfirmed)
				h.seed()
				operation := *s.Operation
				change(&operation)
				s.Operation = &operation
				h.store.sessions[binding] = s
				h.refuses(TransitionFailed)
				if !h.out.did() {
					t.Error(name, h.out.effects)
				}
			}
		},
		"rejects malformed confirmed and retired states without cleanup": func(t *testing.T, h *harness) {
			s := h.at(session.OldEpochRetired)
			h.seed()
			operation := *s.Operation
			operation.HostContextRef = nil
			s.Operation = &operation
			h.store.sessions[binding] = s
			h.refuses(TransitionFailed)
			h = arrange(t)
			h.at(session.HostContextConfirmed)
			h.refuses(CheckpointMissing)
			if !h.out.did() {
				t.Error(h.out.effects)
			}
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) { run(t, arrange(t)) })
	}
}
