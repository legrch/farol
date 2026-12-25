package session

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

func summarizer(engine, provider, boundary string) any {
	web := engine == "current_chatgpt"
	observed := func(v string) any {
		if web {
			return nil
		}
		return v
	}
	return session.Object{
		{Name: "providerOperationId", Value: "provider-1"}, {Name: "sourceBoundary", Value: boundary},
		{Name: "sourceCursor", Value: "cursor-1"}, {Name: "engine", Value: engine}, {Name: "provider", Value: provider},
		{Name: "observedModel", Value: observed("model")}, {Name: "observedEffort", Value: observed("effort")},
	}
}

func TestSummaries(t *testing.T) {
	cases := map[string]func(*testing.T, *harness){
		"observes a recovered request instead of resubmitting it": func(t *testing.T, h *harness) {
			h.at(session.CheckpointRequested)
			h.answers(session.Active, "")
			if !h.out.did("observe", "preflight", "offer", "retire") {
				t.Error(h.out.effects)
			}
		},
		"returns to the old active epoch when recovery proves no submission": func(t *testing.T, h *harness) {
			h.at(session.CheckpointRequested)
			h.out.summary = session.SummaryReceipt{Outcome: session.ReceiptNotSubmitted, Code: "NOT_SENT"}
			result := h.answers(session.Active, "")
			if result.Session.Epoch != 1 || result.Checkpoint != nil || result.Session.Operation != nil || !h.out.did("observe") {
				t.Error(h.out.effects)
			}
		},
		"takes back an observed dispatch that is proven unsent": func(t *testing.T, h *harness) {
			s := h.at(session.CheckpointRequested)
			h.store.sessions[binding] = step(t)(s.MarkSummaryDispatchObserved())
			h.out.summary = session.SummaryReceipt{Outcome: session.ReceiptNotSubmitted}
			if result := h.answers(session.Active, ""); result.Session.Operation != nil || result.Session.Epoch != 1 {
				t.Errorf("%+v", result.Session)
			}
		},
		"never takes back a received result on not-submitted": func(t *testing.T, h *harness) {
			h.at(session.Validated)
			h.out.summary = session.SummaryReceipt{Outcome: session.ReceiptNotSubmitted}
			h.refuses(TransitionFailed)
		},
		"classifies thrown, blocked, and malformed summary outcomes": func(t *testing.T, h *harness) {
			h.out.fail["request"] = failed
			h.answers(session.OutcomeUnknown, "SUMMARY_OBSERVATION_FAILED")
			for _, c := range []struct {
				receipt session.SummaryReceipt
				phase   session.Phase
				code    string
			}{
				{session.SummaryReceipt{Outcome: session.ReceiptBlocked, Code: "SUMMARY_SIGN_IN_REQUIRED"}, session.Blocked, "SUMMARY_SIGN_IN_REQUIRED"},
				{session.SummaryReceipt{Outcome: session.ReceiptUnknown, Code: "SUMMARY_LOST"}, session.OutcomeUnknown, "SUMMARY_LOST"},
				{session.SummaryReceipt{Outcome: "other"}, session.OutcomeUnknown, "SUMMARY_OBSERVATION_FAILED"},
				{session.SummaryReceipt{Outcome: session.ReceiptCompleted, Content: session.Object{}}, session.Blocked, "CHECKPOINT_CONTENT_INVALID"},
			} {
				h := arrange(t)
				h.out.summary = c.receipt
				h.answers(c.phase, c.code)
				// A returned answer is not asked for again.
				h.answers(c.phase, c.code)
				if !h.out.did("request") {
					t.Error(h.out.effects)
				}
			}
		},
		"does not destroy the source when durable checkpoint storage fails": func(t *testing.T, h *harness) {
			h.store.fail = "putCheckpoint"
			h.refuses(StoreFailed)
			if h.store.sessions[binding].Phase != session.Validated || !h.out.did("request") {
				t.Error(h.out.effects)
			}
		},
		"resumes a validated summary by observing it": func(t *testing.T, h *harness) {
			h.at(session.Validated)
			h.answers(session.Active, "")
			if !h.out.did("observe", "preflight", "offer", "retire") {
				t.Error(h.out.effects)
			}
		},
		"hands off a checkpoint found after a restart only once it is proven durable": func(t *testing.T, h *harness) {
			h.at(session.Validated)
			h.seed()
			h.store.fail = "putCheckpoint"
			h.refuses(StoreFailed)
			if !h.out.did() || h.store.sessions[binding].Phase != session.Validated {
				t.Error(h.out.effects, h.store.sessions[binding].Phase)
			}
			h.store.fail = ""
			h.answers(session.Active, "")
			if !h.out.did("preflight", "offer", "retire") {
				t.Error(h.out.effects)
			}
		},
		"resumes after the checkpoint write outlives its session transition": func(t *testing.T, h *harness) {
			h.at(session.Validated)
			h.seed()
			h.answers(session.Active, "")
			if !h.out.did("preflight", "offer", "retire") {
				t.Error(h.out.effects)
			}
		},
		"rejects a durable checkpoint that does not match the validated session": func(t *testing.T, h *harness) {
			h.at(session.Validated)
			h.seed()
			other := h.store.checkpoints[binding.TaskID+"/checkpoint-1"]
			other.OperationID = "operation-2"
			h.store.checkpoints[binding.TaskID+"/checkpoint-1"] = other
			h.refuses(StoreFailed)
		},
		"fails closed when a recovered validated checkpoint cannot be read": func(t *testing.T, h *harness) {
			h.at(session.Validated)
			h.store.fail = "checkpoint"
			h.refuses(StoreFailed)
		},
		"fails closed when a recovered durable checkpoint transition is not persisted": func(t *testing.T, h *harness) {
			h.at(session.Validated)
			h.seed()
			h.store.fail = "save"
			h.refuses(RepositoryFailed)
			if !h.out.did() {
				t.Error(h.out.effects)
			}
		},
		"handles failures while resuming a validated summary": func(t *testing.T, h *harness) {
			h.at(session.Validated)
			h.out.fail["observe"] = failed
			h.refuses(StoreFailed)
			h = arrange(t)
			h.at(session.Validated)
			h.out.summary = session.SummaryReceipt{Outcome: session.ReceiptBlocked, Code: "GONE"}
			h.answers(session.Blocked, "GONE")
		},
		"fails closed when classified summary state cannot be persisted": func(t *testing.T, h *harness) {
			for _, save := range []string{"save#3", "save#4"} {
				h := arrange(t)
				h.out.summary = session.SummaryReceipt{Outcome: session.ReceiptBlocked, Code: "BLOCKED"}
				h.store.fail = save
				h.refuses(RepositoryFailed)
			}
		},
		"fails closed at each checkpoint transaction persistence boundary": func(t *testing.T, h *harness) {
			for save := 1; save <= 9; save++ {
				h := arrange(t)
				h.store.fail = "save#" + string(rune('0'+save))
				h.refuses(RepositoryFailed)
				// What failed to be recorded did not happen next.
				h.store.fail = ""
				for range 2 {
					h.compact()
				}
				sent := 0
				for _, effect := range h.out.effects {
					if effect == "request" {
						sent++
					}
				}
				if sent > 1 || h.store.sessions[binding].Epoch != 2 {
					t.Error(save, h.out.effects, h.store.sessions[binding].Phase)
				}
			}
		},
		"persists a current-ChatGPT v2 checkpoint through the existing transaction": func(t *testing.T, h *harness) {
			h.out.summary.Summarizer = summarizer("current_chatgpt", "chatgpt-web", request.SourceBoundary)
			result := h.answers(session.Active, "")
			if result.Checkpoint.SchemaVersion != 2 || result.Checkpoint.Summarizer == nil ||
				!h.out.did("request", "preflight", "offer", "retire") {
				t.Errorf("%+v", result.Checkpoint)
			}
		},
		"does not hand off or retire a detached provenance receipt": func(t *testing.T, h *harness) {
			h.out.summary.Summarizer = summarizer("current_chatgpt", "chatgpt-web", "other")
			h.answers(session.Blocked, "CHECKPOINT_SUMMARIZER_BINDING_MISMATCH")
			if !h.out.did("request") {
				t.Error(h.out.effects)
			}
		},
		"cannot silently select Luna via a returned receipt": func(t *testing.T, h *harness) {
			h.out.summary.Summarizer = summarizer("codex_luna", "codex", request.SourceBoundary)
			h.answers(session.Blocked, "SUMMARY_ENGINE_NOT_SELECTED")
			if !h.out.did("request") {
				t.Error(h.out.effects)
			}
		},
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) { run(t, arrange(t)) })
	}
}
