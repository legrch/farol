package operation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// A restart makes of an intent an unknown result, for the shared journal and for
// an attempt, and grants no Send.
func TestARestartAnswersWhatWaitsForDelivery(t *testing.T) {
	directory := private(t)
	h := started(t, directory)
	h.preview(shared, one)
	h.sent(shared, one)
	attempt := operation.Journal{Attempt: other}
	h.preview(attempt, other)
	h.sent(attempt, other)

	again := serve(t, directory)
	for body, id := range map[string]string{`{"deep":false,"fresh":false}`: one, `{"deep":true,"fresh":false}`: other} {
		var answer wire.ChatOperationRecovered
		again.ok("chat.operation.recover", body, "ChatOperationRecovered", &answer)
		if len(answer.Records) != 1 || answer.Records[0].OperationId != id || answer.Records[0].Phase != "result_retained" ||
			answer.Records[0].Result.State != "outcome_unknown" {
			t.Fatal(answer)
		}
		again.refused("chat.operation.recover", body, "CHATGPT_TASK_JOURNAL_FAILED")
	}
}

// A fresh start delivers nothing. It keeps the journal closed over an intent and
// opens it over a preview, which it discards.
func TestAFreshStartAnswersNothingAndOpensOnlyASettledJournal(t *testing.T) {
	for name, row := range map[string]struct {
		sent bool
		code string
	}{
		"intent":  {true, "CHATGPT_TASK_JOURNAL_FAILED"},
		"preview": {false, "CHATGPT_TASK_JOURNAL_TRANSITION"},
	} {
		t.Run(name, func(t *testing.T) {
			directory := private(t)
			h := started(t, directory)
			h.preview(shared, one)
			if row.sent {
				h.sent(shared, one)
			}
			fresh := serve(t, directory)
			var answer wire.ChatOperationRecovered
			fresh.ok("chat.operation.recover", `{"deep":false,"fresh":true}`, "ChatOperationRecovered", &answer)
			if len(answer.Records) != 0 {
				t.Fatal(answer)
			}
			_, err := fresh.ledger.Intent(context.Background(), ledger.IntentCommand{ID: one})
			var own *failure.Error
			if !errors.As(err, &own) || own.Code() != row.code {
				t.Fatal(err)
			}
		})
	}
}
