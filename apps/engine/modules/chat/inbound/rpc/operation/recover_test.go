package operation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	ledger "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// A restart makes of an intent an unknown result and grants no Send.
func TestARestartAnswersWhatWaitsForDelivery(t *testing.T) {
	directory := private(t)
	h := started(t, directory)
	h.preview(one)
	h.sent(one)

	again := serve(t, directory)
	var answer wire.ChatOperationRecovered
	again.ok("chat.operation.recover", `{"fresh":false}`, "ChatOperationRecovered", &answer)
	if len(answer.Records) != 1 || answer.Records[0].OperationId != one || answer.Records[0].Phase != "result_retained" ||
		answer.Records[0].Result.State != "outcome_unknown" {
		t.Fatal(answer)
	}
	again.refused("chat.operation.recover", `{"fresh":false}`, "CHATGPT_TASK_JOURNAL_FAILED")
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
			h.preview(one)
			if row.sent {
				h.sent(one)
			}
			fresh := serve(t, directory)
			var answer wire.ChatOperationRecovered
			fresh.ok("chat.operation.recover", `{"fresh":true}`, "ChatOperationRecovered", &answer)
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
