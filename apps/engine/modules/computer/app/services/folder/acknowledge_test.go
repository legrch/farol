package folder

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

func TestAnOutcomeIsAcknowledgedOverItsReceipt(t *testing.T) {
	ctx := context.Background()
	w, s := opened(t, "pending")
	ask := AcknowledgeCommand{OperationID: pendedA}
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, ask)).Outcome, connector.RecordUnknown, folder.CodeMutationUnknown)
	w.offered = &capability.FolderOffer{OperationID: pendedA}
	expect(t, must[*ObserveResult](t)(s.Observe(ctx, ObserveCommand{OperationID: pendedA})).Outcome, connector.RecordUnknown, folder.CodeInProgress)
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, ask)).Outcome, connector.RecordUnknown, folder.CodeMutationUnknown)
	if w.called("ack") != 0 {
		t.Fatal(w.calls)
	}
	w.offered = completed
	seen := must[*ObserveResult](t)(s.Observe(ctx, ObserveCommand{OperationID: pendedA}))
	if seen.Mutation == nil || !seen.Mutation.Redelivered {
		t.Fatal(seen.Code)
	}
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, ask)).Outcome, connector.RecordDone, "")
	if w.called("ack") != 1 || w.called("edit") != 0 {
		t.Fatal(w.calls)
	}
}

func TestTheHistoricalRecordIsCleared(t *testing.T) {
	ctx := context.Background()
	_, s := opened(t, "legacy")
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome, connector.RecordDone, "")
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome, connector.RecordRefused, folder.CodeNotPending)
}

// The request can end while the record is read for an acknowledgement.
func TestARequestThatEndsDuringTheReadClearsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	w, s := opened(t, "legacy")
	w.reading = cancel
	expect(t, must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: pendedA})).Outcome, connector.RecordRefused, folder.CodeResultPending)
	if w.called("journal") != 1 || w.called("clear") != 0 {
		t.Fatal(w.calls)
	}
}

// checkOffer asks the owner to take the very operation named by the command.
func checkOffer(t *testing.T, ctx context.Context, s *Service, id, offered string, want bool) {
	t.Helper()
	ack := must[*AcknowledgeResult](t)(s.Acknowledge(ctx, AcknowledgeCommand{OperationID: id}))
	if want {
		if offered != id || ack.Status != connector.RecordDone {
			t.Fatalf("offered %q for %q, acknowledgement %+v", offered, id, ack)
		}
	} else if offered != "" || ack.Status == connector.RecordDone {
		t.Fatalf("unexpected offer %q or acknowledgement %+v", offered, ack)
	}
}

func TestEditOffersMatchAcknowledgement(t *testing.T) {
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/stored-edit-refusals.json")
	if err != nil {
		t.Fatal(err)
	}
	var failures map[string]string
	if err := json.Unmarshal(raw, &failures); err != nil {
		t.Fatal(err)
	}
	type ending struct {
		phase, failure   string
		receipt, offered bool
	}
	ends := map[string]ending{
		"lost":                            {},
		"unsent":                          {},
		"busy":                            {},
		"result pending":                  {},
		"unavailable":                     {},
		"missing preview or pending edit": {},
		"missing phase":                   {receipt: true},
		"missing receipt":                 {phase: "completed"},
		"completed":                       {"completed", "", true, true},
		"completed without a write":       {"completed", "", true, true},
		"unknown":                         {"outcome_unknown", folder.CodeMutationUnknown, true, true},
		"unrecognized phase":              {"other", "", true, true},
		"unrecognized failure":            {"failed", "NEW_EDIT_FAILURE", true, true},
	}
	if len(failures) == 0 {
		t.Fatal("empty refusal fixture")
	}
	for code := range failures {
		ends[code] = ending{"failed", code, true, true}
	}
	ctx := context.Background()
	for name, row := range ends {
		for _, action := range []string{"apply", "observe"} {
			t.Run(action+"/"+name, func(t *testing.T) {
				pending, s := opened(t, "pending")
				w, id := pending, pendedA
				if action == "apply" {
					w, s = opened(t, "write")
					id = previewed(t, s)
				}
				offer := &capability.FolderOffer{OperationID: id, WorkspaceID: folderA, Phase: row.phase, Failure: row.failure}
				if row.receipt {
					offer.Receipt = completed.Receipt
				}
				switch name {
				case "completed", "missing receipt":
					offer.Written = completed.Written
				case "lost":
					offer = nil
				case "unsent":
					w.unsent = true
				case "busy":
					w.facts.Editing = true
				case "result pending":
					if action == "apply" {
						w.doc = pending.doc
					} else {
						w, s = opened(t, "legacy")
						w.journal = &capability.FolderRecorded{Phase: "prepared"}
						w.recorded["uncertain"] = connector.Recorded{Status: connector.RecordRefused, Code: folder.CodeWriteFailed}
					}
				case "unavailable":
					w.doc = nil
				case "missing preview or pending edit":
					id = "other"
				}
				w.offered = offer
				var got, code string
				if action == "apply" {
					applied := apply(t, s, id)
					got, code = applied.Offered, applied.Code
					// The fake writer returns the offer. Publish the pending record
					// it would have saved so Acknowledge checks the receipt.
					if w.called("edit") != 0 && !w.unsent {
						w.doc = pending.doc.With("computer.pendingEdit.operationId", id)
					}
				} else {
					observed := must[*ObserveResult](t)(s.Observe(ctx, ObserveCommand{OperationID: id}))
					got, code = observed.Offered, observed.Code
				}
				if name == "result pending" && code != folder.CodeResultPending {
					t.Fatalf("got %q, want a pending result", code)
				}
				checkOffer(t, ctx, s, id, got, row.offered)
			})
		}
		if row.phase != "failed" {
			continue
		}
		t.Run("journal/"+name, func(t *testing.T) {
			w, s := opened(t, "legacy")
			w.journal = &capability.FolderRecorded{Phase: "failed", Failure: row.failure}
			seen := must[*ObserveResult](t)(s.Observe(ctx, ObserveCommand{OperationID: pendedA}))
			checkOffer(t, ctx, s, pendedA, seen.Offered, true)
		})
	}
}
